//go:build integration

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/coste360/arenile/internal/clock"
	"github.com/coste360/arenile/internal/domain/auth"
	"github.com/coste360/arenile/internal/store"
	"github.com/coste360/arenile/internal/store/storetest"
)

// TestService_RecoverPassword_Scenario: the desktop recovery (ADR 0031)
// sets the password, turns TOTP off, closes every session, logs the user
// in and writes user.password_recovered, in one transaction.
func TestService_RecoverPassword_Scenario(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		c := clock.NewFake(time.Date(2027, 7, 1, 9, 0, 0, 0, time.UTC))
		s := newService(t, db, c, false)
		owner, err := s.CreateOwner(ctx, auth.CreateOwnerInput{Email: "o@lido.it", Name: "Zeno", Password: "supersecret1", OrganizationName: "Org"})
		if err != nil {
			t.Fatal(err)
		}
		// TOTP enrolled and two open sessions.
		first, err := s.Login(ctx, auth.LoginInput{Email: "o@lido.it", Password: "supersecret1", IP: "1.1.1.1"})
		if err != nil {
			t.Fatal(err)
		}
		enr, err := s.BeginTOTPEnrolment(ctx, first.Principal, "")
		if err != nil {
			t.Fatal(err)
		}
		code, _ := auth.TOTPCode(enr.Secret, auth.TOTPStep(c.Now()))
		if err := s.ConfirmTOTP(ctx, first.Principal, code, ""); err != nil {
			t.Fatal(err)
		}
		// Locked out by failed attempts before the recovery.
		for range 8 {
			_, _ = s.Login(ctx, auth.LoginInput{Email: "o@lido.it", Password: "wrong-password", IP: "1.1.1.2"})
		}

		if _, err := s.RecoverPassword(ctx, auth.RecoverPasswordInput{UserID: owner.User.ID, Password: "corta"}); !errors.Is(err, auth.ErrWeakPassword) {
			t.Fatalf("weak password: %v", err)
		}
		if _, err := s.RecoverPassword(ctx, auth.RecoverPasswordInput{UserID: store.NewID(), Password: "nuova-password-1"}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown user: %v", err)
		}
		res, err := s.RecoverPassword(ctx, auth.RecoverPasswordInput{UserID: owner.User.ID, Password: "nuova-password-1", IP: "127.0.0.1", Source: "desktop"})
		if err != nil {
			t.Fatal(err)
		}
		if res.Principal.UserID != owner.User.ID || res.Principal.TOTPEnabled || res.Token == "" {
			t.Fatalf("result %+v", res.Principal)
		}
		u, _ := store.GetUser(ctx, db, owner.User.ID)
		if u.TOTPSecret != nil || u.TOTPConfirmedAt != nil || u.TOTPEnabled() {
			t.Fatal("TOTP not disabled")
		}
		if _, err := s.AuthenticateSession(ctx, first.Token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("old session survived: %v", err)
		}
		if p, err := s.AuthenticateSession(ctx, res.Token); err != nil || p.UserID != owner.User.ID {
			t.Fatalf("new session: %v", err)
		}
		var sessions int
		_ = db.NewSelect().TableExpr("sessions").ColumnExpr("count(*)").Where("user_id = ?", owner.User.ID).Scan(ctx, &sessions)
		if sessions != 1 {
			t.Fatalf("sessions = %d", sessions)
		}
		var audits int
		_ = db.NewSelect().TableExpr("audit_log").ColumnExpr("count(*)").
			Where("action = ?", "user.password_recovered").Where("entity_id = ?", owner.User.ID).Where("actor_type = ?", "system").
			Scan(ctx, &audits)
		if audits != 1 {
			t.Fatalf("audit rows = %d", audits)
		}
		// The new password works without TOTP and the lockout was cleared.
		if _, err := s.Login(ctx, auth.LoginInput{Email: "o@lido.it", Password: "nuova-password-1", IP: "1.1.1.3"}); err != nil {
			t.Fatalf("login with the new password: %v", err)
		}
		if _, err := s.Login(ctx, auth.LoginInput{Email: "o@lido.it", Password: "supersecret1", IP: "1.1.1.3"}); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("old password: %v", err)
		}

		// Inactive users cannot be recovered (nor listed).
		if _, err := db.NewUpdate().TableExpr("users").Set("active = ?", false).Where("id = ?", owner.User.ID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RecoverPassword(ctx, auth.RecoverPasswordInput{UserID: owner.User.ID, Password: "altra-password-1"}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("inactive user: %v", err)
		}
		if list, err := s.RecoveryAccounts(ctx); err != nil || len(list) != 0 {
			t.Fatalf("inactive listed: %+v %v", list, err)
		}
	})
}

// TestService_RecoveryAccounts_OwnersFirst: active users, owners first,
// then by name regardless of case.
func TestService_RecoveryAccounts_OwnersFirst(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		c := clock.NewFake(time.Date(2027, 7, 1, 9, 0, 0, 0, time.UTC))
		s := newService(t, db, c, false)
		org, err := s.CreateOwner(ctx, auth.CreateOwnerInput{Email: "z@lido.it", Name: "zeno", Password: "supersecret1", OrganizationName: "Org"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateOwner(ctx, auth.CreateOwnerInput{Email: "m@lido.it", Name: "Marta", Password: "supersecret1", OrganizationName: "Org"}); err != nil {
			t.Fatal(err)
		}
		now := c.Now()
		for _, u := range []struct{ email, name string }{{"a@lido.it", "anna"}, {"b@lido.it", "Bruno"}} {
			user := &store.User{ID: store.NewID(), Email: u.email, PasswordHash: "x", Name: u.name, Locale: "it", Active: true, CreatedAt: now, UpdatedAt: now}
			if err := store.InsertUser(ctx, db, user); err != nil {
				t.Fatal(err)
			}
			m := &store.Membership{ID: store.NewID(), UserID: user.ID, OrganizationID: org.Organization.ID, Role: string(auth.RoleCashier), CreatedAt: now, UpdatedAt: now}
			if err := store.InsertMembership(ctx, db, m); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.RecoveryAccounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range list {
			got = append(got, a.Name)
			if a.Owner != (a.Name == "Marta" || a.Name == "zeno") {
				t.Fatalf("owner flag %+v", a)
			}
		}
		if want := "Marta,zeno,anna,Bruno"; strings.Join(got, ",") != want {
			t.Fatalf("order %v, want %s", got, want)
		}
	})
}
