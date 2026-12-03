package desktop

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"strings"

	"github.com/coste360/arenile/internal/desktop/control"
	"github.com/coste360/arenile/internal/domain/auth"
	"github.com/coste360/arenile/internal/http/api"
	"github.com/coste360/arenile/internal/http/problem"
)

// MailTester sends a test email with the transport of the running server
// (wired by internal/app). control.ErrMailNotConfigured when the server has
// no SMTP transport; a *control.MailTestError (safe reason, never the
// password nor the SMTP URL) when the server refused or did not answer.
type MailTester interface {
	SendTestEmail(ctx context.Context, to string) error
}

// GetDesktopConfiguration implements GET /api/desktop/v1/configuration
// (owner, ADR 0031): never the SMTP password.
func (h *Handlers) GetDesktopConfiguration(w http.ResponseWriter, r *http.Request) {
	if !h.owner(w, r) {
		return
	}
	c, err := h.Control.Configuration(r.Context())
	if err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	writeJSON(w, http.StatusOK, configurationToAPI(c))
}

// UpdateDesktopConfiguration implements PUT /api/desktop/v1/configuration
// (owner): validated as the core would, saved, then the internal server
// restarts (202).
func (h *Handlers) UpdateDesktopConfiguration(w http.ResponseWriter, r *http.Request, _ api.UpdateDesktopConfigurationParams) {
	if !h.owner(w, r) {
		return
	}
	var req api.DesktopConfigurationUpdate
	if !decode(w, r, &req) {
		return
	}
	c, err := h.Control.UpdateConfiguration(r.Context(), configurationFromAPI(req))
	if err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	writeJSON(w, http.StatusAccepted, configurationToAPI(c))
}

// SendDesktopTestEmail implements POST
// /api/desktop/v1/configuration/mail-test (owner): a test email with the
// configuration of the running server, to `to` or to the current user.
func (h *Handlers) SendDesktopTestEmail(w http.ResponseWriter, r *http.Request, _ api.SendDesktopTestEmailParams) {
	if !h.owner(w, r) {
		return
	}
	var req api.DesktopMailTestRequest
	if r.ContentLength != 0 {
		if err := decodeOptional(r, &req); err != nil {
			problem.Write(w, r, problem.BadRequest, problem.Detail("JSON non valido o campi con formato errato."))
			return
		}
	}
	p, _ := auth.PrincipalFrom(r.Context())
	to := p.Email
	if req.To != nil {
		to = strings.TrimSpace(string(*req.To))
	}
	if a, err := mail.ParseAddress(to); err != nil || a.Address != to {
		problem.Write(w, r, problem.ValidationFailed, problem.Fields(api.FieldError{Field: "to", Message: "Inserisci un indirizzo email valido."}))
		return
	}
	if h.Mail == nil {
		problem.Error(w, r, h.Log, control.ErrMailNotConfigured)
		return
	}
	if err := h.Mail.SendTestEmail(r.Context(), to); err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	h.Log.Info("desktop test email sent", "user_id", p.UserID)
	w.WriteHeader(http.StatusNoContent)
}

// decodeOptional decodes an optional JSON body (an empty body is valid).
func decodeOptional(r *http.Request, v any) error {
	err := jsonDecoder(r).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func configurationToAPI(c control.Configuration) api.DesktopConfiguration {
	m := c.Mail
	out := api.DesktopConfiguration{
		Mail: api.DesktopMailConfiguration{
			Security: api.DesktopMailSecurity(m.Security), PasswordSet: m.PasswordSet,
			Host: optString(m.Host), Username: optString(m.Username), From: optString(m.From),
		},
		Advanced: api.DesktopAdvancedConfiguration{
			RequireTotpForOwners:        c.Advanced.RequireTOTPForOwners,
			WebhooksAllowPrivate:        c.Advanced.WebhooksAllowPrivate,
			WebhookAttemptRetentionDays: c.Advanced.WebhookAttemptRetentionDays,
		},
	}
	if out.Mail.Security == "" {
		out.Mail.Security = api.DesktopMailSecurityStarttls
	}
	if m.Port != 0 {
		port := m.Port
		out.Mail.Port = &port
	}
	if c.Advanced.LogLevel != "" {
		l := api.DesktopAdvancedConfigurationLogLevel(c.Advanced.LogLevel)
		out.Advanced.LogLevel = &l
	}
	if c.Advanced.SessionIdleTimeout != "" {
		d := api.DesktopAdvancedConfigurationSessionIdleTimeout(c.Advanced.SessionIdleTimeout)
		out.Advanced.SessionIdleTimeout = &d
	}
	return out
}

func configurationFromAPI(a api.DesktopConfigurationUpdate) control.ConfigurationUpdate {
	u := control.ConfigurationUpdate{
		Mail: control.MailConfigurationUpdate{
			Security: control.MailSecurity(a.Mail.Security), Password: a.Mail.Password,
			Host: deref(a.Mail.Host), Username: deref(a.Mail.Username), From: deref(a.Mail.From),
		},
		Advanced: control.AdvancedConfiguration{
			RequireTOTPForOwners:        a.Advanced.RequireTotpForOwners,
			WebhooksAllowPrivate:        a.Advanced.WebhooksAllowPrivate,
			WebhookAttemptRetentionDays: a.Advanced.WebhookAttemptRetentionDays,
		},
	}
	if a.Mail.Port != nil {
		u.Mail.Port = *a.Mail.Port
	}
	if a.Advanced.SessionIdleTimeout != nil {
		u.Advanced.SessionIdleTimeout = string(*a.Advanced.SessionIdleTimeout)
	}
	if a.Advanced.LogLevel != nil {
		u.Advanced.LogLevel = string(*a.Advanced.LogLevel)
	}
	return u
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
