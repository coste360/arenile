package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/coste360/arenile/internal/updates"
)

func env(m map[string]string) Lookup {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func validKey(fill byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32))
}

func TestParse_Defaults(t *testing.T) {
	cfg, err := Parse(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.DataDir != "/data" || !cfg.AutoMigrate || cfg.HoldTTL != 10*time.Minute || cfg.SessionIdleTimeout != DefaultSessionIdleTimeout ||
		cfg.LogLevel != slog.LevelInfo || cfg.Telemetry || cfg.RequireTOTPForOwners || cfg.Dev {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.UsesPostgres() {
		t.Fatal("default must be SQLite")
	}
	if cfg.SQLitePath() != filepath.FromSlash("/data/arenile.db") {
		t.Fatal(cfg.SQLitePath())
	}
	if err := cfg.ValidateServe(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("serve without base url and key must fail, got %v", err)
	}
}

func TestParse_AllValues(t *testing.T) {
	cfg, err := Parse(env(map[string]string{
		EnvAddr:                 "127.0.0.1:9000",
		EnvBaseURL:              "https://prenota.lido.it/",
		EnvDataDir:              "/var/lib/arenile",
		EnvDatabaseURL:          "postgres://u:p@db:5432/arenile?sslmode=disable",
		EnvSecretKey:            validKey(1) + "," + validKey(2),
		EnvAutoMigrate:          "false",
		EnvTLSAutocertDomains:   "Prenota.Lido.it, www.lido.it",
		EnvSMTPURL:              "smtp://user:pass@mail:587",
		EnvMailFrom:             "Lido <noreply@lido.it>",
		EnvHoldTTL:              "15m",
		EnvSessionIdleTimeout:   "8h",
		EnvLogLevel:             "debug",
		EnvTrustedProxies:       "10.0.0.0/8, 192.168.1.1",
		EnvRequireTOTPForOwners: "true",
		EnvTelemetry:            "0",
		EnvPublicReadsPerMinute: "300",
		EnvStripeAPIURL:         "http://127.0.0.1:12111/",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://prenota.lido.it" {
		t.Fatalf("base url not normalised: %q", cfg.BaseURL)
	}
	if !cfg.UsesPostgres() || cfg.AutoMigrate || cfg.HoldTTL != 15*time.Minute || cfg.SessionIdleTimeout != 8*time.Hour || cfg.LogLevel != slog.LevelDebug {
		t.Fatalf("unexpected: %+v", cfg)
	}
	if len(cfg.SecretKeys) != 2 || len(cfg.TLSAutocertDomains) != 2 || cfg.TLSAutocertDomains[0] != "prenota.lido.it" {
		t.Fatalf("lists: %+v", cfg)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[1].Bits() != 32 {
		t.Fatalf("proxies: %v", cfg.TrustedProxies)
	}
	if !cfg.RequireTOTPForOwners || !cfg.SecureCookies() {
		t.Fatal("flags")
	}
	if cfg.PublicReadsPerMinute != 300 || cfg.PublicCreationsPerMinute != 10 || cfg.StripeAPIURL != "http://127.0.0.1:12111" {
		t.Fatalf("public limits / stripe: %d %d %q", cfg.PublicReadsPerMinute, cfg.PublicCreationsPerMinute, cfg.StripeAPIURL)
	}
	if err := cfg.ValidateServe(); err != nil {
		t.Fatal(err)
	}
}

func TestParse_Invalid(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"bad bool", map[string]string{EnvAutoMigrate: "maybe"}},
		{"bad ttl", map[string]string{EnvHoldTTL: "ten"}},
		{"zero public reads", map[string]string{EnvPublicReadsPerMinute: "0"}},
		{"bad public creations", map[string]string{EnvPublicCreationsPerMinute: "many"}},
		{"stripe url not absolute", map[string]string{EnvStripeAPIURL: "localhost:12111"}},
		{"stripe url off loopback in production", map[string]string{EnvStripeAPIURL: "https://stripe-mock.example.com"}},
		{"stripe url plain http off loopback", map[string]string{EnvStripeAPIURL: "http://stripe-mock.example.com", EnvDev: "true"}},
		{"negative ttl", map[string]string{EnvHoldTTL: "-1m"}},
		{"idle timeout not a duration", map[string]string{EnvSessionIdleTimeout: "eight hours"}},
		{"idle timeout too short", map[string]string{EnvSessionIdleTimeout: "14m"}},
		{"idle timeout too long", map[string]string{EnvSessionIdleTimeout: "721h"}},
		{"bad level", map[string]string{EnvLogLevel: "verbose"}},
		{"bad cidr", map[string]string{EnvTrustedProxies: "10.0.0.0/99"}},
		{"bad base url", map[string]string{EnvBaseURL: "prenota.lido.it"}},
		{"mysql url", map[string]string{EnvDatabaseURL: "mysql://x"}},
		{"bad smtp", map[string]string{EnvSMTPURL: "http://x"}},
		{"bad mail from", map[string]string{EnvMailFrom: "not an address"}},
		{"short key", map[string]string{EnvSecretKey: base64.StdEncoding.EncodeToString([]byte("too short"))}},
		{"non base64 key", map[string]string{EnvSecretKey: "%%%"}},
		{"bootstrap owner without password", map[string]string{EnvBootstrapOwnerEmail: "a@b.it", EnvBootstrapOwnerName: "A", EnvBootstrapOwnerOrg: "Lido"}},
		{"bad update check", map[string]string{EnvUpdateCheck: "sometimes"}},
		{"bad update url", map[string]string{EnvUpdateURL: "updates.example.com/latest.json"}},
		{"bad install", map[string]string{EnvInstall: "snap"}},
		{"demo pairing user only", map[string]string{EnvDemoPairingUser: "demo@lido-demo.example"}},
		{"demo pairing establishment only", map[string]string{EnvDemoPairingEstablishment: "lido-demo"}},
		{"bootstrap owner without org", map[string]string{EnvBootstrapOwnerEmail: "a@b.it", EnvBootstrapOwnerName: "A", EnvAdminPassword: "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(env(tt.env)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("want ErrInvalid, got %v", err)
			}
		})
	}
}

func TestParse_UpdateCheck(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantCheck   bool
		wantURL     string
		wantInstall string
	}{
		{"defaults: on, Coste360 file, binary", nil, true, updates.DefaultURL, InstallBinary},
		{"off", map[string]string{EnvUpdateCheck: "false"}, false, updates.DefaultURL, InstallBinary},
		{"mirror and docker", map[string]string{EnvUpdateURL: "https://mirror.example.com/latest.json", EnvInstall: "Docker"}, true, "https://mirror.example.com/latest.json", InstallDocker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse(env(tt.env))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.UpdateCheck != tt.wantCheck || cfg.UpdateURL != tt.wantURL || cfg.Install != tt.wantInstall || cfg.Telemetry {
				t.Fatalf("got check=%v url=%q install=%q telemetry=%v", cfg.UpdateCheck, cfg.UpdateURL, cfg.Install, cfg.Telemetry)
			}
		})
	}
}

