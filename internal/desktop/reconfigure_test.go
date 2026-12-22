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

	"github.com/coste360/arenile/internal/crypto"
	"github.com/coste360/arenile/internal/desktop/control"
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
	// The launcher notifies after the server is back, so a request may be
	// answered before the notification: wait for it.
	notifications := func() string {
		ui.mu.Lock()
		defer ui.mu.Unlock()
		return strings.Join(ui.notes, "\n")
	}
	deadline = time.Now().Add(30 * time.Second)
	for !strings.Contains(notifications(), T("notify.configuration_applied")) {
		if time.Now().After(deadline) {
			t.Fatalf("configuration not notified: %q", notifications())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if notes := notifications(); strings.Contains(notes, T("notify.restore_ok")) {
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

// A saved configuration that cannot be read or that the core rejects is
// dropped (the app must start anyway), and buildConfig says so.
func TestLauncher_BuildConfig_ReportsDroppedConfiguration(t *testing.T) {
	kr := testKeyRing(t)
	enc, err := kr.EncryptString("segreto-smtp-2027")
	if err != nil {
		t.Fatal(err)
	}
	other, err := crypto.NewKeyRing(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	mail := MailConfiguration{Host: "smtp.lido.it", Security: control.MailTLS, Username: "info@lido.it", PasswordEncrypted: enc}
	tests := []struct {
		name    string
		write   func(t *testing.T, dir string)
		keys    *crypto.KeyRing
		dropped bool
		smtp    bool
	}{
		{"no file", func(*testing.T, string) {}, kr, false, false},
		{"valid", func(t *testing.T, dir string) { save(t, dir, Configuration{Mail: mail}) }, kr, false, true},
		{"corrupted file", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, configurationFile), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, kr, true, false},
		{"password of another key", func(t *testing.T, dir string) { save(t, dir, Configuration{Mail: mail}) }, other, true, false},
		{"rejected by the core", func(t *testing.T, dir string) {
			save(t, dir, Configuration{Mail: MailConfiguration{Security: control.MailSTARTTLS}, Advanced: AdvancedConfiguration{LogLevel: "loud"}})
		}, kr, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.write(t, dir)
			l := &Launcher{dataDir: dir, port: 4321, key: bytes.Repeat([]byte{9}, 32), keys: tt.keys, log: slog.New(slog.DiscardHandler)}
			cfg, dropped, err := l.buildConfig()
			if err != nil {
				t.Fatalf("the app must start anyway: %v", err)
			}
			if dropped != tt.dropped || (cfg.SMTPURL != "") != tt.smtp {
				t.Fatalf("dropped %v (want %v), smtp set %v (want %v)", dropped, tt.dropped, cfg.SMTPURL != "", tt.smtp)
			}
			if cfg.Addr != "127.0.0.1:4321" {
				t.Fatalf("profile %q", cfg.Addr)
			}
		})
	}
}

func save(t *testing.T, dir string, cfg Configuration) {
	t.Helper()
	if err := SaveConfiguration(dir, cfg); err != nil {
		t.Fatal(err)
	}
}

// A restart that had to drop the saved configuration must not announce it
// as applied: the notification says it was not and opens the settings.
func TestLauncher_Restart_DroppedConfigurationIsNotReportedAsApplied(t *testing.T) {
	if testing.Short() {
		t.Skip("launcher test")
	}
	keyring.MockInit()
	dataDir := filepath.Join(t.TempDir(), "Arenile")
	opts := Options{
		Version: "1.0.0", DataDir: dataDir, Log: slog.New(slog.DiscardHandler),
		Autostart: &fakeAutostart{}, ScheduleTick: make(chan time.Time),
	}
	ui, si, errc := startLauncher(t, opts)
	if err := os.WriteFile(filepath.Join(dataDir, configurationFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	si.Runtime.restarts <- Restart{}
	deadline := time.Now().Add(30 * time.Second)
	for {
		ui.mu.Lock()
		notes := strings.Join(ui.notes, "\n")
		ui.mu.Unlock()
		if strings.Contains(notes, T("notify.configuration_applied")) {
			t.Fatalf("dropped configuration reported as applied: %q", notes)
		}
		if strings.Contains(notes, T("notify.configuration_ignored")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no notification: %q", notes)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopLauncher(t, ui, errc)
}

// The notification of a dropped configuration opens the desktop settings
// page where the platform supports clickable notifications.
func TestLauncher_NotifyDroppedConfiguration_OpensTheSettings(t *testing.T) {
	ui := &pageFakeUI{fakeUI: newFakeUI()}
	l := &Launcher{ui: ui, base: "http://127.0.0.1:5"}
	l.notifyConfigurationIgnored()
	if len(ui.notes) != 1 || ui.notes[0] != T("notify.configuration_ignored") || ui.pages[0] != "http://127.0.0.1:5"+PageDesktop {
		t.Fatalf("notes %q pages %q", ui.notes, ui.pages)
	}
}

// A saved configuration rejected at start-up is reported too, not only
// after a restart from the panel (INV-108).
func TestLauncher_Start_DroppedConfigurationIsReported(t *testing.T) {
	if testing.Short() {
		t.Skip("launcher test")
	}
	keyring.MockInit()
	dataDir := filepath.Join(t.TempDir(), "Arenile")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, configurationFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		Version: "1.0.0", DataDir: dataDir, Log: slog.New(slog.DiscardHandler),
		Autostart: &fakeAutostart{}, ScheduleTick: make(chan time.Time),
	}
	ui, _, errc := startLauncher(t, opts)
	deadline := time.Now().Add(30 * time.Second)
	for {
		ui.mu.Lock()
		notes := strings.Join(ui.notes, "\n")
		ui.mu.Unlock()
		if strings.Contains(notes, T("notify.configuration_ignored")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no notification: %q", notes)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopLauncher(t, ui, errc)
}
