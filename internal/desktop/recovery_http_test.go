package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coste360/arenile/internal/app"
	"github.com/coste360/arenile/internal/domain/auth"
	"github.com/coste360/arenile/internal/store"
)

// desktopHTTP drives the real router of the core (middleware chain
// included) as a browser on the given peer would.
type desktopHTTP struct {
	t       *testing.T
	h       http.Handler
	host    string
	cookies map[string]*http.Cookie
}

func (c *desktopHTTP) call(method, path string, body any, remote string) *httptest.ResponseRecorder {
	c.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.RemoteAddr, r.Host = remote, c.host
	for _, ck := range c.cookies {
		r.AddCookie(ck)
		if ck.Name == "arenile_csrf" {
			r.Header.Set("X-CSRF-Token", ck.Value)
		}
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		c.cookies[ck.Name] = ck
	}
	return w
}

func (c *desktopHTTP) local(method, path string, body any) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.call(method, path, body, "127.0.0.1:50000")
}

func expect(t *testing.T, w *httptest.ResponseRecorder, code int, contains string) {
	t.Helper()
	if w.Code != code || !strings.Contains(w.Body.String(), contains) {
		t.Fatalf("%d %s, want %d %q", w.Code, w.Body, code, contains)
	}
}

// TestPasswordRecovery_ThroughTheRouter checks ADR 0031 end to end on the
// real middleware chain: loopback only, token from the launcher callback,
// validation before the token is consumed, single use, sessions closed,
// login cookies; the configuration endpoints are owner only.
func TestPasswordRecovery_ThroughTheRouter(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	cfg, err := DesktopConfig(dir, 18192, bytes.Repeat([]byte{1}, 32), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var opened []string
	rt := NewRuntime(RuntimeDeps{DataDir: dir, Keys: testKeyRing(t), OpenRecovery: func(tok string) error {
		mu.Lock()
		defer mu.Unlock()
		opened = append(opened, tok)
		return nil
	}})
	a, err := app.New(cfg, app.WithDesktop(rt), app.WithLogger(slog.New(slog.DiscardHandler)), app.WithoutSignalHandling())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	ctx := context.Background()
	owner, err := a.Auth.CreateOwner(ctx, auth.CreateOwnerInput{
		Email: "anna@lido-test.it", Name: "Anna", Password: "vecchia-password-1", OrganizationName: "Lido Test",
	})
	if err != nil {
		t.Fatal(err)
	}
	// A cashier of the same organization (listed after the owner).
	hash, _ := a.Auth.Hasher().Hash("cassiere-password-1")
	now := time.Now().UTC()
	cashier := &store.User{ID: store.NewID(), Email: "bruno@lido-test.it", PasswordHash: hash, Name: "Alberto", Locale: "it", Active: true, CreatedAt: now, UpdatedAt: now}
	if err := store.InsertUser(ctx, a.DB(), cashier); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertMembership(ctx, a.DB(), &store.Membership{
		ID: store.NewID(), UserID: cashier.ID, OrganizationID: owner.Organization.ID, Role: string(auth.RoleCashier), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	newClient := func() *desktopHTTP {
		return &desktopHTTP{t: t, h: a.Handler(), host: "127.0.0.1:18192", cookies: map[string]*http.Cookie{}}
	}
	login := func(email, pw string) *desktopHTTP {
		c := newClient()
		expect(t, c.local(http.MethodPost, "/api/admin/v1/auth/login", map[string]string{"email": email, "password": pw}), 200, "")
		return c
	}

	// Loopback only, before any handler: a LAN peer, a forged
	// X-Forwarded-For or a rebinding Host never reach the launcher.
	c := newClient()
	for _, path := range []string{"/api/desktop/v1/password-recovery/request", "/api/desktop/v1/password-recovery/accounts", "/api/desktop/v1/password-recovery"} {
		expect(t, c.call(http.MethodPost, path, map[string]string{"token": strings.Repeat("x", 43)}, "192.168.1.5:50000"), 403, "loopback_required")
		rebind := &desktopHTTP{t: t, h: a.Handler(), host: "arenile.attacker.example:18192", cookies: map[string]*http.Cookie{}}
		expect(t, rebind.local(http.MethodPost, path, map[string]string{"token": strings.Repeat("x", 43)}), 403, "loopback_required")
	}
	mu.Lock()
	if len(opened) != 0 {
		t.Fatalf("a refused request opened the page: %v", opened)
	}
	mu.Unlock()

	// Owner session opened before the recovery: closed by it.
	old := login("anna@lido-test.it", "vecchia-password-1")
	expect(t, old.local(http.MethodGet, "/api/admin/v1/auth/me", nil), 200, "anna@")

	// The request answers 202 without the token; the launcher got it.
	w := c.local(http.MethodPost, "/api/desktop/v1/password-recovery/request", nil)
	expect(t, w, 202, "")
	mu.Lock()
	if len(opened) != 1 || strings.Contains(w.Body.String(), opened[0]) {
		t.Fatalf("opened %v body %q", opened, w.Body)
	}
	token := opened[0]
	mu.Unlock()
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery/request", nil), 429, "rate_limited")

	// Accounts: token checked, not consumed; owners first.
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery/accounts", map[string]string{"token": strings.Repeat("x", 43)}), 403, "recovery_token_invalid")
	w = c.local(http.MethodPost, "/api/desktop/v1/password-recovery/accounts", map[string]string{"token": token})
	expect(t, w, 200, "")
	var list struct {
		Items []struct {
			ID    string `json:"id"`
			Email string `json:"email"`
			Owner bool   `json:"owner"`
		} `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Items) != 2 || list.Items[0].Email != "anna@lido-test.it" || !list.Items[0].Owner || list.Items[1].Owner {
		t.Fatalf("accounts %s", w.Body)
	}

	// Validation and unknown users never burn the token.
	reset := map[string]string{"token": token, "user_id": owner.User.ID, "password": "corta"}
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery", reset), 400, `"password"`)
	reset["password"], reset["user_id"] = "nuova-password-2027", "not-a-uuid"
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery", reset), 400, `"user_id"`)
	reset["user_id"] = store.NewID()
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery", reset), 404, "not_found")
	reset["token"] = strings.Repeat("y", 43)
	reset["user_id"] = owner.User.ID
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery", reset), 403, "recovery_token_invalid")

	reset["token"] = token
	w = c.local(http.MethodPost, "/api/desktop/v1/password-recovery", reset)
	expect(t, w, 200, `"anna@lido-test.it"`)
	if c.cookies["arenile_session"] == nil || c.cookies["arenile_csrf"] == nil {
		t.Fatalf("login cookies %v", w.Header().Values("Set-Cookie"))
	}
	expect(t, c.local(http.MethodGet, "/api/admin/v1/auth/me", nil), 200, "anna@")
	expect(t, old.local(http.MethodGet, "/api/admin/v1/auth/me", nil), 401, "")
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery", reset), 403, "recovery_token_invalid")
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/password-recovery/accounts", map[string]string{"token": token}), 403, "recovery_token_invalid")
	login("anna@lido-test.it", "nuova-password-2027")

	// Configuration: owner only; the test email needs SMTP.
	expect(t, newClient().local(http.MethodGet, "/api/desktop/v1/configuration", nil), 401, "")
	cash := login("bruno@lido-test.it", "cassiere-password-1")
	expect(t, cash.local(http.MethodGet, "/api/desktop/v1/configuration", nil), 403, "forbidden")
	expect(t, cash.local(http.MethodPost, "/api/desktop/v1/configuration/mail-test", nil), 403, "forbidden")
	expect(t, c.local(http.MethodGet, "/api/desktop/v1/configuration", nil), 200, `"password_set":false`)
	expect(t, c.local(http.MethodPost, "/api/desktop/v1/configuration/mail-test", nil), 409, "mail_not_configured")
	bad := map[string]any{"mail": map[string]any{"host": "smtp.lido.it", "security": "starttls", "username": "user"}, "advanced": map[string]any{}}
	expect(t, c.local(http.MethodPut, "/api/desktop/v1/configuration", bad), 400, `"mail.from"`)
	good := map[string]any{
		"mail":     map[string]any{"host": "smtp.lido.it", "security": "tls", "username": "info@lido.it", "password": "segreto-smtp-2027"},
		"advanced": map[string]any{"log_level": "warn"},
	}
	w = c.local(http.MethodPut, "/api/desktop/v1/configuration", good)
	expect(t, w, 202, `"password_set":true`)
	if strings.Contains(w.Body.String(), "segreto-smtp-2027") {
		t.Fatalf("password returned: %s", w.Body)
	}
	if req := <-rt.Restarts(); req.Backup != "" {
		t.Fatalf("restart %+v", req)
	}
}

// TestPasswordRecovery_ServerEditionHidden: without the desktop runtime
// the recovery and configuration operations do not exist (404).
func TestPasswordRecovery_ServerEditionHidden(t *testing.T) {
	cfg, err := DesktopConfig(filepath.Join(t.TempDir(), "data"), 18193, bytes.Repeat([]byte{1}, 32), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.New(cfg, app.WithLogger(slog.New(slog.DiscardHandler)), app.WithoutSignalHandling())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	c := &desktopHTTP{t: t, h: a.Handler(), host: "127.0.0.1:18193", cookies: map[string]*http.Cookie{}}
	for _, tt := range []struct{ method, path string }{
		{http.MethodPost, "/api/desktop/v1/password-recovery/request"},
		{http.MethodPost, "/api/desktop/v1/password-recovery/accounts"},
		{http.MethodPost, "/api/desktop/v1/password-recovery"},
		{http.MethodGet, "/api/desktop/v1/configuration"},
		{http.MethodPost, "/api/desktop/v1/configuration/mail-test"},
	} {
		expect(t, c.local(tt.method, tt.path, map[string]string{"token": strings.Repeat("x", 43)}), 404, "not_found")
	}
}
