package desktop

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coste360/arenile/internal/clock"
	"github.com/coste360/arenile/internal/desktop/control"
)

func TestRecoveryToken_Lifecycle(t *testing.T) {
	clk := clock.NewFake(time.Date(2027, 7, 1, 8, 0, 0, 0, time.UTC))
	rt := NewRecoveryToken(clk)
	if err := rt.Check(""); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
		t.Fatalf("no token issued: empty string accepted: %v", err)
	}
	tok, err := rt.Issue()
	if err != nil || len(tok) != 43 {
		t.Fatalf("issue %q %v", tok, err)
	}
	for name, bad := range map[string]string{"empty": "", "wrong": tok[:42] + "x", "prefix": tok[:20], "longer": tok + "x"} {
		if err := rt.Check(bad); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
	if err := rt.Check(tok); err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := rt.Check(tok); err != nil {
		t.Fatalf("check consumed the token: %v", err)
	}

	// A failed step keeps the token; a successful one burns it.
	boom := errors.New("db busy")
	if err := rt.Consume(tok, func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("complete error not returned: %v", err)
	}
	ran := 0
	if err := rt.Consume(tok, func() error { ran++; return nil }); err != nil || ran != 1 {
		t.Fatalf("consume: %v ran=%d", err, ran)
	}
	if err := rt.Consume(tok, func() error { ran++; return nil }); !errors.Is(err, control.ErrRecoveryTokenInvalid) || ran != 1 {
		t.Fatalf("replay: %v ran=%d", err, ran)
	}

	// A new request replaces the previous token.
	first, _ := rt.Issue()
	second, _ := rt.Issue()
	if first == second {
		t.Fatal("tokens must differ")
	}
	if err := rt.Check(first); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
		t.Fatalf("replaced token still valid: %v", err)
	}

	// Expiry after RecoveryTokenTTL on the injected clock.
	clk.Advance(RecoveryTokenTTL - time.Second)
	if err := rt.Check(second); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	clk.Advance(time.Second)
	if err := rt.Consume(second, nil); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
		t.Fatalf("expired token accepted: %v", err)
	}
	var nilToken *RecoveryToken
	if err := nilToken.Consume("x", nil); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
		t.Fatalf("nil holder: %v", err)
	}
}

func TestConcurrency_RecoveryTokenConsumedOnce(t *testing.T) {
	rt := NewRecoveryToken(clock.NewFake(time.Date(2027, 7, 1, 8, 0, 0, 0, time.UTC)))
	tok, _ := rt.Issue()
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if rt.Consume(tok, func() error { return nil }) == nil {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatalf("consumed %d times", ok.Load())
	}
}

func TestRuntime_RequestPasswordRecovery_RateLimitAndOpen(t *testing.T) {
	ctx := context.Background()
	var opened []string
	rt, _, clk := newTestRuntime(t, func(d *RuntimeDeps) {
		d.OpenRecovery = func(tok string) error { opened = append(opened, tok); return nil }
	})
	if err := rt.RequestPasswordRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || rt.CheckRecoveryToken(opened[0]) != nil {
		t.Fatalf("opened %v", opened)
	}
	clk.Advance(control.RecoveryRequestInterval - time.Millisecond)
	if err := rt.RequestPasswordRecovery(ctx); !errors.Is(err, control.ErrRecoveryRateLimited) {
		t.Fatalf("second request within 5 s: %v", err)
	}
	if len(opened) != 1 || rt.CheckRecoveryToken(opened[0]) != nil {
		t.Fatal("a rate-limited request must not replace the token")
	}
	clk.Advance(time.Millisecond)
	if err := rt.RequestPasswordRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 2 || opened[1] != opened[0] || rt.CheckRecoveryToken(opened[0]) != nil {
		t.Fatalf("a request after the interval must reopen the page with the same token: %v", opened)
	}
	if err := rt.ConsumeRecoveryToken(opened[1], func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := rt.CheckRecoveryToken(opened[1]); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
		t.Fatalf("consumed token still valid: %v", err)
	}

	noUI, _, _ := newTestRuntime(t, nil)
	if err := noUI.RequestPasswordRecovery(ctx); err == nil || errors.Is(err, control.ErrRecoveryRateLimited) {
		t.Fatalf("without a launcher: %v", err)
	}
}

