package notice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/user"
)

type sent struct {
	to, locale, organization, provider string
	change                             email.SignInChange
	at                                 time.Time
}

type recorder struct {
	sent []sent
	err  error
}

func (r *recorder) SendSignInChangeEmail(to, locale, organization string, change email.SignInChange, provider string, at time.Time) error {
	r.sent = append(r.sent, sent{to, locale, organization, provider, change, at})
	return r.err
}

type accounts map[uuid.UUID]*user.User

func (a accounts) GetByID(id uuid.UUID) (*user.User, error) {
	if u, ok := a[id]; ok {
		return u, nil
	}
	return nil, user.ErrUserNotFound
}

type counter map[string]int64

func (c counter) Hit(_ context.Context, key string, _ time.Duration) (int64, error) {
	c[key]++
	return c[key], nil
}

var tenantID = uuid.New()

func account() *user.User {
	return &user.User{ID: uuid.New(), TenantID: tenantID, Email: "owner@example.com", EmailVerified: true, Active: true}
}

func entryFor(u *user.User, action audit.AuditAction, details string) audit.AuditLog {
	return audit.AuditLog{
		TenantID: tenantID, Action: action, ResourceType: "user", ResourceID: u.ID.String(),
		Details: details, Success: true, Locale: "ko-KR,ko;q=0.9", CreatedAt: time.Date(2026, 11, 18, 10, 32, 0, 0, time.UTC),
	}
}

func run(t *testing.T, u *user.User, entry audit.AuditLog, limit Limiter) *recorder {
	t.Helper()
	r := &recorder{}
	accts := accounts{}
	if u != nil {
		accts[u.ID] = u
	}
	FromAudit(r, accts, func(uuid.UUID) string { return "Acme" }, limit, zap.NewNop())(entry)
	return r
}

func TestEveryChangeInHowAnAccountSignsInIsToldToItsOwner(t *testing.T) {
	cases := []struct {
		action   audit.AuditAction
		details  string
		want     email.SignInChange
		provider string
	}{
		{audit.ActionUserPasswordChanged, `{"first_password":false}`, email.ChangePasswordChanged, ""},
		{audit.ActionUserPasswordChanged, `{"first_password":true}`, email.ChangePasswordAdded, ""},
		{audit.ActionUserPasswordReset, `{}`, email.ChangePasswordReset, ""},
		{audit.ActionUserPasskeyAdded, `{"passkey_id":"x"}`, email.ChangePasskeyAdded, ""},
		{audit.ActionUserPasskeyRemoved, `{"passkey_id":"x"}`, email.ChangePasskeyRemoved, ""},
		{audit.ActionUserMFAEnabled, `{"sessions_ended":2}`, email.ChangeTwoStepOn, ""},
		{audit.ActionUserMFADisabled, `{}`, email.ChangeTwoStepOff, ""},
		{audit.ActionUserMFAReset, `{}`, email.ChangeTwoStepOff, ""},
		{audit.ActionUserConnectionAdded, `{"provider":"google"}`, email.ChangeConnectionAdded, "google"},
		{audit.ActionUserConnectionRemoved, `{"provider":"google"}`, email.ChangeConnectionRemoved, "google"},
		{audit.ActionUserEmailVerified, `{"earlier_ways_removed":true}`, email.ChangeEarlierWaysRemoved, ""},
	}
	for _, c := range cases {
		t.Run(string(c.action)+c.details, func(t *testing.T) {
			u := account()
			r := run(t, u, entryFor(u, c.action, c.details), nil)
			if len(r.sent) != 1 {
				t.Fatalf("sent %d notices, want 1", len(r.sent))
			}
			got := r.sent[0]
			if got.to != u.Email || got.change != c.want || got.provider != c.provider {
				t.Errorf("sent %+v, want %s to %s about %q", got, c.want, u.Email, c.provider)
			}
			if got.locale != "ko-KR,ko;q=0.9" || got.organization != "Acme" || got.at.IsZero() {
				t.Errorf("sent %+v: want the language of the request, the organization and the time", got)
			}
		})
	}
}

func TestNothingIsToldForWhatIsNotAChangeOrDidNotHappen(t *testing.T) {
	u := account()
	failed := entryFor(u, audit.ActionUserPasskeyAdded, `{}`)
	failed.Success = false
	noTenant := entryFor(u, audit.ActionUserPasskeyAdded, `{}`)
	noTenant.TenantID = uuid.Nil
	notAnID := entryFor(u, audit.ActionUserPasskeyAdded, `{}`)
	notAnID.ResourceID = "not-an-id"

	for name, entry := range map[string]audit.AuditLog{
		"another action":    entryFor(u, audit.ActionUserLogin, `{}`),
		"a proof alone":     entryFor(u, audit.ActionUserEmailVerified, `{}`),
		"a failed attempt":  failed,
		"no tenant":         noTenant,
		"no account named":  notAnID,
		"a refused mfa try": entryFor(u, audit.ActionUserMFAFailed, `{}`),
	} {
		if r := run(t, u, entry, nil); len(r.sent) != 0 {
			t.Errorf("%s: sent %d notices, want none", name, len(r.sent))
		}
	}
}

func TestNoNoticeGoesToAnAddressNobodyHasProved(t *testing.T) {
	suspended, unverified, otherTenant, test := account(), account(), account(), account()
	test.Kind = user.KindTest
	suspended.Active = false
	unverified.EmailVerified = false
	otherTenant.TenantID = uuid.New()

	for name, u := range map[string]*user.User{"suspended": suspended, "unverified address": unverified, "another tenant": otherTenant, "a test account": test} {
		if r := run(t, u, entryFor(u, audit.ActionUserPasskeyAdded, `{}`), nil); len(r.sent) != 0 {
			t.Errorf("%s: sent %d notices, want none", name, len(r.sent))
		}
	}
	if r := run(t, nil, entryFor(account(), audit.ActionUserPasskeyAdded, `{}`), nil); len(r.sent) != 0 {
		t.Errorf("an account that does not exist was sent %d notices", len(r.sent))
	}
}

func TestOneAccountIsToldOfAtMostTheLimitInAnHour(t *testing.T) {
	u := account()
	limit := counter{}
	total := 0
	for i := 0; i < PerAccountPerHour+5; i++ {
		total += len(run(t, u, entryFor(u, audit.ActionUserPasskeyAdded, `{}`), limit).sent)
	}
	if total != PerAccountPerHour {
		t.Errorf("sent %d notices, want %d", total, PerAccountPerHour)
	}
	// Another account has a count of its own.
	other := account()
	if r := run(t, other, entryFor(other, audit.ActionUserPasskeyAdded, `{}`), limit); len(r.sent) != 1 {
		t.Errorf("another account was sent %d notices, want 1", len(r.sent))
	}
}

func TestAMailFailureDoesNotPanicOrEscape(t *testing.T) {
	u := account()
	r := &recorder{err: errors.New("mail queue is full")}
	FromAudit(r, accounts{u.ID: u}, func(uuid.UUID) string { return "" }, nil, zap.NewNop())(entryFor(u, audit.ActionUserPasskeyAdded, `{}`))
	if len(r.sent) != 1 {
		t.Fatalf("tried %d times, want 1", len(r.sent))
	}
}
