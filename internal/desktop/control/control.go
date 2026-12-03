// Package control is the port between the HTTP layer of the core and the
// desktop launcher runtime (spec 29.1). It has no dependencies beyond the
// standard library and internal/domain/meta, so the server binary can carry
// the /api/desktop/v1 handlers without importing the launcher (keyring,
// TLS certificate generation, tray).
//
// The implementation is internal/desktop.Runtime, passed to the core with
// app.WithDesktop. On the server edition no Control is wired and the
// /api/desktop/v1 operations answer 404 not_found.
package control

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coste360/arenile/internal/domain/meta"
)

// Errors mapped by internal/http/problem.
var (
	// ErrLoopbackRequired: request not from 127.0.0.1/::1 (403 loopback_required).
	ErrLoopbackRequired = errors.New("desktop: loopback required")
	// ErrSetupTokenInvalid: missing, wrong or already used setup token (403 setup_token_invalid).
	ErrSetupTokenInvalid = errors.New("desktop: setup token invalid")
	// ErrSetupCompleted: users already exist (409 setup_completed).
	ErrSetupCompleted = errors.New("desktop: setup already completed")
	// ErrBackupNotFound: unknown backup name (404 not_found).
	ErrBackupNotFound = errors.New("desktop: backup not found")
	// ErrBackupInProgress: another backup or restore is running (409 conflict).
	ErrBackupInProgress = errors.New("desktop: backup in progress")
	// ErrInvalidSettings: settings rejected (400 validation_failed).
	ErrInvalidSettings = errors.New("desktop: invalid settings")
	// ErrRecoveryTokenInvalid: missing, wrong, expired or already used
	// password recovery token (403 recovery_token_invalid, ADR 0031).
	ErrRecoveryTokenInvalid = errors.New("desktop: recovery token invalid")
	// ErrRecoveryRateLimited: a recovery page was opened less than
	// RecoveryRequestInterval ago (429 rate_limited).
	ErrRecoveryRateLimited = errors.New("desktop: password recovery requested too often")
	// ErrMailNotConfigured: the running server has no SMTP transport (409
	// mail_not_configured).
	ErrMailNotConfigured = errors.New("desktop: outgoing mail not configured")
	// ErrMailTestFailed: the SMTP server refused or did not answer the test
	// email (422 mail_test_failed); see MailTestError.
	ErrMailTestFailed = errors.New("desktop: test email failed")
)

// RecoveryRequestInterval is the minimum interval between two password
// recovery requests (ADR 0031): a foreign web page calling the loopback
// address can at most make the page appear on the screen, not flood it.
const RecoveryRequestInterval = 5 * time.Second

// FieldError is a rejected field of a desktop request (api.FieldError).
type FieldError struct {
	Field   string
	Message string
}

// InvalidFieldsError carries the field errors of a rejected configuration;
// errors.Is(err, ErrInvalidSettings) holds (400 validation_failed with
// errors[]).
type InvalidFieldsError struct {
	Fields []FieldError
}

func (e *InvalidFieldsError) Error() string {
	names := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		names[i] = f.Field
	}
	return fmt.Sprintf("desktop: invalid configuration: %s", strings.Join(names, ", "))
}

// Is makes the error match ErrInvalidSettings.
func (e *InvalidFieldsError) Is(target error) bool { return target == ErrInvalidSettings }

// MailTestError is a failed test email; Reason is safe to show (never the
// password nor the SMTP URL with credentials).
type MailTestError struct {
	Reason string
}

func (e *MailTestError) Error() string { return "desktop: test email failed: " + e.Reason }

// Is makes the error match ErrMailTestFailed.
func (e *MailTestError) Is(target error) bool { return target == ErrMailTestFailed }

// Settings are the desktop app settings (api.DesktopSettings), persisted by
// the launcher in <data dir>/desktop.json.
type Settings struct {
	BackupDir       string `json:"backup_dir"`
	BackupRetention int    `json:"backup_retention"`
	BackupDaily     bool   `json:"backup_daily"`
	BackupOnExit    bool   `json:"backup_on_exit"`
	UpdateCheck     bool   `json:"update_check"`
	Autostart       bool   `json:"autostart"`
	LANEnabled      bool   `json:"lan_enabled"`
	LANPort         int    `json:"lan_port"`
	// KeepRunningInTray: closing the panel window hides it instead of
	// quitting (Windows; macOS always hides, spec 29.1).
	KeepRunningInTray bool `json:"keep_running_in_tray"`
}

// BackupReason tells why a backup was made (api.DesktopBackupReason).
type BackupReason string

// Backup reasons.
const (
	BackupManual     BackupReason = "manual"
	BackupDaily      BackupReason = "daily"
	BackupExit       BackupReason = "exit"
	BackupPreRestore BackupReason = "pre_restore"
)

