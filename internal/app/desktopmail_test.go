package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coste360/arenile/internal/clock"
	"github.com/coste360/arenile/internal/desktop/control"
	"github.com/coste360/arenile/internal/domain/notify"
)

type stubTransport struct {
	kind string
	err  error
	sent []notify.Email
}

func (s *stubTransport) Kind() string { return s.kind }

func (s *stubTransport) Send(_ context.Context, e notify.Email) (string, error) {
	s.sent = append(s.sent, e)
	return e.MessageID, s.err
}

func TestDesktopMail_SendTestEmail(t *testing.T) {
	clk := clock.NewFake(time.Date(2027, 7, 1, 9, 0, 0, 0, time.UTC))
	const url = "smtps://info%40lido.it:segreto-2027@smtp.lido.it:465"
	tests := []struct {
		name    string
		tr      *stubTransport
		wantErr error
		reason  string
	}{
		{"log transport", &stubTransport{kind: notify.TransportLog}, control.ErrMailNotConfigured, ""},
		{"file transport", &stubTransport{kind: notify.TransportFile}, control.ErrMailNotConfigured, ""},
		{"sent", &stubTransport{kind: notify.TransportSMTP}, nil, ""},
		{
			"refused, password redacted",
			&stubTransport{kind: notify.TransportSMTP, err: fmt.Errorf("%w: smtp auth: 535 bad segreto-2027", notify.ErrPermanent)},
			control.ErrMailTestFailed, "smtp auth: 535 bad ***",
		},
		{
			"unreachable",
			&stubTransport{kind: notify.TransportSMTP, err: errors.New("notify: smtp connect smtp.lido.it: connection refused")},
			control.ErrMailTestFailed, "smtp connect smtp.lido.it: connection refused",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := desktopMail{transport: tt.tr, smtpURL: url, from: "info@lido.it", host: "127.0.0.1", clock: clk}
			err := m.SendTestEmail(context.Background(), "anna@lido-test.it")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err %v, want %v", err, tt.wantErr)
			}
			var mte *control.MailTestError
			if tt.reason != "" && (!errors.As(err, &mte) || mte.Reason != tt.reason) {
				t.Fatalf("reason %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "segreto-2027") {
				t.Fatal("password in the error")
			}
			if tt.tr.kind == notify.TransportSMTP {
				if len(tt.tr.sent) != 1 || tt.tr.sent[0].To != "anna@lido-test.it" || tt.tr.sent[0].From != "info@lido.it" || !tt.tr.sent[0].Date.Equal(clk.Now()) {
					t.Fatalf("sent %+v", tt.tr.sent)
				}
			}
		})
	}
}
