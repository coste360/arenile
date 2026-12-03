package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/coste360/arenile/internal/config"
	"github.com/coste360/arenile/internal/crypto"
	"github.com/coste360/arenile/internal/desktop/control"
)

// Configuration of the internal server editable from the panel (ADR 0031):
// outgoing mail and a closed list of advanced options. It is persisted in
// <data dir>/desktop-config.json; the SMTP password is stored encrypted
// with the installation secret key (crypto.KeyRing), never in clear.
// Pointer and empty fields mean "default of the core".
type Configuration struct {
	Mail     MailConfiguration     `json:"mail"`
	Advanced AdvancedConfiguration `json:"advanced"`
}

// MailConfiguration is the outgoing mail section on disk.
type MailConfiguration struct {
	Host     string               `json:"host,omitempty"`
	Port     int                  `json:"port,omitempty"`
	Security control.MailSecurity `json:"security,omitempty"`
	Username string               `json:"username,omitempty"`
	// PasswordEncrypted is crypto.KeyRing.EncryptString of the password.
	PasswordEncrypted string `json:"password_encrypted,omitempty"`
	From              string `json:"from,omitempty"`
}

// AdvancedConfiguration is the advanced section on disk.
type AdvancedConfiguration struct {
	LogLevel                    string `json:"log_level,omitempty"`
	RequireTOTPForOwners        *bool  `json:"require_totp_for_owners,omitempty"`
	WebhooksAllowPrivate        *bool  `json:"webhooks_allow_private,omitempty"`
	WebhookAttemptRetentionDays *int   `json:"webhook_attempt_retention_days,omitempty"`
	SessionIdleTimeout          string `json:"session_idle_timeout,omitempty"`
}

const (
	configurationFile    = "desktop-config.json"
	configurationVersion = 1
	defaultSMTPPort      = 587
	defaultSMTPSPort     = 465
)

// configurationOnDisk is the file format: the configuration plus a schema marker.
type configurationOnDisk struct {
	Version int `json:"version"`
	Configuration
}

// overrideKeys is the closed list of core environment keys the
// configuration may set (ADR 0031). Anything else is ignored by
// DesktopConfig, and the fixed profile keys always win.
var overrideKeys = map[string]string{
	config.EnvSMTPURL:                     "mail.host",
	config.EnvMailFrom:                    "mail.from",
	config.EnvLogLevel:                    "advanced.log_level",
	config.EnvRequireTOTPForOwners:        "advanced.require_totp_for_owners",
	config.EnvWebhooksAllowPrivate:        "advanced.webhooks_allow_private",
	config.EnvWebhookAttemptRetentionDays: "advanced.webhook_attempt_retention_days",
	config.EnvSessionIdleTimeout:          "advanced.session_idle_timeout",
}

// MailEnabled reports whether outgoing mail is configured.
func (c Configuration) MailEnabled() bool { return strings.TrimSpace(c.Mail.Host) != "" }

// SMTPPort is the configured port or the default of the security mode.
func (m MailConfiguration) SMTPPort() int {
	if m.Port != 0 {
		return m.Port
	}
	if m.Security == control.MailTLS {
		return defaultSMTPSPort
	}
	return defaultSMTPPort
}