// Backup is a backup file in the backup directory (api.DesktopBackup).
// Name is a bare file name, never a path.
type Backup struct {
	Name      string
	SizeBytes int64
	CreatedAt time.Time
	Reason    BackupReason
}

// MailSecurity is the encryption of the SMTP connection
// (api.DesktopMailSecurity).
type MailSecurity string

// Mail security modes.
const (
	MailSTARTTLS MailSecurity = "starttls"
	MailTLS      MailSecurity = "tls"
	MailNone     MailSecurity = "none"
)

// MailConfiguration is the outgoing mail section of the configuration
// (api.DesktopMailConfiguration). The password is never returned.
type MailConfiguration struct {
	// Host empty: sending emails is off.
	Host string
	// Port 0: the default of Security (587, or 465 for tls).
	Port        int
	Security    MailSecurity
	Username    string
	PasswordSet bool
	From        string
}

// MailConfigurationUpdate is the outgoing mail section of an update.
// Password nil keeps the saved password, "" removes it.
type MailConfigurationUpdate struct {
	Host     string
	Port     int
	Security MailSecurity
	Username string
	Password *string
	From     string
}

// AdvancedConfiguration are the server environment variables offered on
// the desktop (api.DesktopAdvancedConfiguration); zero values mean the
// default of the core.
type AdvancedConfiguration struct {
	LogLevel                    string
	RequireTOTPForOwners        *bool
	WebhooksAllowPrivate        *bool
	WebhookAttemptRetentionDays *int
	// SessionIdleTimeout is a Go duration among the offered choices ("" = default).
	SessionIdleTimeout string
}

// Configuration is the configuration of the internal server editable from
// the panel (ADR 0031, api.DesktopConfiguration).
type Configuration struct {
	Mail     MailConfiguration
	Advanced AdvancedConfiguration
}

// ConfigurationUpdate is a full replacement of the configuration
// (api.DesktopConfigurationUpdate).
type ConfigurationUpdate struct {
	Mail     MailConfigurationUpdate
	Advanced AdvancedConfiguration
}

// Control is implemented by the desktop runtime.
type Control interface {
	// RuntimeProvider reports edition desktop and the local/LAN mode.
	meta.RuntimeProvider
	// ConsumeSetupToken checks the one-time first-run token in constant
	// time (ErrSetupTokenInvalid otherwise), runs complete (the owner
	// creation) and invalidates the token only when complete returned nil,
	// so a failed creation never burns the link. Errors of complete are
	// returned unchanged.
	ConsumeSetupToken(token string, complete func() error) error
	// Settings returns the current settings.
	Settings(ctx context.Context) (Settings, error)
	// UpdateSettings validates, persists and applies the settings (starts
	// or stops the LAN listener, toggles autostart).
	UpdateSettings(ctx context.Context, s Settings) (Settings, error)
	// Backups lists the backups, newest first, and the backup directory.
	Backups(ctx context.Context) (dir string, items []Backup, err error)
	// BackupNow makes a consistent backup (VACUUM INTO) and prunes the
	// automatic ones beyond the retention.
	BackupNow(ctx context.Context, reason BackupReason) (Backup, error)
	// ScheduleRestore validates the backup and asks the launcher to restart
	// the internal server with it (the current database is kept as a
	// pre_restore backup).
	ScheduleRestore(ctx context.Context, name string) (Backup, error)

	// Configuration returns the configuration of the internal server
	// (ADR 0031), without the SMTP password.
	Configuration(ctx context.Context) (Configuration, error)
	// UpdateConfiguration validates the configuration as the core would
	// (*InvalidFieldsError), persists it (SMTP password encrypted with the
	// installation key) and asks the launcher to restart the internal
	// server with it.
	UpdateConfiguration(ctx context.Context, u ConfigurationUpdate) (Configuration, error)

	// RequestPasswordRecovery has the launcher open the recovery page on
	// this PC with the one-time recovery token: the one still valid, if
	// any (a repeated request never invalidates a recovery in progress),
	// otherwise a new one. The token is never returned to the caller.
	// ErrRecoveryRateLimited within RecoveryRequestInterval of the last one.
	RequestPasswordRecovery(ctx context.Context) error
	// CheckRecoveryToken checks the recovery token in constant time without
	// consuming it (ErrRecoveryTokenInvalid otherwise).
	CheckRecoveryToken(token string) error
	// ConsumeRecoveryToken checks the token, runs complete (the password
	// reset) and invalidates the token only when complete returned nil.
	// Errors of complete are returned unchanged.
	ConsumeRecoveryToken(token string, complete func() error) error
}
