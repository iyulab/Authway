package invitation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type toldNotice struct {
	to, locale, link string
	waiting          int
	full             bool
}

type noticeRecorder struct{ sent []toldNotice }

func (n *noticeRecorder) SendSignupRequestsEmail(to, locale, _, link string, waiting int, full bool) error {
	n.sent = append(n.sent, toldNotice{to, locale, link, waiting, full})
	return nil
}

var approving = tenant.TenantSettings{SignupMode: tenant.SignupModeDomains, AllowedDomains: []string{"example.com"}, SignupApproval: tenant.SignupApprovalAdmin}

type requestFixture struct {
	db       *gorm.DB
	tenant   *tenant.Tenant
	tenants  *tenant.Service
	users    user.Service
	svc      Service
	mail     *stubEmailSender
	requests *Requests
	notices  *noticeRecorder
	gate     *Gate
}

func newRequestFixture(t *testing.T) *requestFixture {
	db := setupPostgres(t)
	svc, ts, us, sender := newTestServiceWithSender(t, db)
	notices := &noticeRecorder{}
	f := &requestFixture{db: db, tenants: ts, users: us, svc: svc, mail: sender, notices: notices, gate: NewGate(db),
		requests: NewRequests(db, notices, zap.NewNop(), "http://login.test", "http://console.test"), tenant: tenantWith(t, ts, approving)}
	t.Cleanup(func() {
		for _, table := range []string{"signup_requests", "invitations"} {
			db.Exec("DELETE FROM "+table+" WHERE tenant_id = ?", f.tenant.ID)
		}
	})
	return f
}

func (f *requestFixture) address() string {
	return "asks-" + uuid.NewString()[:8] + "@example.com"
}

func (f *requestFixture) ask(t *testing.T, email string) *SignupRequest {
	t.Helper()
	req, err := f.requests.Ask(context.Background(), SignupAsk{TenantID: f.tenant.ID, Email: email, Name: " Mina ", Locale: "ko"})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	return req
}

func (f *requestFixture) wants(t *testing.T, email string, want Admission) {
	t.Helper()
	if got, err := f.gate.Admits(f.tenant.ID, email); err != nil || got != want {
		t.Errorf("Admits(%s) = %v, %v; want %v", email, got, err, want)
	}
}

func (f *requestFixture) settings(t *testing.T, s tenant.TenantSettings) {
	t.Helper()
	if _, err := f.tenants.UpdateTenant(f.tenant.ID, tenant.UpdateTenantRequest{Settings: &s}); err != nil {
		t.Fatal(err)
	}
}

// Approving is what lets the person in, by whichever way they come next: until
// then a sign-in makes a request, once per address, and no account.
func TestSignupRequest_ApprovingSendsTheInvitationThatLetsThemIn(t *testing.T) {
	f := newRequestFixture(t)
	email := f.address()
	f.wants(t, email, ByApproval)
	f.wants(t, "someone@elsewhere.example", NotAdmitted)

	req := f.ask(t, strings.ToUpper(email[:1])+email[1:])
	if req == nil || req.Email != email || req.Name != "Mina" {
		t.Fatalf("the request made: %+v", req)
	}
	if again := f.ask(t, email); again != nil {
		t.Error("asking again made a second request")
	}
	waiting, total, err := f.requests.List(context.Background(), f.tenant.ID, 10, 0)
	if err != nil || total != 1 || len(waiting) != 1 || waiting[0].ID != req.ID {
		t.Fatalf("waiting: %+v, %d, %v", waiting, total, err)
	}

	inv, err := f.svc.Approve(f.tenant.ID, req.ID, Inviter{}, &ApproveSignupRequest{})
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if inv.Email != email || inv.SignupRequestID == nil || *inv.SignupRequestID != req.ID || f.mail.lastLocale != "ko" {
		t.Errorf("the invitation: %+v, mailed in %q", inv, f.mail.lastLocale)
	}
	f.wants(t, email, Admitted)
	if _, err := f.svc.Approve(f.tenant.ID, req.ID, Inviter{}, &ApproveSignupRequest{}); !errors.Is(err, ErrRequestAnswered) {
		t.Errorf("approving twice: %v", err)
	}
	if _, err := f.requests.Refuse(context.Background(), f.tenant.ID, req.ID); !errors.Is(err, ErrRequestAnswered) {
		t.Errorf("refusing after approving: %v", err)
	}
	u, err := f.svc.Accept(tokenFromLinkURL(t, f.mail.lastLinkURL), nil, "", "A-long-passw0rd!")
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	t.Cleanup(func() { _ = f.users.Delete(u.ID) })
}

