package invitation

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/logindomain"
)

// provedHosts proves the hosts it holds for their tenant.
type provedHosts map[string]uuid.UUID

func (p provedHosts) ScreenHost(_ context.Context, tenantID uuid.UUID, host string) string {
	if owner, ok := p[host]; ok && owner == tenantID {
		return host
	}
	return ""
}

// An invitation that names an application with a proved login domain links
// to the accept page at that host, when it is sent and when it is sent again;
// one that names no application, or one whose domain is not proved, links to
// the deployment's screen.
func TestCreate_TheAcceptLinkOpensWhereTheApplicationSignsIn(t *testing.T) {
	db := setupPostgres(t)
	svc, ts, _, sender := newTestServiceWithSender(t, db)
	tn := freshTenant(t, ts)
	host := "login-" + uuid.NewString()[:8] + ".example.test"
	withDomain, unproved, bare := "dom-"+uuid.NewString()[:8], "unp-"+uuid.NewString()[:8], "bare-"+uuid.NewString()[:8]
	for cid, domain := range map[string]string{withDomain: host, unproved: "login-unproved.example.test", bare: ""} {
		addClient(t, db, tn.ID, cid, "", "https://app.example.test/", true, nil)
		if err := db.Exec(`UPDATE clients SET login_domain = ? WHERE client_id = ?`, domain, cid).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc.OpensLinksAt(provedHosts{host: tn.ID, "login-unproved.example.test": uuid.New()})

	for cid, want := range map[string]string{
		withDomain: "https://" + host + "/invitation/accept?token=",
		unproved:   "http://localhost:3001/invitation/accept?token=",
		bare:       "http://localhost:3001/invitation/accept?token=",
	} {
		inv, err := svc.Create(tn.ID, Inviter{}, &CreateInvitationRequest{Email: cid + "@example.test", ClientID: cid})
		if err != nil {
			t.Fatalf("%s: %v", cid, err)
		}
		if !strings.HasPrefix(sender.lastLinkURL, want) {
			t.Errorf("%s: link %q, want it to start with %q", cid, sender.lastLinkURL, want)
		}
		wantHost := ""
		if cid == withDomain {
			wantHost = host
		}
		if stored, err := svc.GetByID(inv.ID); err != nil || stored.LinkHost != wantHost {
			t.Errorf("%s: the invitation remembers host %q (%v), want %q", cid, stored.LinkHost, err, wantHost)
		}
		if err := svc.Resend(inv.ID, ""); err != nil {
			t.Fatalf("%s: resend: %v", cid, err)
		}
		if !strings.HasPrefix(sender.lastLinkURL, want) {
			t.Errorf("%s: resent link %q, want it to start with %q", cid, sender.lastLinkURL, want)
		}
	}
}

// txtRecords is DNS as far as proving a login domain reads it.
type txtRecords map[string][]string

func (r txtRecords) LookupTXT(_ context.Context, name string) ([]string, error) { return r[name], nil }

// An invitation mailed to the accept page at its application's login domain
// is read and accepted from that page while the tenant proves the host. Once
// another tenant proves it, the token redeems nothing — not even sent by a
// program with no Origin — and the invitation stays open. A page on another
// host is refused throughout.
func TestAccept_ALinkIsRedeemedOnlyWhileItsHostIsTheTenants(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	svc, ts, _, sender := newTestServiceWithSender(t, db)
	tn := freshTenant(t, ts)
	dns := txtRecords{}
	store := logindomain.NewStore(db, dns)
	host := "login-" + uuid.NewString()[:8] + ".example.org"
	t.Cleanup(func() { db.Exec(`DELETE FROM login_domains WHERE host = ?`, host) })
	d, err := store.Register(ctx, tn.ID, host)
	if err != nil {
		t.Fatal(err)
	}
	dns[logindomain.ChallengePrefix+host] = []string{d.Challenge}
	if _, err := store.Verify(ctx, tn.ID, host); err != nil {
		t.Fatal(err)
	}
	cid := "dom-" + uuid.NewString()[:8]
	addClient(t, db, tn.ID, cid, "", "https://app.example.test/", true, nil)
	if err := db.Exec(`UPDATE clients SET login_domain = ? WHERE client_id = ?`, host, cid).Error; err != nil {
		t.Fatal(err)
	}
	svc.OpensLinksAt(store)
	invite := func() (*Invitation, string) {
		t.Helper()
		inv, err := svc.Create(tn.ID, Inviter{}, &CreateInvitationRequest{Email: "guest-" + uuid.NewString()[:8] + "@example.test", ClientID: cid})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(sender.lastLinkURL, "https://"+host+"/") {
			t.Fatalf("link %q does not open at the login domain", sender.lastLinkURL)
		}
		return inv, tokenFromLinkURL(t, sender.lastLinkURL)
	}

	h := NewHandler(svc, zap.NewNop())
	h.ChecksLinksWith(logindomain.NewLinkGuard(store, "https://auth.example.com"))
	app := fiber.New()
	app.Get("/token/:token", h.GetInvitationByToken)
	app.Post("/accept", h.AcceptInvitation)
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
	acceptBody := func(token string) string {
		return fmt.Sprintf(`{"token":%q,"name":"Guest","password":"a long enough password 3"}`, token)
	}
	refused := func(what string, status int, body, code string) {
		t.Helper()
		if status != 403 || !strings.Contains(body, code) {
			t.Errorf("%s: %d %s, want 403 %s", what, status, body, code)
		}
	}

	_, first := invite()
	status, body := call("GET", "/token/"+first, "", "https://evil.example")
	refused("read from another host", status, body, "origin_not_allowed")
	status, body = call("POST", "/accept", acceptBody(first), "https://evil.example")
	refused("accept from another host", status, body, "origin_not_allowed")
	if status, body := call("GET", "/token/"+first, "", "https://"+host); status != 200 {
		t.Errorf("read from the login domain: %d %s, want 200", status, body)
	}
	if status, body := call("POST", "/accept", acceptBody(first), "https://"+host); status != 200 {
		t.Errorf("accept from the login domain: %d %s, want 200", status, body)
	}

	second, token := invite()
	other := freshTenant(t, ts)
	theirs, err := store.Register(ctx, other.ID, host)
	if err != nil {
		t.Fatal(err)
	}
	dns[logindomain.ChallengePrefix+host] = []string{theirs.Challenge}
	if _, err := store.Verify(ctx, other.ID, host); err != nil {
		t.Fatal(err)
	}
	status, body = call("GET", "/token/"+token, "", "")
	refused("read after the host changed hands", status, body, "link_lapsed")
	status, body = call("POST", "/accept", acceptBody(token), "")
	refused("accept after the host changed hands", status, body, "link_lapsed")
	if still, err := svc.GetByID(second.ID); err != nil || still.Status != StatusPending {
		t.Fatalf("a refused acceptance closed the invitation: %+v %v", still, err)
	}
}