func TestConfig_MailSettings(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantFrom string
		wantDir  string
	}{
		{"explicit", map[string]string{EnvMailFrom: "Lido <noreply@lido.it>", EnvMailDir: "/tmp/mail"}, "Lido <noreply@lido.it>", "/tmp/mail"},
		{"from base url", map[string]string{EnvBaseURL: "https://prenota.lido.it"}, "noreply@prenota.lido.it", ""},
		{"dev localhost", map[string]string{EnvAddr: ":9090"}, "noreply@localhost", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse(env(tt.env))
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.EffectiveMailFrom(); got != tt.wantFrom {
				t.Fatalf("EffectiveMailFrom() = %q, want %q", got, tt.wantFrom)
			}
			if cfg.MailDir != tt.wantDir {
				t.Fatalf("MailDir = %q, want %q", cfg.MailDir, tt.wantDir)
			}
		})
	}
}

func TestParse_DevGeneratesKeyOnce(t *testing.T) {
	dir := t.TempDir()
	e := env(map[string]string{EnvDev: "true", EnvDataDir: dir})
	cfg, err := Parse(e)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GeneratedSecretKey == "" || len(cfg.SecretKeys) != 1 {
		t.Fatal("dev must generate a key")
	}
	st, err := os.Stat(filepath.Join(dir, DevKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no Unix permission bits
		t.Fatalf("key file perms %v", st.Mode().Perm())
	}
	if err := cfg.ValidateServe(); err != nil {
		t.Fatalf("dev serve must be valid without base url: %v", err)
	}
	if cfg.SecureCookies() {
		t.Fatal("dev over http must not force Secure cookies")
	}
	again, err := Parse(e)
	if err != nil {
		t.Fatal(err)
	}
	if again.GeneratedSecretKey != "" {
		t.Fatal("key must be printed only the first time")
	}
	if !bytes.Equal(again.SecretKeys[0], cfg.SecretKeys[0]) {
		t.Fatal("persisted key must be reused")
	}
}

func TestParse_ProdDoesNotGenerateKey(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Parse(env(map[string]string{EnvDataDir: dir, EnvBaseURL: "https://x.it"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.SecretKeys) != 0 || cfg.GeneratedSecretKey != "" {
		t.Fatal("production must never generate a key")
	}
	if err := cfg.ValidateServe(); err == nil {
		t.Fatal("missing key must fail in production")
	}
}

// TestParse_DesktopEdition: ARENILE_EDITION=desktop is the loopback profile
// of the desktop launcher: no public base URL needed, plain-HTTP cookies
// without Secure, and no development behaviour (Dev stays false). Anything
// but server|desktop is rejected.
func TestParse_DesktopEdition(t *testing.T) {
	e := env(map[string]string{
		EnvEdition: "desktop", EnvAddr: "127.0.0.1:18200", EnvBaseURL: "http://127.0.0.1:18200",
		EnvDataDir: t.TempDir(), EnvSecretKey: validKey(7),
	})
	cfg, err := Parse(e)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Desktop() || cfg.Dev || cfg.SecureCookies() || cfg.ValidateServe() != nil {
		t.Fatalf("desktop profile: %+v", cfg)
	}
	e = env(map[string]string{EnvEdition: "desktop", EnvDataDir: t.TempDir(), EnvSecretKey: validKey(7)})
	if cfg, err = Parse(e); err != nil || cfg.ValidateServe() != nil {
		t.Fatalf("desktop without base url must serve: %v %v", err, cfg.ValidateServe())
	}
	srv, _ := Parse(env(map[string]string{EnvBaseURL: "http://lido.example", EnvDataDir: t.TempDir(), EnvSecretKey: validKey(7)}))
	if srv.Desktop() || srv.Edition != EditionServer || !srv.SecureCookies() {
		t.Fatalf("server default: %+v", srv)
	}
	if _, err := Parse(env(map[string]string{EnvEdition: "mobile", EnvDataDir: t.TempDir()})); err == nil || !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown edition accepted: %v", err)
	}
}

func TestParse_DemoPairing(t *testing.T) {
	cfg, err := Parse(env(nil))
	if err != nil || cfg.DemoPairingUser != "" || cfg.DemoPairingEstablishment != "" {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	cfg, err = Parse(env(map[string]string{EnvDemoPairingUser: " demo@lido-demo.example ", EnvDemoPairingEstablishment: "lido-demo"}))
	if err != nil || cfg.DemoPairingUser != "demo@lido-demo.example" || cfg.DemoPairingEstablishment != "lido-demo" {
		t.Fatalf("set: %q %q %v", cfg.DemoPairingUser, cfg.DemoPairingEstablishment, err)
	}
}