// The tenant let the person ask, so its invite_scope does not matter; a tenant
// that has since closed sign-up lets them in no more, by the link or without.
func TestSignupRequest_AnApprovalIsHeldToWhoMaySignUp(t *testing.T) {
	f := newRequestFixture(t)
	open := tenant.TenantSettings{SignupMode: tenant.SignupModeOpen, SignupApproval: tenant.SignupApprovalAdmin}
	f.settings(t, open)
	email := f.address()
	req, late := f.ask(t, email), f.ask(t, f.address())
	if _, err := f.svc.Approve(f.tenant.ID, req.ID, Inviter{}, &ApproveSignupRequest{}); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	f.settings(t, tenant.TenantSettings{InviteScope: tenant.InviteScopeAny})
	f.wants(t, email, NotAdmitted)
	if _, err := f.svc.Accept(tokenFromLinkURL(t, f.mail.lastLinkURL), nil, "", "A-long-passw0rd!"); !errors.Is(err, ErrSignupNotAllowed) {
		t.Errorf("accepting after sign-up closed: %v", err)
	}
	if _, err := f.svc.Approve(f.tenant.ID, late.ID, Inviter{}, &ApproveSignupRequest{}); !errors.Is(err, ErrSignupNotAllowed) {
		t.Errorf("approving after sign-up closed: %v", err)
	}
	if got, err := f.requests.Get(context.Background(), f.tenant.ID, late.ID); err != nil || got.Status != RequestWaiting {
		t.Errorf("an approval that was refused answered the request: %+v, %v", got, err)
	}
}

