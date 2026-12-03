package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/uptrace/bun"

	"github.com/coste360/arenile/internal/domain/audit"
	"github.com/coste360/arenile/internal/store"
)

// RecoverPasswordInput describes a password reset by someone in front of
// the desktop PC (ADR 0031): the one-time recovery token of the launcher
// is checked by the caller, not here.
type RecoverPasswordInput struct {
	UserID    string
	Password  string
	IP        string
	UserAgent string
	// Source is recorded in the audit log (e.g. "desktop").
	Source string
}

// RecoverPassword sets a new password for an active user and logs them
// in. In one transaction: new password hash, TOTP disabled (the phone may
// be lost together with the password; it is enabled again from the
// profile), every session of the user deleted, a new session created,
// audit user.password_recovered. The login throttle of the account is
// cleared, so the failed attempts that preceded the recovery do not lock
// the user out. Unknown or inactive users: store.ErrNotFound; a password
// below the policy: ErrWeakPassword (checked before any write).
func (s *Service) RecoverPassword(ctx context.Context, in RecoverPasswordInput) (*LoginResult, error) {
	if err := ValidatePassword(in.Password); err != nil {
		return nil, err
	}
	if in.UserID == "" {
		return nil, fmt.Errorf("auth: recover password: %w", store.ErrNotFound)
	}
	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return nil, err
	}
	token, err := NewSessionToken()
	if err != nil {
		return nil, err
	}
	source := in.Source
	if source == "" {
		source = "desktop"
	}
	now := s.clock.Now()
	var user *store.User
	var sess *store.Session
	err = store.RunInTx(ctx, s.db, func(ctx context.Context, tx bun.Tx) error {
		u, err := store.GetUser(ctx, tx, in.UserID)
		if err != nil {
			return err
		}
		if !u.Active {
			return store.ErrNotFound
		}
		hadTOTP := u.TOTPSecret != nil
		if err := store.UpdateUserPasswordHash(ctx, tx, u.ID, hash, now); err != nil {
			return err
		}
		if hadTOTP {
			if err := store.SetUserTOTP(ctx, tx, u.ID, nil, nil, now); err != nil {
				return err
			}
			u.TOTPSecret, u.TOTPConfirmedAt, u.TOTPLastStep = nil, nil, 0
		}
		if err := store.DeleteUserSessions(ctx, tx, u.ID); err != nil {
			return err
		}
		sess = &store.Session{
			ID: store.NewID(), TokenHash: HashToken(token), UserID: u.ID,
			ExpiresAt: now.Add(s.opts.SessionTTL), LastSeenAt: now,
			IP: truncate(in.IP, 64), UserAgent: truncate(in.UserAgent, 255),
			CreatedAt: now, UpdatedAt: now,
		}
		if err := store.InsertSession(ctx, tx, sess); err != nil {
			return err
		}
		if err := store.UpdateUserLogin(ctx, tx, u.ID, now); err != nil {
			return err
		}
		// The operator is not authenticated: the actor is the system, at
		// the IP of the request (loopback).
		actor := audit.Actor{Type: audit.ActorSystem, IP: in.IP}
		if err := s.audit.Record(ctx, tx, audit.Entry{
			Actor: actor, Action: "user.password_recovered", EntityType: "user", EntityID: u.ID,
			Diff: map[string]any{"source": source, "totp_disabled": hadTOTP, "sessions_revoked": true},
		}); err != nil {
			return err
		}
		if err := s.audit.Record(ctx, tx, audit.Entry{
			Actor: audit.Actor{Type: audit.ActorUser, ID: u.ID, IP: in.IP}, Action: "auth.login",
			EntityType: "user", EntityID: u.ID,
		}); err != nil {
			return err
		}
		u.LastLoginAt = &now
		user = u
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("auth: recover password: %w", store.ErrNotFound)
		}
		return nil, fmt.Errorf("auth: recover password: %w", err)
	}
	s.throttle.Success(user.Email)
	p, err := s.userPrincipal(ctx, user, sess.ID)
	if err != nil {
		return nil, err
	}
	return &LoginResult{Token: token, ExpiresAt: sess.ExpiresAt, Principal: p}, nil
}

// RecoveryAccount is a user offered by the desktop password recovery.
type RecoveryAccount = store.UserAccount

// RecoveryAccounts lists the active users of the installation, owners
// first, then by name (desktop password recovery: the caller checked the
// one-time token).
func (s *Service) RecoveryAccounts(ctx context.Context) ([]RecoveryAccount, error) {
	out, err := store.ListActiveUserAccounts(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("auth: recovery accounts: %w", err)
	}
	return out, nil
}
