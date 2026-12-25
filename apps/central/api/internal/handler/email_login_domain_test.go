package handler

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/logindomain"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"
)

// provedHosts proves the hosts it holds for their tenant.
type provedHosts map[string]uuid.UUID

func (p provedHosts) ScreenHost(_ context.Context, tenantID uuid.UUID, host string) string {
	if owner, ok := p[host]; ok && owner == tenantID {
		return host
	}
	return ""
}

// txtRecords is DNS as far as proving a login domain reads it.
type txtRecords map[string][]string

func (r txtRecords) LookupTXT(_ context.Context, name string) ([]string, error) { return r[name], nil }

// linkMailer records the link it is handed.
type linkMailer struct {
	email.EmailService
	link string
}

func (m *linkMailer) SendPasswordResetEmail(_, _, _, link string) error {
	m.link = link
	return nil
}

func (m *linkMailer) SendVerificationEmail(_, _, _, link string) error {
	m.link = link
	return nil
}

func resetFixture(t *testing.T) (*gorm.DB, *user.User, user.Service, *email.Repository) {
	t.Helper()
	db := handlerPostgres(t)
	suffix := uuid.New().String()[:8]
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "reset-host-" + suffix, Slug: "reset-host-" + suffix})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID) })
	users := user.NewService(db, zap.NewNop())
	u, err := users.Create(tn.ID, &user.CreateUserRequest{Email: "member-" + suffix + "@example.com", Name: "Member", Password: "an old password 1"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM users WHERE id = ?`, u.ID) })
	return db, u, users, email.NewRepository(db)
}

// A reset asked from an application whose login domain is proved sends a link
// to that host, and the reset remembers it; from one whose domain is not
// proved, or with no application named, the link opens at the deployment's
// screen.
func TestForgotPassword_TheLinkOpensWhereTheApplicationSignsIn(t *testing.T) {
	_, u, users, repo := resetFixture(t)
	const host = "login.acme.test"
	withDomain := &client.Client{ClientID: "acme-" + uuid.New().String()[:8], TenantID: u.TenantID, LoginDomain: host}
	unproved := &client.Client{ClientID: "plain-" + uuid.New().String()[:8], TenantID: u.TenantID, LoginDomain: "login.unproved.test"}

	for _, tc := range []struct {
		name, clientID, want, host string
	}{
		{"proved login domain", withDomain.ClientID, "https://" + host + "/reset-password?token=", host},
		{"unproved login domain", unproved.ClientID, "https://auth.example.com/reset-password?token=", ""},
		{"no application", "", "https://auth.example.com/reset-password?token=", ""},
	} {
		mailer := &linkMailer{}
		h := (&EmailHandler{
			emailRepo: repo, emailSvc: mailer, userSvc: users, clientSvc: newFakeClientService(withDomain, unproved),
			validator: validator.New(), logger: zap.NewNop(), frontendURL: "https://auth.example.com",
		}).OpensScreensAt(provedHosts{host: u.TenantID}, nil)
		body := fmt.Sprintf(`{"email":%q}`, u.Email)
		if tc.clientID != "" {
			body = fmt.Sprintf(`{"email":%q,"client_id":%q}`, u.Email, tc.clientID)
		}
		req := httptest.NewRequest("POST", "/api/v1/email/forgot-password", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if res, err := emailApp(h).Test(req, -1); err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: status %v, error %v", tc.name, res.StatusCode, err)
		}
		if !strings.HasPrefix(mailer.link, tc.want) {
			t.Fatalf("%s: link %q, want it to start with %q", tc.name, mailer.link, tc.want)
		}
		sent, _ := url.Parse(mailer.link)
		reset, err := repo.GetPasswordResetByToken(sent.Query().Get("token"))
		if err != nil {
			t.Fatal(err)
		}
		if got := sent.Query().Get("client_id"); got != tc.clientID {
			t.Errorf("%s: the link names application %q, want %q", tc.name, got, tc.clientID)
		}
		if reset.LinkHost != tc.host {
			t.Errorf("%s: the reset remembers host %q, want %q", tc.name, reset.LinkHost, tc.host)
		}
	}
}

// A mailed link names the application it was asked from, and the page it opens
// asks with that name for another one. For an address with an account in two
// tenants that is what gets the second mail sent: without the name there is no
// telling which account is meant, and nothing is.
func TestMailedLink_AsksAgainForTheSameAccount(t *testing.T) {
	db, u, users, repo := resetFixture(t)
	suffix := uuid.New().String()[:8]
	second, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "second-" + suffix, Slug: "second-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM tenants WHERE id = ?`, second.ID) })
	other, err := users.Create(second.ID, &user.CreateUserRequest{Email: u.Email, Name: "Member"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM users WHERE id = ?`, other.ID) })
	app := &client.Client{ClientID: "app-" + suffix, TenantID: u.TenantID}

	for _, path := range []string{"/api/v1/email/send-verification", "/api/v1/email/forgot-password"} {
		mailer := &linkMailer{}
		h := &EmailHandler{
			emailRepo: repo, emailSvc: mailer, userSvc: users, clientSvc: newFakeClientService(app),
			validator: validator.New(), logger: zap.NewNop(), frontendURL: "https://auth.example.com",
		}
		ask := func(clientID string) string {
			t.Helper()
			mailer.link = ""
			req := httptest.NewRequest("POST", path, strings.NewReader(fmt.Sprintf(`{"email":%q,"client_id":%q}`, u.Email, clientID)))
			req.Header.Set("Content-Type", "application/json")
			if res, err := emailApp(h).Test(req, -1); err != nil || res.StatusCode != 200 {
				t.Fatalf("%s: status %v, error %v", path, res.StatusCode, err)
			}
			return mailer.link
		}
		if link := ask(""); link != "" {
			t.Errorf("%s: mailed %q though the address has two accounts", path, link)
		}
		first, err := url.Parse(ask(app.ClientID))
		if err != nil {
			t.Fatal(err)
		}
		if again := ask(first.Query().Get("client_id")); again == "" {
			t.Errorf("%s: asking again as the link %s says mails nothing", path, first)
		}
	}
}

// A reset link sent to a tenant's login domain is redeemed only while the
// tenant still proves the host — not once another tenant has taken it, even
// by a program that sends no Origin — and only from a page there or on the
// deployment's own origins. A link sent to the deployment's screen is not
// redeemed from a login domain.
func TestResetPassword_ALinkIsRedeemedOnlyWhileItsHostIsTheTenants(t *testing.T) {
	db, u, users, repo := resetFixture(t)
	ctx := context.Background()
	dns := txtRecords{}
	store := logindomain.NewStore(db, dns)
	host := "login-" + uuid.New().String()[:8] + ".example.org"
	t.Cleanup(func() { db.Exec(`DELETE FROM login_domains WHERE host = ?`, host) })
	d, err := store.Register(ctx, u.TenantID, host)
	if err != nil {
		t.Fatal(err)
	}
	dns[logindomain.ChallengePrefix+host] = []string{d.Challenge}
	if _, err := store.Verify(ctx, u.TenantID, host); err != nil {
		t.Fatal(err)
	}

	h := (&EmailHandler{
		emailRepo: repo, userSvc: users, clientSvc: newFakeClientService(),
		validator: validator.New(), logger: zap.NewNop(),
	}).OpensScreensAt(store, logindomain.NewLinkGuard(store, "https://auth.example.com"))
	app := emailApp(h)
	call := func(method, path, body, origin string) (int, string) {
		t.Helper()
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	refused := func(what string, status int, body, code string) {
		t.Helper()
		if status != 403 || !strings.Contains(body, code) {
			t.Errorf("%s: %d %s, want 403 %s", what, status, body, code)
		}
	}

	atHost, err := repo.CreatePasswordReset(u.ID, host)
	if err != nil {
		t.Fatal(err)
	}
	verify := "/api/v1/email/verify-reset-token?token=" + atHost.Token
	for _, origin := range []string{"https://" + host, "https://auth.example.com", ""} {
		if status, body := call("GET", verify, "", origin); status != 200 {
			t.Errorf("check from %q: %d %s, want 200", origin, status, body)
		}
	}
	status, body := call("GET", verify, "", "https://evil.example")
	refused("check from another host", status, body, "origin_not_allowed")

	atDeployment, err := repo.CreatePasswordReset(u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	status, body = call("GET", "/api/v1/email/verify-reset-token?token="+atDeployment.Token, "", "https://"+host)
	refused("a deployment link checked from the login domain", status, body, "origin_not_allowed")

	// Another tenant proves the host; the link the account was mailed now
	// leads to that tenant's page, which holds the token.
	takeover, err := repo.CreatePasswordReset(u.ID, host)
	if err != nil {
		t.Fatal(err)
	}
	other, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "taker-" + host[6:14], Slug: "taker-" + host[6:14]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM tenants WHERE id = ?`, other.ID) })
	theirs, err := store.Register(ctx, other.ID, host)
	if err != nil {
		t.Fatal(err)
	}
	dns[logindomain.ChallengePrefix+host] = []string{theirs.Challenge}
	if _, err := store.Verify(ctx, other.ID, host); err != nil {
		t.Fatal(err)
	}
	status, body = call("GET", "/api/v1/email/verify-reset-token?token="+takeover.Token, "", "")
	refused("check after the host changed hands", status, body, "link_lapsed")
	status, body = call("POST", "/api/v1/email/reset-password", fmt.Sprintf(`{"token":%q,"new_password":"a brand new password 7"}`, takeover.Token), "")
	refused("reset after the host changed hands", status, body, "link_lapsed")
	if after, err := users.GetByID(u.ID); err != nil || !users.VerifyPassword(after, "an old password 1") {
		t.Fatalf("a refused reset changed the password (%v)", err)
	}
}
