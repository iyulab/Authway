package email

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// slowSender blocks every send until release is closed.
type slowSender struct {
	release chan struct{}
	sent    atomic.Int32
	active  atomic.Int32
	peak    atomic.Int32
	err     error
}

func (s *slowSender) deliver() error {
	n := s.active.Add(1)
	for {
		p := s.peak.Load()
		if n <= p || s.peak.CompareAndSwap(p, n) {
			break
		}
	}
	<-s.release
	s.active.Add(-1)
	s.sent.Add(1)
	return s.err
}

func (s *slowSender) SendVerificationEmail(string, string, string, string) error  { return s.deliver() }
func (s *slowSender) SendPasswordResetEmail(string, string, string, string) error { return s.deliver() }
func (s *slowSender) SendInvitationEmail(string, string, string, string, string, string, bool) error {
	return s.deliver()
}
func (s *slowSender) SendMagicLinkEmail(string, string, string, string, string, bool) error {
	return s.deliver()
}
func (s *slowSender) SendSignupRequestsEmail(string, string, string, string, int, bool) error {
	return nil
}

func (s *slowSender) SendSignInChangeEmail(string, string, string, SignInChange, string, time.Time) error {
	return s.deliver()
}

func (s *slowSender) SendAddressCodeEmail(string, string, string, string) error { return s.deliver() }
func (s *slowSender) SendAddressTakenEmail(string, string, string) error        { return s.deliver() }
func (s *slowSender) SendAddressChangedEmail(string, string, string, string, time.Time, time.Time) error {
	return s.deliver()
}
func (s *slowSender) SendAddressMovedEmail(string, string, string, time.Time) error {
	return s.deliver()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAsync_ReturnsBeforeTheMailIsSentAndCloseWaitsForIt(t *testing.T) {
	inner := &slowSender{release: make(chan struct{})}
	a := NewAsync(inner, zap.NewNop(), 2, 5)

	start := time.Now()
	for i := 0; i < 5; i++ {
		if err := a.SendMagicLinkEmail("user@example.com", "", "", "https://example.com/link", "BCDF-GHJK", false); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("handing over 5 messages took %s; it must not wait for delivery", elapsed)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := a.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close before delivery = %v, want the context's deadline", err)
	}
	if err := a.SendMagicLinkEmail("late@example.com", "", "", "https://example.com/link", "BCDF-GHJK", false); !errors.Is(err, ErrMailerClosed) {
		t.Fatalf("send after Close = %v, want ErrMailerClosed", err)
	}

	close(inner.release)
	if err := a.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := inner.sent.Load(); got != 5 {
		t.Fatalf("sent %d, want 5", got)
	}
	if peak := inner.peak.Load(); peak > 2 {
		t.Fatalf("%d sends ran at once, want at most 2", peak)
	}
}

// TestAsync_RefusesWhenTheQueueIsFull guards the memory bound: a slow mail
// service holds the workers, the queue fills, and further messages are
// refused instead of piling up.
func TestAsync_RefusesWhenTheQueueIsFull(t *testing.T) {
	inner := &slowSender{release: make(chan struct{})}
	a := NewAsync(inner, zap.NewNop(), 1, 1)
	defer func() { close(inner.release); _ = a.Close(context.Background()) }()

	if err := a.SendPasswordResetEmail("a@example.com", "", "", "t"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return inner.active.Load() == 1 }) // the worker holds the first
	if err := a.SendPasswordResetEmail("b@example.com", "", "", "t"); err != nil {
		t.Fatalf("second message should wait in the queue: %v", err)
	}
	if err := a.SendPasswordResetEmail("c@example.com", "", "", "t"); !errors.Is(err, ErrMailQueueFull) {
		t.Fatalf("third message = %v, want ErrMailQueueFull", err)
	}
}

func TestAsync_LogsAFailedSend(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	inner := &slowSender{release: make(chan struct{}), err: errors.New("mail service unavailable")}
	close(inner.release)
	a := NewAsync(inner, zap.New(core), 1, 1)

	if err := a.SendPasswordResetEmail("user@example.com", "", "", "token"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := a.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries := logs.FilterMessage("Failed to send email").All()
	if len(entries) != 1 || entries[0].ContextMap()["kind"] != "password_reset" {
		t.Fatalf("logged %v, want one password_reset failure", entries)
	}
}

// flakySender fails with failure for its first fails sends, then succeeds.
type flakySender struct {
	slowSender
	fails   int32
	failure error
	calls   atomic.Int32
}

func (f *flakySender) SendPasswordResetEmail(string, string, string, string) error {
	if f.calls.Add(1) <= f.fails {
		return f.failure
	}
	return nil
}

func TestAsync_RetriesATransientFailure(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	inner := &flakySender{fails: 2, failure: fmt.Errorf("%w: timed out", ErrTransient)}
	a := NewAsync(inner, zap.New(core), 1, 1)
	a.retries = []time.Duration{time.Millisecond, time.Millisecond}

	if err := a.SendPasswordResetEmail("user@example.com", "", "", "t"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return inner.calls.Load() >= 3 })
	if err := a.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := inner.calls.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3 (two failures, then success)", got)
	}
	if logs.Len() != 0 {
		t.Fatalf("a send that succeeded on retry logged %d errors", logs.Len())
	}
}