// A refusal stands for a while: asking again makes no request, and says so to
// nobody. An invitation still reaches the person.
// Someone who came in past their invitation leaves it open: it must not let
// them back in once their account was removed.
func TestInvitation_IsNoWayBackAfterRemoval(t *testing.T) {
	f := newRequestFixture(t)
	req := f.ask(t, f.address())
	inv, err := f.svc.Approve(f.tenant.ID, req.ID, Inviter{}, &ApproveSignupRequest{})
	if err != nil {
		t.Fatal(err)
	}
	f.wants(t, req.Email, Admitted)
	u, err := f.users.Create(f.tenant.ID, &user.CreateUserRequest{Email: req.Email, Name: "Mina"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.users.Delete(u.ID); err != nil {
		t.Fatal(err)
	}
	f.wants(t, req.Email, ByApproval)
	if got, err := f.svc.GetByID(inv.ID); err != nil || got.Status != StatusRevoked {
		t.Errorf("the invitation is %+v (%v), want revoked", got, err)
	}
}

func TestSignupRequest_ARefusalStands(t *testing.T) {
	f := newRequestFixture(t)
	email := f.address()
	req := f.ask(t, email)
	if _, err := f.requests.Refuse(context.Background(), uuid.New(), req.ID); !errors.Is(err, ErrRequestNotFound) {
		t.Errorf("another tenant's refusal: %v", err)
	}
	if _, err := f.requests.Refuse(context.Background(), f.tenant.ID, req.ID); err != nil {
		t.Fatalf("Refuse: %v", err)
	}
	f.wants(t, email, ByApproval)
	if f.ask(t, email) != nil {
		t.Error("a refused address made a request at once")
	}
	f.db.Exec("UPDATE signup_requests SET answered_at = ? WHERE id = ?", time.Now().Add(-refusalStands-time.Hour), req.ID)
	if f.ask(t, email) == nil {
		t.Error("a refused address made no request after the refusal had stood")
	}
}

// A request ends by itself, and an address that got an account or an
// invitation another way waits no more.
func TestSignupRequest_StopsWaiting(t *testing.T) {
	f := newRequestFixture(t)
	waiting := func() int64 {
		_, total, err := f.requests.List(context.Background(), f.tenant.ID, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		return total
	}
	old := f.ask(t, f.address())
	f.db.Exec("UPDATE signup_requests SET expires_at = now() - interval '1 minute' WHERE id = ?", old.ID)
	if _, err := f.svc.Approve(f.tenant.ID, old.ID, Inviter{}, &ApproveSignupRequest{}); !errors.Is(err, ErrRequestAnswered) {
		t.Errorf("approving one that ran out: %v", err)
	}
	if waiting() != 0 {
		t.Error("one that ran out still waits")
	}
	if f.ask(t, old.Email) == nil {
		t.Error("the address could not ask again after its request ran out")
	}

	invited := f.ask(t, f.address())
	if _, err := f.svc.Create(f.tenant.ID, Inviter{}, &CreateInvitationRequest{Email: invited.Email}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.requests.Get(context.Background(), f.tenant.ID, invited.ID); got.Status != RequestApproved {
		t.Errorf("inviting someone who waits left the request %s", got.Status)
	}
	member := f.ask(t, f.address())
	u, err := f.users.Create(f.tenant.ID, &user.CreateUserRequest{Email: member.Email, Name: "Mina"})
	if err != nil {
		t.Fatal(err)
	}
	if n := waiting(); n != 1 {
		t.Errorf("%d wait, want only the one that asked again", n)
	}
	if err := f.users.Delete(u.ID); err != nil {
		t.Fatal(err)
	}
	if n := waiting(); n != 1 {
		t.Errorf("%d wait once the account is gone: its request came back", n)
	}
}

// Those who answer are mailed at most once a day, and hear of what came in
// after the last mail; when there is no room they are told that too.
func TestSignupRequest_TellsThoseWhoAnswerOnceADay(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	manager, err := f.users.Create(f.tenant.ID, &user.CreateUserRequest{Email: f.address(), Name: "Mara"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.users.Delete(manager.ID) })
	f.db.Exec("UPDATE users SET people_manager = true WHERE id = ?", manager.ID)

	f.ask(t, f.address())
	f.ask(t, f.address())
	if len(f.notices.sent) != 1 || f.notices.sent[0].to != manager.Email || f.notices.sent[0].locale != "ko" || !strings.HasPrefix(f.notices.sent[0].link, "http://login.test/people?") {
		t.Fatalf("told: %+v", f.notices.sent)
	}
	mine := func() (n int) {
		for _, s := range f.notices.sent {
			if s.to == manager.Email {
				n++
			}
		}
		return n
	}
	if err := f.requests.ExpireAndTell(ctx); err != nil || mine() != 1 {
		t.Fatalf("told again within the day: %d, %v", mine(), err)
	}
	// A day on, the second request has not been told of; after that nothing new came.
	f.db.Exec("UPDATE tenants SET signup_requests_told_at = now() - interval '25 hours' WHERE id = ?", f.tenant.ID)
	if err := f.requests.ExpireAndTell(ctx); err != nil || mine() != 2 {
		t.Fatalf("told %d times a day later, %v", mine(), err)
	}
	f.db.Exec("UPDATE signup_requests SET created_at = now() - interval '3 days' WHERE tenant_id = ?", f.tenant.ID)
	f.db.Exec("UPDATE tenants SET signup_requests_told_at = now() - interval '25 hours' WHERE id = ?", f.tenant.ID)
	if err := f.requests.ExpireAndTell(ctx); err != nil || mine() != 2 {
		t.Fatalf("told of nothing new: %d, %v", mine(), err)
	}

	f.db.Exec(`INSERT INTO signup_requests (tenant_id, email, expires_at) SELECT ?, 'many-' || n || '@example.com', now() + interval '1 day' FROM generate_series(1, ?) n`, f.tenant.ID, maxWaitingRequests)
	if f.ask(t, f.address()) != nil {
		t.Error("a request was taken with no room left")
	}
	if last := f.notices.sent[len(f.notices.sent)-1]; mine() != 3 || !last.full {
		t.Errorf("no room was not told: %d, %+v", mine(), last)
	}
	if n, err := f.requests.PurgeClosed(0); err != nil {
		t.Errorf("PurgeClosed: %d, %v", n, err)
	}
	if left, _ := f.requests.waiting(f.db, f.tenant.ID); left < maxWaitingRequests {
		t.Error("purging took requests that wait")
	}
}
