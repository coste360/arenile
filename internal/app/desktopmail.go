package app

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/coste360/arenile/internal/clock"
	"github.com/coste360/arenile/internal/desktop/control"
	"github.com/coste360/arenile/internal/domain/notify"
	desktophttp "github.com/coste360/arenile/internal/http/desktop"
	"github.com/coste360/arenile/internal/store"
)

var _ desktophttp.MailTester = desktopMail{}

// desktopMail sends the test email of the desktop configuration page (ADR
// 0031) synchronously through the transport of the running server, so the
// operator sees at once whether the SMTP server accepts it.
type desktopMail struct {
	transport notify.Transport
	smtpURL   string
	from      string
	host      string
	clock     clock.Clock
}

// desktopMail returns the MailTester of the desktop edition (nil on the
// server edition: the desktop API answers 404 there anyway).
func (a *App) desktopMail() desktophttp.MailTester {
	if a.opts.desktop == nil || a.mailTransport == nil {
		return nil
	}
	host := "localhost"
	if u, err := url.Parse(a.cfg.EffectiveBaseURL()); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	return desktopMail{
		transport: a.mailTransport, smtpURL: a.cfg.SMTPURL, from: a.cfg.EffectiveMailFrom(),
		host: host, clock: a.opts.clock,
	}
}

// SendTestEmail implements desktophttp.MailTester.
func (m desktopMail) SendTestEmail(ctx context.Context, to string) error {
	if m.transport.Kind() != notify.TransportSMTP {
		return control.ErrMailNotConfigured
	}
	id := store.NewID()
	_, err := m.transport.Send(ctx, notify.Email{
		From: m.from, To: to, Subject: "Arenile: email di prova",
		Text: "Questa è un'email di prova inviata da Arenile.\n\n" +
			"Se la stai leggendo, la posta in uscita è configurata correttamente: " +
			"conferme, promemoria e avvisi partiranno da questo indirizzo.\n",
		DedupeID: id, MessageID: id + "@" + m.host, Date: m.clock.Now(),
	})
	if err != nil {
		return &control.MailTestError{Reason: m.safeReason(err)}
	}
	return nil
}

// safeReason is the transport error without package prefixes and without
// the SMTP password, should a server ever echo it.
func (m desktopMail) safeReason(err error) string {
	msg := err.Error()
	if errors.Is(err, notify.ErrPermanent) {
		msg = strings.Replace(msg, notify.ErrPermanent.Error()+": ", "", 1)
	}
	msg = strings.TrimPrefix(msg, "notify: ")
	if u, perr := url.Parse(m.smtpURL); perr == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok && pw != "" {
			msg = strings.ReplaceAll(msg, pw, "***")
		}
	}
	return msg
}
