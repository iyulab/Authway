package email

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"authway/apps/central/api/pkg/workqueue"
)

// ErrMailQueueFull refuses a message while the background sender is as far
// behind as it is allowed to fall.
var ErrMailQueueFull = errors.New("mail queue is full; try again shortly")

// ErrMailerClosed refuses a message handed over after Close.
var ErrMailerClosed = errors.New("mail sender is shutting down")

// ErrTransient marks a send that failed in a way worth trying again — the
// mail service timed out, could not be reached, or answered 429 or 5xx.
// A sender wraps it into the errors it returns for such failures.
var ErrTransient = errors.New("transient mail failure")

// retryAfter is how long a message waits before each further attempt at a
// transient failure: long enough to outlast, in turn, a dropped connection,
// a restart of the mail service, and a short outage. The waits need not
// outlast the attempt that failed — a message carries an idempotency key, and
// the mail service answers a repeat of it with the message it already holds,
// even while it is still handling the first attempt.
var retryAfter = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// Async hands each message to the wrapped service in the background and
// returns at once. A request that sends mail — an invitation, a sign-in link,
// a password reset — answers without waiting for the mail service, which can
// take tens of seconds (for one, while it starts from idle). No caller shows
// the outcome to anyone: a reset or sign-in link answers the same whether or
// not an account exists. Failures are logged.
//
// Messages are sent from a bounded work queue: when it is full a message is
// refused with ErrMailQueueFull. Callers log the refusal and answer as they
// would have otherwise — no request that sends mail may reveal whether a
// message went out. A send that fails with ErrTransient is tried again after
// each of retryAfter.
type Async struct {
	inner   EmailService
	logger  *zap.Logger
	queue   *workqueue.Queue
	retries []time.Duration
}

// NewAsync wraps inner with workers senders and room for queued messages
// waiting for one.
func NewAsync(inner EmailService, logger *zap.Logger, workers, queued int) *Async {
	return &Async{inner: inner, logger: logger, queue: workqueue.New(workers, queued), retries: retryAfter}
}

func (a *Async) send(kind, to string, deliver func() error) error {
	fields := []zap.Field{zap.String("kind", kind), zap.String("to", to)}
	var last error
	err := a.queue.Submit(func(attempt int) time.Duration {
		last = deliver()
		if last == nil {
			return workqueue.Done
		}
		if !errors.Is(last, ErrTransient) || attempt > len(a.retries) {
			a.logger.Error("Failed to send email", append(fields, zap.Int("attempts", attempt), zap.Error(last))...)
			return workqueue.Done
		}
		wait := a.retries[attempt-1]
		a.logger.Warn("Sending email failed; trying again", append(fields, zap.Int("attempt", attempt), zap.Duration("after", wait), zap.Error(last))...)
		return wait
	}, func(reason string) {
		a.logger.Error("Failed to send email; "+reason, append(fields, zap.Error(last))...)
	})
	switch {
	case errors.Is(err, workqueue.ErrFull):
		a.logger.Warn("Mail queue full; refusing a message", fields...)
		return ErrMailQueueFull
	case errors.Is(err, workqueue.ErrClosed):
		return ErrMailerClosed
	}
	return err
}

// Close stops taking messages and waits until the queued ones have been sent
// or have failed, or until ctx ends. Messages waiting to be tried again are
// dropped and logged.
func (a *Async) Close(ctx context.Context) error {
	return a.queue.Close(ctx)
}

func (a *Async) SendVerificationEmail(toEmail, locale, organization, linkURL string) error {
	return a.send("verification", toEmail, func() error { return a.inner.SendVerificationEmail(toEmail, locale, organization, linkURL) })
}

func (a *Async) SendPasswordResetEmail(toEmail, locale, organization, linkURL string) error {
	return a.send("password_reset", toEmail, func() error { return a.inner.SendPasswordResetEmail(toEmail, locale, organization, linkURL) })
}

func (a *Async) SendInvitationEmail(toEmail, locale, inviterName, tenantName, message, inviteURL string, approved bool) error {
	return a.send("invitation", toEmail, func() error {
		return a.inner.SendInvitationEmail(toEmail, locale, inviterName, tenantName, message, inviteURL, approved)
	})
}

func (a *Async) SendSignupRequestsEmail(toEmail, locale, organization, link string, waiting int, full bool) error {
	return a.send("signup_requests", toEmail, func() error {
		return a.inner.SendSignupRequestsEmail(toEmail, locale, organization, link, waiting, full)
	})
}

func (a *Async) SendSignInChangeEmail(toEmail, locale, organization string, change SignInChange, provider string, at time.Time) error {
	return a.send("sign_in_change", toEmail, func() error {
		return a.inner.SendSignInChangeEmail(toEmail, locale, organization, change, provider, at)
	})
}

func (a *Async) SendMagicLinkEmail(toEmail, locale, organization, linkURL, code string, isNewUser bool) error {
	return a.send("magic_link", toEmail, func() error {
		return a.inner.SendMagicLinkEmail(toEmail, locale, organization, linkURL, code, isNewUser)
	})
}

func (a *Async) SendAddressCodeEmail(toEmail, locale, organization, code string) error {
	return a.send("address_code", toEmail, func() error { return a.inner.SendAddressCodeEmail(toEmail, locale, organization, code) })
}

func (a *Async) SendAddressTakenEmail(toEmail, locale, organization string) error {
	return a.send("address_taken", toEmail, func() error { return a.inner.SendAddressTakenEmail(toEmail, locale, organization) })
}

func (a *Async) SendAddressChangedEmail(toEmail, locale, organization, undoURL string, at, until time.Time) error {
	return a.send("address_changed", toEmail, func() error {
		return a.inner.SendAddressChangedEmail(toEmail, locale, organization, undoURL, at, until)
	})
}

func (a *Async) SendAddressMovedEmail(toEmail, locale, organization string, at time.Time) error {
	return a.send("address_moved", toEmail, func() error { return a.inner.SendAddressMovedEmail(toEmail, locale, organization, at) })
}