// A repeated request (a foreign page calling the loopback endpoint every
// 5 s, a second click) must never invalidate a recovery in progress: the
// page is reopened with the same token until it expires or is consumed.
// The tray action is not rate limited.
func TestRuntime_RequestPasswordRecovery_KeepsTheTokenInProgress(t *testing.T) {
	ctx := context.Background()
	var opened []string
	rt, _, clk := newTestRuntime(t, func(d *RuntimeDeps) {
		d.OpenRecovery = func(tok string) error { opened = append(opened, tok); return nil }
	})
	if err := rt.RequestPasswordRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	first := opened[0]

	// Tray within 5 s of the HTTP request: no rate limit, same token.
	clk.Advance(time.Second)
	if err := rt.OpenPasswordRecovery(); err != nil {
		t.Fatalf("tray action within the rate limit interval: %v", err)
	}
	if len(opened) != 2 || opened[1] != first {
		t.Fatalf("tray must reopen the page with the same token: %v", opened)
	}
	// The tray does not consume the HTTP budget, nor the other way round.
	if err := rt.RequestPasswordRecovery(ctx); !errors.Is(err, control.ErrRecoveryRateLimited) {
		t.Fatalf("http request within 5 s: %v", err)
	}

	// Requests every 5 s for the whole validity: always the first token,
	// whose expiry is not extended.
	for elapsed := time.Second; elapsed+control.RecoveryRequestInterval < RecoveryTokenTTL; elapsed += control.RecoveryRequestInterval {
		clk.Advance(control.RecoveryRequestInterval)
		if err := rt.RequestPasswordRecovery(ctx); err != nil {
			t.Fatal(err)
		}
		if got := opened[len(opened)-1]; got != first || rt.CheckRecoveryToken(first) != nil {
			t.Fatalf("after %s the first token was replaced", elapsed)
		}
	}

	// After the expiry a new token is issued; the old one stays invalid.
	clk.Advance(control.RecoveryRequestInterval)
	if err := rt.CheckRecoveryToken(first); !errors.Is(err, control.ErrRecoveryTokenInvalid) {
		t.Fatalf("expired token still valid: %v", err)
	}
	if err := rt.RequestPasswordRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	second := opened[len(opened)-1]
	if second == first || rt.CheckRecoveryToken(second) != nil || rt.CheckRecoveryToken(first) == nil {
		t.Fatalf("a new token must be issued after the expiry")
	}

	// After a successful recovery too.
	if err := rt.ConsumeRecoveryToken(second, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := rt.OpenPasswordRecovery(); err != nil {
		t.Fatal(err)
	}
	if third := opened[len(opened)-1]; third == second || rt.CheckRecoveryToken(third) != nil {
		t.Fatal("a new token must be issued after a consumed one")
	}

	noUI, _, _ := newTestRuntime(t, nil)
	if err := noUI.OpenPasswordRecovery(); err == nil {
		t.Fatal("tray action without a launcher must fail")
	}
}

func TestRecoveryToken_RepeatedRequestsReuseIt(t *testing.T) {
	clk := clock.NewFake(time.Date(2027, 7, 1, 8, 0, 0, 0, time.UTC))
	rt := NewRecoveryToken(clk)
	if v, ok := rt.Current(); ok || v != "" {
		t.Fatalf("no token issued: current %q %v", v, ok)
	}
	first, err := rt.CurrentOrIssue()
	if err != nil || len(first) != 43 {
		t.Fatalf("issue %q %v", first, err)
	}
	clk.Advance(RecoveryTokenTTL - time.Second)
	if again, _ := rt.CurrentOrIssue(); again != first {
		t.Fatal("a valid token must be reused")
	}
	if v, ok := rt.Current(); !ok || v != first {
		t.Fatalf("current %q %v", v, ok)
	}
	// Reusing does not extend the validity.
	clk.Advance(time.Second)
	if _, ok := rt.Current(); ok {
		t.Fatal("expired token reported as current")
	}
	second, _ := rt.CurrentOrIssue()
	if second == first || rt.Check(second) != nil || rt.Check(first) == nil {
		t.Fatal("after the expiry a new token is issued")
	}
	if err := rt.Consume(second, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := rt.Current(); ok {
		t.Fatal("consumed token reported as current")
	}
	if third, _ := rt.CurrentOrIssue(); third == second {
		t.Fatal("after a consumed token a new one is issued")
	}

	// Concurrent requests get the same token.
	fresh := NewRecoveryToken(clk)
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			v, _ := fresh.CurrentOrIssue()
			mu.Lock()
			seen[v] = true
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(seen) != 1 {
		t.Fatalf("%d tokens issued concurrently", len(seen))
	}
}

func TestRuntime_UpdateConfiguration_SavesAndRequestsRestart(t *testing.T) {
	ctx := context.Background()
	kr := testKeyRing(t)
	rt, _, _ := newTestRuntime(t, func(d *RuntimeDeps) { d.Keys = kr })

	bad := control.ConfigurationUpdate{Mail: control.MailConfigurationUpdate{Host: "smtp.lido.it", Security: "ssl"}}
	if _, err := rt.UpdateConfiguration(ctx, bad); !errors.Is(err, control.ErrInvalidSettings) {
		t.Fatalf("invalid: %v", err)
	}
	select {
	case req := <-rt.Restarts():
		t.Fatalf("restart requested for an invalid configuration: %+v", req)
	default:
	}

	pw := "segreto-smtp-2027"
	good := control.ConfigurationUpdate{Mail: control.MailConfigurationUpdate{
		Host: "smtp.lido.it", Security: control.MailTLS, Username: "info@lido.it", Password: &pw,
	}}
	got, err := rt.UpdateConfiguration(ctx, good)
	if err != nil || !got.Mail.PasswordSet || got.Mail.Host != "smtp.lido.it" {
		t.Fatalf("update %+v %v", got, err)
	}
	if req := <-rt.Restarts(); req.Backup != "" {
		t.Fatalf("a configuration restart must not restore: %+v", req)
	}
	// A second save while a restart is pending does not block nor fail.
	good.Mail.Password = nil
	if _, err := rt.UpdateConfiguration(ctx, good); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.UpdateConfiguration(ctx, good); err != nil {
		t.Fatalf("pending restart: %v", err)
	}
	cur, err := rt.Configuration(ctx)
	if err != nil || !cur.Mail.PasswordSet || cur.Mail.Security != control.MailTLS {
		t.Fatalf("configuration %+v %v", cur, err)
	}
}