func TestAsync_DoesNotRetryAPermanentFailure(t *testing.T) {
	inner := &flakySender{fails: 5, failure: errors.New("sendway returned status 400")}
	a := NewAsync(inner, zap.NewNop(), 1, 1)
	a.retries = []time.Duration{time.Millisecond, time.Millisecond}

	_ = a.SendPasswordResetEmail("user@example.com", "", "", "t")
	_ = a.Close(context.Background())
	if got := inner.calls.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1", got)
	}
}

// Shutting down must not wait out a retry delay: the message is given up and
// logged so the server can exit within its grace period.
func TestAsync_CloseCutsARetryWaitShort(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	inner := &flakySender{fails: 5, failure: fmt.Errorf("%w: timed out", ErrTransient)}
	a := NewAsync(inner, zap.New(core), 1, 1)
	a.retries = []time.Duration{time.Hour}

	_ = a.SendPasswordResetEmail("user@example.com", "", "", "t")
	waitFor(t, func() bool { return inner.calls.Load() == 1 })

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := a.Close(ctx); err != nil {
		t.Fatalf("Close waited out the retry delay: %v", err)
	}
	if logs.Len() != 1 {
		t.Fatalf("logged %d errors, want 1 for the message given up", logs.Len())
	}
}

// recordingSender fails every password reset with a transient error and
// counts magic links, which succeed.
type recordingSender struct {
	slowSender
	links atomic.Int32
}

func (r *recordingSender) SendPasswordResetEmail(string, string, string, string) error {
	return fmt.Errorf("%w: timed out", ErrTransient)
}
func (r *recordingSender) SendMagicLinkEmail(string, string, string, string, string, bool) error {
	r.links.Add(1)
	return nil
}

// A message waiting to be tried again must not hold a sender: otherwise a
// mail service that keeps failing lets a burst of requests occupy every
// sender for minutes and starve all other mail.
func TestAsync_AWaitingRetryLeavesTheSenderFree(t *testing.T) {
	inner := &recordingSender{}
	a := NewAsync(inner, zap.NewNop(), 1, 4)
	a.retries = []time.Duration{time.Hour}
	defer func() { _ = a.Close(context.Background()) }()

	if err := a.SendPasswordResetEmail("user@example.com", "", "", "t"); err != nil {
		t.Fatal(err)
	}
	if err := a.SendMagicLinkEmail("other@example.com", "", "", "https://example.com/link", "BCDF-GHJK", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return inner.links.Load() == 1 })
}

// localeSender records the locale each message is handed to it with.
type localeSender struct {
	slowSender
	mu      sync.Mutex
	locales map[string]string
}

func (l *localeSender) note(kind, locale string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locales == nil {
		l.locales = map[string]string{}
	}
	l.locales[kind] = locale
}

func (l *localeSender) SendVerificationEmail(_, locale, _, _ string) error {
	l.note("verification", locale)
	return nil
}
func (l *localeSender) SendPasswordResetEmail(_, locale, _, _ string) error {
	l.note("reset", locale)
	return nil
}
func (l *localeSender) SendInvitationEmail(_, locale, _, _, _, _ string, _ bool) error {
	l.note("invitation", locale)
	return nil
}
func (l *localeSender) SendMagicLinkEmail(_, locale, _, _, _ string, _ bool) error {
	l.note("magic_link", locale)
	return nil
}
func (l *localeSender) SendSignupRequestsEmail(string, string, string, string, int, bool) error {
	return nil
}

func (l *localeSender) SendSignInChangeEmail(_, locale, _ string, _ SignInChange, _ string, _ time.Time) error {
	l.note("sign_in_change", locale)
	return nil
}

func (l *localeSender) SendAddressCodeEmail(_, locale, _, _ string) error {
	l.note("address_code", locale)
	return nil
}
func (l *localeSender) SendAddressTakenEmail(_, locale, _ string) error {
	l.note("address_taken", locale)
	return nil
}
func (l *localeSender) SendAddressChangedEmail(_, locale, _, _ string, _, _ time.Time) error {
	l.note("address_changed", locale)
	return nil
}
func (l *localeSender) SendAddressMovedEmail(_, locale, _ string, _ time.Time) error {
	l.note("address_moved", locale)
	return nil
}

// The background sender hands the language of each message on to the one that
// renders it: a message must not be written in another language because it
// waited in a queue.
func TestAsync_HandsTheLocaleOfEachMessageOn(t *testing.T) {
	inner := &localeSender{}
	a := NewAsync(inner, zap.NewNop(), 1, 8)
	_ = a.SendVerificationEmail("a@example.com", "ko", "", "t")
	_ = a.SendPasswordResetEmail("a@example.com", "en", "", "t")
	_ = a.SendInvitationEmail("a@example.com", "ko-KR", "Alice", "Acme", "", "https://example.com/i", false)
	_ = a.SendMagicLinkEmail("a@example.com", "en-US,en;q=0.9", "", "https://example.com/l", "BCDF-GHJK", false)
	_ = a.SendSignInChangeEmail("a@example.com", "ko-KR,ko;q=0.9", "", ChangePasskeyAdded, "", time.Time{})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	want := map[string]string{"verification": "ko", "reset": "en", "invitation": "ko-KR", "magic_link": "en-US,en;q=0.9", "sign_in_change": "ko-KR,ko;q=0.9"}
	for kind, locale := range want {
		if inner.locales[kind] != locale {
			t.Errorf("%s was sent in %q, want %q", kind, inner.locales[kind], locale)
		}
	}
}