// Overrides returns the core environment entries of cfg (pure apart from
// the decryption of the SMTP password with keys): ARENILE_SMTP_URL
// (smtp:// with STARTTLS, smtps:// for implicit TLS, ?tls=none to send in
// clear), ARENILE_MAIL_FROM (the SMTP user when it is an address) and the
// advanced options that differ from the default. Only keys of the closed
// list are produced. keys may be nil when no password is stored.
func Overrides(cfg Configuration, keys *crypto.KeyRing) (map[string]string, error) {
	env := map[string]string{}
	if cfg.MailEnabled() {
		m := cfg.Mail
		u := url.URL{Scheme: "smtp", Host: net.JoinHostPort(normalizeHost(m.Host), strconv.Itoa(m.SMTPPort()))}
		switch m.Security {
		case control.MailTLS:
			u.Scheme = "smtps"
		case control.MailNone:
			u.RawQuery = "tls=none"
		}
		if m.Username != "" {
			u.User = url.User(m.Username)
			if m.PasswordEncrypted != "" {
				if keys == nil {
					return nil, errors.New("desktop: configuration: no key to decrypt the SMTP password")
				}
				pw, err := keys.DecryptString(m.PasswordEncrypted)
				if err != nil {
					return nil, fmt.Errorf("desktop: configuration: SMTP password: %w", err)
				}
				u.User = url.UserPassword(m.Username, pw)
			}
		}
		env[config.EnvSMTPURL] = u.String()
		switch {
		case strings.TrimSpace(m.From) != "":
			env[config.EnvMailFrom] = strings.TrimSpace(m.From)
		case looksLikeAddress(m.Username):
			env[config.EnvMailFrom] = m.Username
		}
	}
	a := cfg.Advanced
	if a.LogLevel != "" {
		env[config.EnvLogLevel] = a.LogLevel
	}
	if a.RequireTOTPForOwners != nil {
		env[config.EnvRequireTOTPForOwners] = strconv.FormatBool(*a.RequireTOTPForOwners)
	}
	if a.WebhooksAllowPrivate != nil {
		env[config.EnvWebhooksAllowPrivate] = strconv.FormatBool(*a.WebhooksAllowPrivate)
	}
	if a.WebhookAttemptRetentionDays != nil {
		env[config.EnvWebhookAttemptRetentionDays] = strconv.Itoa(*a.WebhookAttemptRetentionDays)
	}
	if a.SessionIdleTimeout != "" {
		env[config.EnvSessionIdleTimeout] = a.SessionIdleTimeout
	}
	return env, nil
}

func looksLikeAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == strings.TrimSpace(s)
}

// ValidateConfiguration checks cfg (field names as in the API, messages in
// Italian: they are shown next to the fields) and then runs config.Parse
// on the merged configuration, so a value the server edition would reject
// is rejected here too. The result is a *control.InvalidFieldsError or nil.
func ValidateConfiguration(dataDir string, cfg Configuration, keys *crypto.KeyRing) error {
	var fe []control.FieldError
	add := func(field, msg string) { fe = append(fe, control.FieldError{Field: field, Message: msg}) }
	m := cfg.Mail
	switch m.Security {
	case control.MailSTARTTLS, control.MailTLS, control.MailNone:
	default:
		add("mail.security", "Scegli il tipo di connessione sicura.")
	}
	if cfg.MailEnabled() && !validHost(m.Host) {
		add("mail.host", "Inserisci il nome del server SMTP, ad esempio smtp.mio-provider.it.")
	}
	if m.Port < 0 || m.Port > 65535 {
		add("mail.port", "La porta deve essere un numero tra 1 e 65535.")
	}
	if len(m.Username) > 256 || strings.ContainsAny(m.Username, "\r\n") {
		add("mail.username", "Nome utente non valido.")
	}
	switch {
	case len(m.From) > 320:
		add("mail.from", "Mittente troppo lungo.")
	case strings.TrimSpace(m.From) != "":
		if _, err := mail.ParseAddress(m.From); err != nil {
			add("mail.from", "Inserisci un indirizzo email, ad esempio Lido Aurora <prenotazioni@lidoaurora.it>.")
		}
	case cfg.MailEnabled() && !looksLikeAddress(m.Username):
		add("mail.from", "Indica l'indirizzo del mittente delle email.")
	}
	a := cfg.Advanced
	switch a.LogLevel {
	case "", "debug", "info", "warn", "error":
	default:
		add("advanced.log_level", "Livello di dettaglio non valido.")
	}
	if d := a.WebhookAttemptRetentionDays; d != nil && (*d < 1 || *d > 365) {
		add("advanced.webhook_attempt_retention_days", "Indica un numero di giorni tra 1 e 365.")
	}
	switch a.SessionIdleTimeout {
	case "", "15m", "1h", "8h", "24h", "168h", "720h":
	default:
		add("advanced.session_idle_timeout", "Durata non valida.")
	}
	if len(fe) > 0 {
		return &control.InvalidFieldsError{Fields: fe}
	}
	env, err := Overrides(cfg, keys)
	if err != nil {
		return err
	}
	// The fixed profile keys are valid by construction: any error comes
	// from the overrides. Port and key are placeholders.
	if _, err := DesktopConfig(dataDir, 1, make([]byte, 32), "", env); err != nil {
		return parseErrorFields(err)
	}
	return nil
}

