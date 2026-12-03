package desktop

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/coste360/arenile/internal/clock"
	"github.com/coste360/arenile/internal/desktop/control"
)

// RecoveryTokenTTL is how long a password recovery link works (ADR 0031).
const RecoveryTokenTTL = 15 * time.Minute

// PageRecover is the password recovery page; the launcher opens it with
// the one-time token in the URL fragment (never sent in a request line,
// never logged).
const PageRecover = "/admin/recover"

// RecoveryToken holds the one-time password recovery token (ADR 0031): at
// most one is valid at a time, it expires after RecoveryTokenTTL on the
// injected clock, checks are constant-time and Consume burns it only when
// the step it protects succeeded. Repeated requests reuse the valid token
// (CurrentOrIssue), so a request can never invalidate a recovery in
// progress; Issue replaces it.
type RecoveryToken struct {
	clock clock.Clock

	mu        sync.Mutex
	value     string
	expiresAt time.Time
}

// NewRecoveryToken returns a holder with no valid token.
func NewRecoveryToken(c clock.Clock) *RecoveryToken {
	if c == nil {
		c = clock.System{}
	}
	return &RecoveryToken{clock: c}
}

// Issue generates a random 256-bit token valid for RecoveryTokenTTL; the
// previous token stops working.
func (t *RecoveryToken) Issue() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.issueLocked()
}

func (t *RecoveryToken) issueLocked() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("desktop: recovery token: %w", err)
	}
	v := base64.RawURLEncoding.EncodeToString(b)
	t.value, t.expiresAt = v, t.clock.Now().Add(RecoveryTokenTTL)
	return v, nil
}

// Current returns the token while it is valid (issued, not consumed, not
// expired); it does not extend its validity.
func (t *RecoveryToken) Current() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.currentLocked()
}

func (t *RecoveryToken) currentLocked() (string, bool) {
	if t.value == "" || !t.clock.Now().Before(t.expiresAt) {
		return "", false
	}
	return t.value, true
}

// CurrentOrIssue returns the valid token unchanged (same value, same
// expiry) or, when none is valid, a new one: concurrent requests get the
// same token.
func (t *RecoveryToken) CurrentOrIssue() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if v, ok := t.currentLocked(); ok {
		return v, nil
	}
	return t.issueLocked()
}

// Check reports control.ErrRecoveryTokenInvalid unless token is the
// current, unexpired token. It does not consume it.
func (t *RecoveryToken) Check(token string) error {
	if t == nil {
		return control.ErrRecoveryTokenInvalid
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.checkLocked(token)
}

func (t *RecoveryToken) checkLocked(token string) error {
	valid := subtle.ConstantTimeCompare([]byte(token), []byte(t.value)) == 1
	if t.value == "" || !valid || !t.clock.Now().Before(t.expiresAt) {
		return control.ErrRecoveryTokenInvalid
	}
	return nil
}

// Consume checks token, runs complete (the password reset) while holding
// the token, and invalidates it only when complete returned nil: a failed
// reset keeps the link usable, and concurrent calls are serialised so the
// second one finds the token gone. Errors of complete are returned
// unchanged. A nil complete only checks and invalidates.
func (t *RecoveryToken) Consume(token string, complete func() error) error {
	if t == nil {
		return control.ErrRecoveryTokenInvalid
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.checkLocked(token); err != nil {
		return err
	}
	if complete != nil {
		if err := complete(); err != nil {
			return err
		}
	}
	t.value, t.expiresAt = "", time.Time{}
	return nil
}
