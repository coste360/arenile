package desktop

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coste360/arenile/internal/desktop/control"
	"github.com/coste360/arenile/internal/domain/auth"
	"github.com/coste360/arenile/internal/http/api"
)

func TestValidateRecovery_Scenarios(t *testing.T) {
	ok := api.DesktopPasswordRecoveryRequest{
		Token: strings.Repeat("t", 43), UserId: "0190a5b2-0000-7000-8000-000000000001", Password: "spiaggia-sicura-2027",
	}
	if fe := validateRecovery(ok); len(fe) != 0 {
		t.Fatalf("valid request rejected: %+v", fe)
	}
	tests := map[string]func(r *api.DesktopPasswordRecoveryRequest){
		"token":    func(r *api.DesktopPasswordRecoveryRequest) { r.Token = " " },
		"user_id":  func(r *api.DesktopPasswordRecoveryRequest) { r.UserId = "1; drop table users" },
		"password": func(r *api.DesktopPasswordRecoveryRequest) { r.Password = "corta" },
	}
	for field, mut := range tests {
		r := ok
		mut(&r)
		if fe := validateRecovery(r); len(fe) != 1 || fe[0].Field != field {
			t.Errorf("%s: %+v", field, fe)
		}
	}
}

// consumeSpy is a Control whose recovery token is never valid; it records
// whether the handler tried to consume it.
type consumeSpy struct {
	control.Control
	consumed int
}

func (c *consumeSpy) ConsumeRecoveryToken(string, func() error) error {
	c.consumed++
	return control.ErrRecoveryTokenInvalid
}

func TestCompleteDesktopPasswordRecovery_ValidatesBeforeConsuming(t *testing.T) {
	spy := &consumeSpy{}
	h := &Handlers{Control: spy}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.CompleteDesktopPasswordRecovery(w, httptest.NewRequest(http.MethodPost, "/api/desktop/v1/password-recovery", strings.NewReader(body)))
		return w
	}
	if w := post(`{"token":"` + strings.Repeat("t", 43) + `","user_id":"0190a5b2-0000-7000-8000-000000000001","password":"corta"}`); w.Code != http.StatusBadRequest || spy.consumed != 0 {
		t.Fatalf("short password: %d consumed=%d", w.Code, spy.consumed)
	}
	if w := post(`{not json`); w.Code != http.StatusBadRequest || spy.consumed != 0 {
		t.Fatalf("bad json: %d consumed=%d", w.Code, spy.consumed)
	}
	if w := post(`{"token":"` + strings.Repeat("t", 43) + `","user_id":"0190a5b2-0000-7000-8000-000000000001","password":"spiaggia-sicura-2027"}`); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), "recovery_token_invalid") || spy.consumed != 1 {
		t.Fatalf("invalid token: %d %s consumed=%d", w.Code, w.Body, spy.consumed)
	}
}

// fakeMail is a MailTester that records the recipient.
type fakeMail struct {
	err error
	to  string
}

func (f *fakeMail) SendTestEmail(_ context.Context, to string) error {
	f.to = to
	return f.err
}

func TestConfigurationMapping_RoundTrip(t *testing.T) {
	port, days := 465, 10
	host, user, from := "smtp.lido.it", "info@lido.it", "Lido <p@lido.it>"
	pw := ""
	level := api.DesktopAdvancedConfigurationLogLevelWarn
	idle := api.N8h
	u := configurationFromAPI(api.DesktopConfigurationUpdate{
		Mail: api.DesktopMailConfigurationUpdate{
			Host: &host, Port: &port, Security: api.DesktopMailSecurityTls, Username: &user, Password: &pw, From: &from,
		},
		Advanced: api.DesktopAdvancedConfiguration{LogLevel: &level, WebhookAttemptRetentionDays: &days, SessionIdleTimeout: &idle},
	})
	if u.Mail.Host != host || u.Mail.Port != 465 || u.Mail.Security != control.MailTLS || u.Mail.Password == nil || *u.Mail.Password != "" ||
		u.Advanced.LogLevel != "warn" || *u.Advanced.WebhookAttemptRetentionDays != 10 || u.Advanced.SessionIdleTimeout != "8h" {
		t.Fatalf("from API: %+v", u)
	}
	out := configurationToAPI(control.Configuration{Mail: control.MailConfiguration{PasswordSet: true}})
	if out.Mail.Security != api.DesktopMailSecurityStarttls || !out.Mail.PasswordSet || out.Mail.Host != nil || out.Mail.Port != nil || out.Advanced.LogLevel != nil {
		t.Fatalf("to API: %+v", out)
	}
}

func TestSendDesktopTestEmail_Scenarios(t *testing.T) {
	owner := &auth.Principal{Kind: auth.PrincipalUser, UserID: "u1", Email: "anna@lido-test.it", Grants: []auth.Grant{{OrganizationID: "o1", Role: auth.RoleOwner}}}
	cashier := &auth.Principal{Kind: auth.PrincipalUser, UserID: "u2", Email: "b@lido-test.it", Grants: []auth.Grant{{OrganizationID: "o1", Role: auth.RoleCashier}}}
	tests := []struct {
		name      string
		principal *auth.Principal
		mail      MailTester
		body      string
		code      int
		contains  string
	}{
		{"sent to the current user", owner, &fakeMail{}, "", http.StatusNoContent, ""},
		{"explicit recipient", owner, &fakeMail{}, `{"to":"x@lido-test.it"}`, http.StatusNoContent, ""},
		{"invalid recipient", owner, &fakeMail{}, `{"to":"not an address"}`, http.StatusBadRequest, ""},
		{"not an owner", cashier, &fakeMail{}, "", http.StatusForbidden, "forbidden"},
		{"no tester", owner, nil, "", http.StatusConflict, "mail_not_configured"},
		{"not smtp", owner, &fakeMail{err: control.ErrMailNotConfigured}, "", http.StatusConflict, "mail_not_configured"},
		{"refused", owner, &fakeMail{err: &control.MailTestError{Reason: "smtp auth: 535 rejected"}}, "", http.StatusUnprocessableEntity, "535 rejected"},
		{"unexpected", owner, &fakeMail{err: errors.New("boom")}, "", http.StatusInternalServerError, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handlers{Control: &consumeSpy{}, Mail: tt.mail, Log: slog.New(slog.DiscardHandler)}
			r := httptest.NewRequest(http.MethodPost, "/api/desktop/v1/configuration/mail-test", strings.NewReader(tt.body))
			r = r.WithContext(auth.WithPrincipal(r.Context(), tt.principal))
			w := httptest.NewRecorder()
			h.SendDesktopTestEmail(w, r, api.SendDesktopTestEmailParams{})
			if w.Code != tt.code || !strings.Contains(w.Body.String(), tt.contains) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if f, ok := tt.mail.(*fakeMail); ok && tt.code == http.StatusNoContent {
				want := "anna@lido-test.it"
				if tt.body != "" {
					want = "x@lido-test.it"
				}
				if f.to != want {
					t.Fatalf("recipient %q", f.to)
				}
			}
		})
	}
}
