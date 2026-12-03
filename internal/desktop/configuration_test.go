package desktop

import (
	"bytes"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coste360/arenile/internal/config"
	"github.com/coste360/arenile/internal/crypto"
	"github.com/coste360/arenile/internal/desktop/control"
)

func testKeyRing(t *testing.T) *crypto.KeyRing {
	t.Helper()
	kr, err := crypto.NewKeyRing(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

func ptr[T any](v T) *T { return &v }

func encrypted(t *testing.T, kr *crypto.KeyRing, pw string) string {
	t.Helper()
	enc, err := kr.EncryptString(pw)
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func TestOverrides_Scenarios(t *testing.T) {
	kr := testKeyRing(t)
	tests := []struct {
		name string
		cfg  Configuration
		want map[string]string
	}{
		{"default: nothing", Configuration{Mail: MailConfiguration{Security: control.MailSTARTTLS}}, map[string]string{}},
		{
			"starttls default port, from = username address",
			Configuration{Mail: MailConfiguration{Host: "smtp.lido.it", Security: control.MailSTARTTLS, Username: "info@lido.it"}},
			map[string]string{config.EnvSMTPURL: "smtp://info%40lido.it@smtp.lido.it:587", config.EnvMailFrom: "info@lido.it"},
		},
		{
			"implicit tls default port 465",
			Configuration{Mail: MailConfiguration{Host: "smtp.lido.it", Security: control.MailTLS, From: "Lido <p@lido.it>"}},
			map[string]string{config.EnvSMTPURL: "smtps://smtp.lido.it:465", config.EnvMailFrom: "Lido <p@lido.it>"},
		},
		{
			"none: tls=none and explicit port",
			Configuration{Mail: MailConfiguration{Host: "192.168.1.10", Port: 25, Security: control.MailNone, From: "p@lido.it"}},
			map[string]string{config.EnvSMTPURL: "smtp://192.168.1.10:25?tls=none", config.EnvMailFrom: "p@lido.it"},
		},
		{
			"password escaped in the userinfo",
			Configuration{Mail: MailConfiguration{
				Host: "smtp.lido.it", Security: control.MailSTARTTLS, Username: "user",
				PasswordEncrypted: encrypted(t, kr, "p@ss:w/rd?#%"), From: "p@lido.it",
			}},
			map[string]string{config.EnvSMTPURL: "smtp://user:p%40ss%3Aw%2Frd%3F%23%25@smtp.lido.it:587", config.EnvMailFrom: "p@lido.it"},
		},
		{
			"no host: mail off, advanced only",
			Configuration{
				Mail: MailConfiguration{Username: "x", From: "p@lido.it"},
				Advanced: AdvancedConfiguration{
					LogLevel: "debug", RequireTOTPForOwners: ptr(true), WebhooksAllowPrivate: ptr(false),
					WebhookAttemptRetentionDays: ptr(90), SessionIdleTimeout: "8h",
				},
			},
			map[string]string{
				config.EnvLogLevel: "debug", config.EnvRequireTOTPForOwners: "true",
				config.EnvWebhooksAllowPrivate: "false", config.EnvWebhookAttemptRetentionDays: "90",
				config.EnvSessionIdleTimeout: "8h",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Overrides(tt.cfg, kr)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Fatalf("%s = %q, want %q", k, got[k], v)
				}
			}
			for k := range got {
				if _, ok := overrideKeys[k]; !ok {
					t.Fatalf("key %s outside the closed list", k)
				}
			}
		})
	}
}

func TestOverrides_PasswordRoundTripsThroughTheCore(t *testing.T) {
	kr := testKeyRing(t)
	cfg := Configuration{Mail: MailConfiguration{
		Host: "smtp.lido.it", Security: control.MailTLS, Username: "info@lido.it",
		PasswordEncrypted: encrypted(t, kr, "p@ss:w/rd?#% è"),
	}}
	env, err := Overrides(cfg, kr)
	if err != nil {
		t.Fatal(err)
	}
	core, err := DesktopConfig(t.TempDir(), 1234, bytes.Repeat([]byte{1}, 32), "", env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(core.SMTPURL, "smtps://") || core.MailFrom != "info@lido.it" {
		t.Fatalf("core %q %q", core.SMTPURL, core.MailFrom)
	}
	// Decoding the URL gives back the exact password.
	if u, err := url.Parse(core.SMTPURL); err != nil || u.User.Username() != "info@lido.it" {
		t.Fatalf("url %v", err)
	} else if pw, _ := u.User.Password(); pw != "p@ss:w/rd?#% è" {
		t.Fatalf("password %q", pw)
	}
	if _, err := Overrides(cfg, nil); err == nil {
		t.Fatal("a stored password without a key must fail")
	}
	other, _ := crypto.NewKeyRing(bytes.Repeat([]byte{2}, 32))
	if _, err := Overrides(cfg, other); err == nil {
		t.Fatal("a password encrypted with another key must fail")
	}
}

func TestDesktopConfig_OverridesCannotChangeTheProfile(t *testing.T) {
	dir := t.TempDir()
	overrides := map[string]string{
		config.EnvAddr: "0.0.0.0:80", config.EnvBaseURL: "https://evil.example", config.EnvDataDir: "/tmp/x",
		config.EnvSecretKey: "", config.EnvEdition: "server", config.EnvTelemetry: "true", config.EnvAutoMigrate: "false",
		config.EnvDev: "true", config.EnvDatabaseURL: "postgres://x", config.EnvStripeAPIURL: "http://127.0.0.1:1",
		config.EnvLogLevel: "warn", config.EnvRequireTOTPForOwners: "true",
	}
	cfg, err := DesktopConfig(dir, 4321, bytes.Repeat([]byte{7}, 32), "", overrides)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:4321" || cfg.BaseURL != "http://127.0.0.1:4321" || cfg.DataDir != dir ||
		!cfg.Desktop() || cfg.Telemetry || !cfg.AutoMigrate || cfg.Dev || cfg.UsesPostgres() ||
		cfg.StripeAPIURL != "" || len(cfg.SecretKeys) != 1 {
		t.Fatalf("profile overridden: %+v", cfg)
	}
	if cfg.LogLevel != slog.LevelWarn || !cfg.RequireTOTPForOwners {
		t.Fatalf("whitelisted keys ignored: %v %v", cfg.LogLevel, cfg.RequireTOTPForOwners)
	}
	if def, _ := DesktopConfig(dir, 4321, bytes.Repeat([]byte{7}, 32), "", nil); def.LogLevel != slog.LevelInfo {
		t.Fatalf("default log level %v", def.LogLevel)
	}
}

func TestConfiguration_FileRoundTripWithoutPlaintextPassword(t *testing.T) {
	dir := t.TempDir()
	kr := testKeyRing(t)
	if cfg, err := LoadConfiguration(dir); err != nil || cfg.MailEnabled() || cfg.Mail.Security != control.MailSTARTTLS {
		t.Fatalf("missing file: %+v %v", cfg, err)
	}
	const secret = "segreto-smtp-2027"
	update := control.ConfigurationUpdate{
		Mail: control.MailConfigurationUpdate{
			Host: " smtp.lido.it ", Security: control.MailSTARTTLS, Username: "info@lido.it", Password: ptr(secret),
		},
		Advanced: control.AdvancedConfiguration{LogLevel: "warn", WebhookAttemptRetentionDays: ptr(10)},
	}
	cfg, err := ApplyConfigurationUpdate(Configuration{}, update, kr)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveConfiguration(dir, cfg); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, configurationFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Fatalf("plaintext password in %s", raw)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("mode %v", st.Mode())
	}
	back, err := LoadConfiguration(dir)
	if err != nil {
		t.Fatal(err)
	}
	if back.Mail.Host != "smtp.lido.it" || back.Advanced.LogLevel != "warn" || *back.Advanced.WebhookAttemptRetentionDays != 10 {
		t.Fatalf("round trip %+v", back)
	}
	if pw, err := kr.DecryptString(back.Mail.PasswordEncrypted); err != nil || pw != secret {
		t.Fatalf("password %q %v", pw, err)
	}
	view := ConfigurationView(back)
	if !view.Mail.PasswordSet {
		t.Fatal("password_set")
	}

	// Omitted password keeps it, "" removes it.
	update.Mail.Password = nil
	kept, _ := ApplyConfigurationUpdate(back, update, kr)
	if kept.Mail.PasswordEncrypted != back.Mail.PasswordEncrypted {
		t.Fatal("omitted password not kept")
	}
	update.Mail.Password = ptr("")
	if removed, _ := ApplyConfigurationUpdate(back, update, kr); removed.Mail.PasswordEncrypted != "" {
		t.Fatal("empty password not removed")
	}

	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfiguration(dir); err == nil {
		t.Fatal("corrupted file accepted")
	}
}

func TestValidateConfiguration_Fields(t *testing.T) {
	kr := testKeyRing(t)
	ok := Configuration{Mail: MailConfiguration{Host: "smtp.lido.it", Security: control.MailSTARTTLS, Username: "info@lido.it"}}
	if err := ValidateConfiguration(t.TempDir(), ok, kr); err != nil {
		t.Fatalf("valid: %v", err)
	}
	if err := ValidateConfiguration(t.TempDir(), Configuration{Mail: MailConfiguration{Security: control.MailNone}}, kr); err != nil {
		t.Fatalf("mail off: %v", err)
	}
	tests := map[string]func(c *Configuration){
		"mail.security":      func(c *Configuration) { c.Mail.Security = "ssl" },
		"mail.host":          func(c *Configuration) { c.Mail.Host = "smtp://smtp.lido.it" },
		"mail.port":          func(c *Configuration) { c.Mail.Port = 70000 },
		"mail.username":      func(c *Configuration) { c.Mail.Username = "a\r\nb@lido.it" },
		"mail.from":          func(c *Configuration) { c.Mail.Username = "user" },
		"advanced.log_level": func(c *Configuration) { c.Advanced.LogLevel = "trace" },
		"advanced.webhook_attempt_retention_days": func(c *Configuration) { c.Advanced.WebhookAttemptRetentionDays = ptr(0) },
		"advanced.session_idle_timeout":           func(c *Configuration) { c.Advanced.SessionIdleTimeout = "5m" },
	}
	for field, mut := range tests {
		t.Run(field, func(t *testing.T) {
			c := ok
			mut(&c)
			err := ValidateConfiguration(t.TempDir(), c, kr)
			var fe *control.InvalidFieldsError
			if !errors.As(err, &fe) || !errors.Is(err, control.ErrInvalidSettings) {
				t.Fatalf("%v", err)
			}
			found := false
			for _, f := range fe.Fields {
				found = found || f.Field == field
			}
			if !found {
				t.Fatalf("fields %+v, want %s", fe.Fields, field)
			}
		})
	}
	// A value the core rejects maps back to its field.
	if err := parseErrorFields(errors.New("config: invalid: ARENILE_MAIL_FROM: must be an email address")); err == nil ||
		!strings.Contains(err.Error(), "mail.from") {
		t.Fatalf("parse error mapping: %v", err)
	}
}

// An IPv6 literal typed with or without brackets is stored without them
// and becomes a URL the core accepts ("[::1]:587", never "[[::1]]:587").
func TestConfiguration_IPv6HostRoundTripsThroughTheCore(t *testing.T) {
	kr := testKeyRing(t)
	for _, host := range []string{"[::1]", "::1", " [::1] ", "[2001:db8::25]"} {
		t.Run(host, func(t *testing.T) {
			next, err := ApplyConfigurationUpdate(Configuration{}, control.ConfigurationUpdate{Mail: control.MailConfigurationUpdate{
				Host: host, Security: control.MailSTARTTLS, Username: "info@lido.it",
			}}, kr)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Trim(strings.TrimSpace(host), "[]")
			if next.Mail.Host != want {
				t.Fatalf("stored host %q, want %q", next.Mail.Host, want)
			}
			dir := t.TempDir()
			if err := ValidateConfiguration(dir, next, kr); err != nil {
				t.Fatalf("validate: %v", err)
			}
			env, err := Overrides(next, kr)
			if err != nil {
				t.Fatal(err)
			}
			if got, wantURL := env[config.EnvSMTPURL], "smtp://info%40lido.it@["+want+"]:587"; got != wantURL {
				t.Fatalf("smtp url %q, want %q", got, wantURL)
			}
			cfg, err := DesktopConfig(dir, 4321, bytes.Repeat([]byte{7}, 32), "", env)
			if err != nil {
				t.Fatalf("core rejected the configuration: %v", err)
			}
			u, err := url.Parse(cfg.SMTPURL)
			if err != nil || u.Hostname() != want || u.Port() != "587" {
				t.Fatalf("parsed %q: host %q port %q (%v)", cfg.SMTPURL, u.Hostname(), u.Port(), err)
			}
		})
	}
	// A bracketed name that is not an IP address stays invalid.
	bad, _ := ApplyConfigurationUpdate(Configuration{}, control.ConfigurationUpdate{Mail: control.MailConfigurationUpdate{
		Host: "[smtp.lido.it]", Security: control.MailSTARTTLS, Username: "info@lido.it",
	}}, kr)
	if err := ValidateConfiguration(t.TempDir(), bad, kr); !errors.Is(err, control.ErrInvalidSettings) {
		t.Fatalf("bracketed name accepted: %v", err)
	}
}
