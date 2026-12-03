package desktop

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// lockedBuffer is a goroutine-safe log sink.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestLauncher_ConfigurationRestartAndRecoveryMenu: saving the
// configuration from the panel restarts the internal server with it (no
// restore), the SMTP password never reaches the file nor the log, and
// "Reimposta password…" opens the recovery page with a fresh token.
func TestLauncher_ConfigurationRestartAndRecoveryMenu(t *testing.T) {
	if testing.Short() {
		t.Skip("launcher test")
	}
	keyring.MockInit()
	dataDir := filepath.Join(t.TempDir(), "Arenile")
	logs := &lockedBuffer{}
	opts := Options{
		Version: "1.0.0", DataDir: dataDir, Log: slog.New(slog.NewJSONHandler(logs, nil)),
		Autostart: &fakeAutostart{}, ScheduleTick: make(chan time.Time),
	}
	ui, si, errc := startLauncher(t, opts)
	u, _ := url.Parse(si.OpenURL)
	token := strings.TrimPrefix(u.Fragment, "token=")
	jar, _ := cookiejar.New(nil)
	c := &apiClient{t: t, base: si.BaseURL, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	c.json(http.MethodPost, "/api/desktop/v1/first-run", map[string]any{
		"setup_token": token, "email": "anna@lido-test.it", "name": "Anna",
		"password": "spiaggia-sicura-2027", "organization_name": "Lido Test",
	}, http.StatusCreated)

	// No SMTP yet: the test email is refused with 409.
	if code, b := c.do(http.MethodPost, "/api/desktop/v1/configuration/mail-test", nil, nil); code != http.StatusConflict || !bytes.Contains(b, []byte("mail_not_configured")) {
		t.Fatalf("mail test before: %d %s", code, b)
	}

	// An SMTP relay on loopback that refuses connections.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	const secret = "segreto-smtp-2027"
	c.json(http.MethodPut, "/api/desktop/v1/configuration", map[string]any{
		"mail": map[string]any{
			"host": "127.0.0.1", "port": port, "security": "none", "username": "info@lido-test.it",
			"password": secret, "from": "Lido Test <info@lido-test.it>",
		},
		"advanced": map[string]any{"log_level": "debug"},
	}, http.StatusAccepted)

	// The server restarts with the SMTP transport: the test email now
	// reaches the (closed) relay and fails with 422, without the password.
	deadline := time.Now().Add(30 * time.Second)
	csrf := func() string {
		base, _ := url.Parse(si.BaseURL)
		for _, ck := range jar.Cookies(base) {
			if ck.Name == "arenile_csrf" {
				return ck.Value
			}
		}
		return ""
	}
	for {
		var code int
		var b []byte
		// The server is down for a moment while it restarts.
		req, _ := http.NewRequest(http.MethodPost, si.BaseURL+"/api/desktop/v1/configuration/mail-test", nil)
		req.Header.Set("X-CSRF-Token", csrf())
		if res, err := c.http.Do(req); err == nil {
			code = res.StatusCode
			b, _ = io.ReadAll(res.Body)
			_ = res.Body.Close()
		}
		if code == http.StatusUnprocessableEntity {
			if !bytes.Contains(b, []byte("mail_test_failed")) || bytes.Contains(b, []byte(secret)) {
				t.Fatalf("mail test after: %s", b)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("configuration not applied: %d %s", code, b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	ui.mu.Lock()
	notes := strings.Join(ui.notes, "\n")
	ui.mu.Unlock()
	if !strings.Contains(notes, T("notify.configuration_applied")) || strings.Contains(notes, T("notify.restore_ok")) {
		t.Fatalf("notifications %q", notes)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, configurationFile))
	if err != nil || bytes.Contains(raw, []byte(secret)) || !bytes.Contains(raw, []byte("password_encrypted")) {
		t.Fatalf("configuration file %s %v", raw, err)
	}

	// Tray: "Reimposta password…" opens the recovery page with a token.
	var click func()
	ui.mu.Lock()
	for _, m := range ui.menu {
		if m.ID == MenuRecover {
			click = m.OnClick
		}
	}
	ui.mu.Unlock()
	if click == nil {
		t.Fatal("recovery menu item missing")
	}
	click()
	deadline = time.Now().Add(5 * time.Second)
	for !strings.HasPrefix(ui.lastOpened(), si.BaseURL+PageRecover+"#token=") {
		if time.Now().After(deadline) {
			t.Fatalf("recovery page not opened: %v", ui.opened)
		}
		time.Sleep(20 * time.Millisecond)
	}
	recTok := strings.TrimPrefix(ui.lastOpened(), si.BaseURL+PageRecover+"#token=")
	if err := si.Runtime.CheckRecoveryToken(recTok); err != nil {
		t.Fatalf("token from the menu: %v", err)
	}

	stopLauncher(t, ui, errc)
	if l := logs.String(); strings.Contains(l, secret) || strings.Contains(l, recTok) || strings.Contains(l, token) {
		t.Fatal("a secret reached the log")
	}
}
