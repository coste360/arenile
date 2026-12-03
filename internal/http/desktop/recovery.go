package desktop

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/coste360/arenile/internal/domain/auth"
	"github.com/coste360/arenile/internal/http/admin"
	"github.com/coste360/arenile/internal/http/api"
	"github.com/coste360/arenile/internal/http/middleware"
	"github.com/coste360/arenile/internal/http/problem"
	"github.com/coste360/arenile/internal/reqctx"
)

// RequestDesktopPasswordRecovery implements POST
// /api/desktop/v1/password-recovery/request (ADR 0031, public, loopback
// only): the launcher opens the recovery page with a new one-time token on
// this PC; the token never comes back in the response.
func (h *Handlers) RequestDesktopPasswordRecovery(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w, r) {
		return
	}
	if err := h.Control.RequestPasswordRecovery(r.Context()); err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ListDesktopRecoveryAccounts implements POST
// /api/desktop/v1/password-recovery/accounts: the active users, with the
// one-time token (checked, not consumed).
func (h *Handlers) ListDesktopRecoveryAccounts(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w, r) {
		return
	}
	var req api.DesktopRecoveryToken
	if !decode(w, r, &req) {
		return
	}
	if err := h.Control.CheckRecoveryToken(req.Token); err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	accounts, err := h.Auth.RecoveryAccounts(r.Context())
	if err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	out := api.DesktopRecoveryAccountList{Items: make([]api.DesktopRecoveryAccount, 0, len(accounts))}
	for _, a := range accounts {
		out.Items = append(out.Items, api.DesktopRecoveryAccount{Id: a.ID, Email: a.Email, Name: a.Name, Owner: a.Owner})
	}
	writeJSON(w, http.StatusOK, out)
}

// CompleteDesktopPasswordRecovery implements POST
// /api/desktop/v1/password-recovery (ADR 0031): new password, TOTP off,
// sessions closed, audit, then the browser is logged in (same cookies as
// admin.Login).
//
// As in CompleteFirstRun the input is validated BEFORE the token is
// consumed (a short password must not burn the link) and the reset runs
// inside Control.ConsumeRecoveryToken, so the token is burnt only when the
// reset succeeded (an unknown user or a database error keep it usable).
func (h *Handlers) CompleteDesktopPasswordRecovery(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w, r) {
		return
	}
	var req api.DesktopPasswordRecoveryRequest
	if !decode(w, r, &req) {
		return
	}
	if fe := validateRecovery(req); len(fe) > 0 {
		problem.Write(w, r, problem.ValidationFailed, problem.Fields(fe...))
		return
	}
	info := reqctx.From(r.Context())
	var res *auth.LoginResult
	if err := h.Control.ConsumeRecoveryToken(req.Token, func() error {
		var err error
		res, err = h.Auth.RecoverPassword(r.Context(), auth.RecoverPasswordInput{
			UserID: req.UserId, Password: req.Password, IP: info.ClientIP, UserAgent: r.UserAgent(), Source: "desktop",
		})
		return err
	}); err != nil {
		problem.Error(w, r, h.Log, err)
		return
	}
	ttl := h.Auth.SessionTTL()
	secure := middleware.CookieSecure(r, h.SecureCookies)
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the configuration (loopback HTTP on the desktop) or the TLS request
		Name: middleware.SessionCookie, Value: res.Token, Path: "/", HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds()), Expires: res.ExpiresAt,
	})
	middleware.SetCSRFCookie(w, middleware.NewCSRFToken(), secure, ttl)
	h.Log.Info("desktop password recovered", "user_id", res.Principal.UserID)
	writeJSON(w, http.StatusOK, admin.MeFromPrincipal(res.Principal))
}

// validateRecovery checks the request before the token is consumed
// (pure). Messages are Italian: they are shown next to the fields.
func validateRecovery(req api.DesktopPasswordRecoveryRequest) []api.FieldError {
	var fe []api.FieldError
	if t := strings.TrimSpace(req.Token); t == "" || len(t) > 128 {
		fe = append(fe, api.FieldError{Field: "token", Message: "Collegamento di reimpostazione mancante."})
	}
	if _, err := uuid.Parse(req.UserId); err != nil {
		fe = append(fe, api.FieldError{Field: "user_id", Message: "Scegli l'utente."})
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		fe = append(fe, api.FieldError{Field: "password", Message: "La password deve avere almeno 10 caratteri."})
	}
	return fe
}