// parseErrorFields maps a config.Parse error to the fields of the
// configuration (the core prefixes every error with the variable name).
func parseErrorFields(err error) error {
	msg := err.Error()
	var fe []control.FieldError
	for _, k := range slices.Sorted(maps.Keys(overrideKeys)) {
		if strings.Contains(msg, k+":") {
			fe = append(fe, control.FieldError{Field: overrideKeys[k], Message: "Valore non accettato dal server."})
		}
	}
	if len(fe) == 0 {
		return fmt.Errorf("%w: %w", control.ErrInvalidSettings, err)
	}
	return &control.InvalidFieldsError{Fields: fe}
}

// normalizeHost trims h and removes the brackets of an IPv6 literal
// ("[::1]" is stored as "::1"): Overrides adds them back with
// net.JoinHostPort.
func normalizeHost(h string) string {
	h = strings.TrimSpace(h)
	if len(h) > 2 && h[0] == '[' && h[len(h)-1] == ']' && net.ParseIP(h[1:len(h)-1]) != nil {
		return h[1 : len(h)-1]
	}
	return h
}

// validHost accepts a DNS name or an IP address without brackets (no
// scheme, port, path or credentials: the URL is composed by Overrides).
func validHost(h string) bool {
	h = strings.TrimSpace(h)
	if h == "" || len(h) > 253 {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

// LoadConfiguration reads <dataDir>/desktop-config.json; a missing file is
// the default configuration (no outgoing mail, core defaults).
func LoadConfiguration(dataDir string) (Configuration, error) {
	cfg := Configuration{Mail: MailConfiguration{Security: control.MailSTARTTLS}}
	b, err := os.ReadFile(filepath.Join(dataDir, configurationFile))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("desktop: read configuration: %w", err)
	}
	f := configurationOnDisk{Configuration: cfg}
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&f); err != nil {
		return cfg, fmt.Errorf("desktop: configuration file is corrupted: %w", err)
	}
	if f.Mail.Security == "" {
		f.Mail.Security = control.MailSTARTTLS
	}
	return f.Configuration, nil
}

// SaveConfiguration writes <dataDir>/desktop-config.json atomically (0600).
func SaveConfiguration(dataDir string, cfg Configuration) error {
	b, err := json.MarshalIndent(configurationOnDisk{Version: configurationVersion, Configuration: cfg}, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, configurationFile)
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return fmt.Errorf("desktop: write configuration: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("desktop: write configuration: %w", err)
	}
	return nil
}

// ConfigurationView is the configuration as returned to the panel (no password).
func ConfigurationView(cfg Configuration) control.Configuration {
	m := cfg.Mail
	return control.Configuration{
		Mail: control.MailConfiguration{
			Host: m.Host, Port: m.Port, Security: m.Security, Username: m.Username,
			PasswordSet: m.PasswordEncrypted != "", From: m.From,
		},
		Advanced: control.AdvancedConfiguration(cfg.Advanced),
	}
}

// ApplyConfigurationUpdate returns the stored configuration for u: an
// omitted password keeps the current one, "" removes it, any other value
// is encrypted with keys.
func ApplyConfigurationUpdate(current Configuration, u control.ConfigurationUpdate, keys *crypto.KeyRing) (Configuration, error) {
	next := Configuration{
		Mail: MailConfiguration{
			Host: normalizeHost(u.Mail.Host), Port: u.Mail.Port, Security: u.Mail.Security,
			Username: strings.TrimSpace(u.Mail.Username), PasswordEncrypted: current.Mail.PasswordEncrypted,
			From: strings.TrimSpace(u.Mail.From),
		},
		Advanced: AdvancedConfiguration(u.Advanced),
	}
	if u.Mail.Password != nil {
		switch pw := *u.Mail.Password; {
		case pw == "":
			next.Mail.PasswordEncrypted = ""
		case len(pw) > 256:
			return Configuration{}, &control.InvalidFieldsError{Fields: []control.FieldError{{Field: "mail.password", Message: "Password troppo lunga."}}}
		case keys == nil:
			return Configuration{}, errors.New("desktop: configuration: no key to encrypt the SMTP password")
		default:
			enc, err := keys.EncryptString(pw)
			if err != nil {
				return Configuration{}, fmt.Errorf("desktop: configuration: encrypt the SMTP password: %w", err)
			}
			next.Mail.PasswordEncrypted = enc
		}
	}
	return next, nil
}
