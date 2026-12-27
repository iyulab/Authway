package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/valyala/fasthttp"

	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/passkey/passkeytest"
	"authway/apps/central/api/pkg/user"
)

const passwordBody = `{"email":"user@example.com","password":"correct-horse"}`

// newOfferApp is the passkey sign-in app with the password form, its client at
// a login domain (proved when proved), and offers set up.
func newOfferApp(t *testing.T, proved bool) passkeyLogin {
	t.Helper()
	p := newPasskeyLoginApp(t, false, nil, nil, true)
	p.client.LoginDomain = loginDomainHost
	hosts := hostsStub{}
	if proved {
		hosts[loginDomainHost] = true
	}
	p.handler.OpensScreensAt(hosts)
	p.handler.OffersHostPasskeys(NewPasskeyOfferStore(ephemeral.NewMemory(context.Background())), p.keys.List)
	p.app.Post("/login-flows/:flow/password", p.handler.SubmitPassword)
	p.app.Post("/login-flows/:flow/passkey-offer/begin", p.handler.BeginPasskeyOffer)
	p.app.Post("/login-flows/:flow/passkey-offer/finish", p.handler.FinishPasskeyOffer)
	return p
}

func offerBody(fields map[string]any) string {
	out, _ := json.Marshal(fields)
	return string(out)
}

// A sign-in accepted at a proved login domain is offered a passkey for the
// host; taking it up makes one bound to the host and sends the screen on to
// where the sign-in was going. The offer works once.
func TestPasskeyOffer_ASignInAtALoginDomainMakesAPasskeyForTheHost(t *testing.T) {
	p := newOfferApp(t, true)
	status, body := fromHost(t, p.app, "/login-flows/flow-1/password", passwordBody)
	if status != 200 || body["next"] != nextPasskeyOffer || body["passkey_offer"] == "" || body["redirect_to"] != "https://example.com/callback" {
		t.Fatalf("sign-in at the host: %d %v, want a passkey offer with the redirect", status, body)
	}
	offer := body["passkey_offer"].(string)

	status, body = doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/begin", offerBody(map[string]any{"passkey_offer": offer}))
	if status != 200 {
		t.Fatalf("begin: %d %v", status, body)
	}
	options, _ := json.Marshal(body["options"])
	var parsed struct {
		RP struct {
			ID string `json:"id"`
		} `json:"rp"`
	}
	_ = json.Unmarshal(options, &parsed)
	if parsed.RP.ID != loginDomainHost {
		t.Fatalf("options rp.id = %q, want the host", parsed.RP.ID)
	}
	dev := passkeytest.New(t)
	finish := offerBody(map[string]any{"passkey_offer": offer, "ceremony_id": body["ceremony_id"],
		"credential": json.RawMessage(dev.Register(t, options, passkeytest.GoodRegistration(loginDomainOrigin, loginDomainHost, options)))})
	status, body = doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/finish", finish)
	if status != 200 || body["next"] != nextRedirect || body["redirect_to"] != "https://example.com/callback" {
		t.Fatalf("finish: %d %v, want the redirect", status, body)
	}
	var atHost int
	for _, k := range p.keys.rows {
		if k.RPID == loginDomainHost {
			atHost++
		}
	}
	if atHost != 1 {
		t.Fatalf("passkeys for the host: %d, want 1", atHost)
	}
	status, body = doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/begin", offerBody(map[string]any{"passkey_offer": offer}))
	if status != 400 || body["code"] != "offer_expired" {
		t.Fatalf("the offer used again: %d %v, want offer_expired", status, body)
	}

	// The next sign-in at the host, now with a passkey for it, is not offered another.
	status, body = fromHost(t, p.app, "/login-flows/flow-2/password", passwordBody)
	if status != 200 || body["next"] != nextRedirect {
		t.Fatalf("sign-in with a passkey for the host already: %d %v, want a plain redirect", status, body)
	}
}

// No offer where the screen is not at a proved login domain.
func TestPasskeyOffer_NoneAwayFromAProvedHost(t *testing.T) {
	p := newOfferApp(t, false)
	status, body := fromHost(t, p.app, "/login-flows/flow-1/password", passwordBody)
	if status != 200 || body["next"] != nextRedirect || body["passkey_offer"] != nil {
		t.Fatalf("sign-in with the host not proved: %d %v, want a plain redirect", status, body)
	}
}

// No offer to an account with no way in of its own: a host's passkey must not
// become the only lasting credential (as a ticket's would).
func TestPasskeyOffer_NoneToAnAccountWithoutAWayInOfItsOwn(t *testing.T) {
	p := newOfferApp(t, true)
	p.handler.passkeyCount = func(uuid.UUID) (int, error) { return 0, nil }
	// A person account with nothing of its own: no password, no passkey, no
	// provider account, no proved address (as one signed in by a ticket).
	p.user.PasswordHash = ""
	p.user.EmailVerified = false
	if p.user.HasAWayIn(0) {
		t.Fatal("the fixture account still has a way in")
	}
	p.handler.flows.accepted.Remember("flow-1", p.user.ID, "https://example.com/callback", testClientID)
	// Control: the same accepted flow is offered one once the account has a way in.
	p.handler.passkeyCount = func(uuid.UUID) (int, error) { return 1, nil }
	if offer := p.handler.hostPasskeyOffer(fiberCtx(t, loginDomainOrigin), "flow-1", p.user, byPassword, "https://example.com/callback", ""); offer == "" {
		t.Fatal("control: an account with a way in was not offered a passkey")
	}
	p.handler.passkeyCount = func(uuid.UUID) (int, error) { return 0, nil }
	if offer := p.handler.hostPasskeyOffer(fiberCtx(t, loginDomainOrigin), "flow-1", p.user, byPassword, "https://example.com/callback", ""); offer != "" {
		t.Fatalf("an account without a way in was offered a passkey")
	}
}

// A ticket sign-in is never offered one, a second factor after it included:
// the account is still held by whoever issues its tickets.
func TestPasskeyOffer_NoneToATicketSignIn(t *testing.T) {
	p := newOfferApp(t, true)
	p.handler.flows.accepted.Remember("flow-1", p.user.ID, "https://example.com/callback", testClientID)
	if offer := p.handler.hostPasskeyOffer(fiberCtx(t, loginDomainOrigin), "flow-1", p.user, byPassword, "https://example.com/callback", ""); offer == "" {
		t.Fatal("control: a password sign-in was not offered a passkey")
	}
	for _, m := range []signInMethod{byTicket, byTicket.withTOTP(), byTicket.withRecoveryCode()} {
		if offer := p.handler.hostPasskeyOffer(fiberCtx(t, loginDomainOrigin), "flow-1", p.user, m, "https://example.com/callback", ""); offer != "" {
			t.Fatalf("a %s sign-in was offered a passkey", m.audit)
		}
	}
}

// An offer is for its flow, and for a host its tenant still holds.
func TestPasskeyOffer_ForItsFlowAndAHostStillProved(t *testing.T) {
	p := newOfferApp(t, true)
	_, body := fromHost(t, p.app, "/login-flows/flow-1/password", passwordBody)
	offer, _ := body["passkey_offer"].(string)
	if offer == "" {
		t.Fatalf("no offer: %v", body)
	}
	status, body := doJSON(t, p.app, "/login-flows/flow-other/passkey-offer/begin", offerBody(map[string]any{"passkey_offer": offer}))
	if status != 400 || body["code"] != "offer_expired" {
		t.Fatalf("an offer on another flow: %d %v, want offer_expired", status, body)
	}
	p.handler.OpensScreensAt(hostsStub{})
	status, body = doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/begin", offerBody(map[string]any{"passkey_offer": offer}))
	if status != 400 || body["code"] != "offer_expired" {
		t.Fatalf("an offer after the proof lapsed: %d %v, want offer_expired", status, body)
	}
}

// fiberCtx is a request context, from origin, for calling a handler method directly.
func fiberCtx(t *testing.T, origin string) *fiber.Ctx {
	t.Helper()
	app := fiber.New()
	rc := &fasthttp.RequestCtx{}
	rc.Request.Header.Set(fiber.HeaderOrigin, origin)
	c := app.AcquireCtx(rc)
	t.Cleanup(func() { app.ReleaseCtx(c) })
	return c
}

// fromHost posts body as the login domain's own page does.
func fromHost(t *testing.T, app *fiber.App, path, body string) (int, map[string]any) {
	return postFrom(t, app, path, body, loginDomainOrigin)
}

func postFrom(t *testing.T, app *fiber.App, path, body, origin string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(fiber.HeaderOrigin, origin)
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test error: %v", err)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp.StatusCode, out
}

// No offer to a sign-in finished on another page than the host's own — an
// emailed link opens on the deployment's, where no ceremony for the host runs.
func TestPasskeyOffer_NoneAwayFromTheHostsOwnPage(t *testing.T) {
	p := newOfferApp(t, true)
	for i, origin := range []string{"", "https://auth.example.com", "http://" + loginDomainHost, "https://evil." + loginDomainHost} {
		status, body := postFrom(t, p.app, fmt.Sprintf("/login-flows/flow-%d/password", i), passwordBody, origin)
		if status != 200 || body["next"] != nextRedirect {
			t.Fatalf("sign-in from %q: %d %v, want a plain redirect", origin, status, body)
		}
	}
	status, body := fromHost(t, p.app, "/login-flows/flow-host/password", passwordBody)
	if status != 200 || body["next"] != nextPasskeyOffer {
		t.Fatalf("control: sign-in from the host: %d %v, want an offer", status, body)
	}
}

// A finish the server refuses uses the offer up all the same: a refused answer
// is not tried again with it.
func TestPasskeyOffer_ARefusedFinishUsesTheOfferUp(t *testing.T) {
	p := newOfferApp(t, true)
	_, body := fromHost(t, p.app, "/login-flows/flow-1/password", passwordBody)
	offer, _ := body["passkey_offer"].(string)
	if offer == "" {
		t.Fatalf("no offer: %v", body)
	}
	status, body := doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/finish", offerBody(map[string]any{
		"passkey_offer": offer, "ceremony_id": "no-such-ceremony", "credential": map[string]any{"id": "AQID"},
	}))
	if status != 400 || body["code"] != "ceremony_expired" {
		t.Fatalf("finish of an unknown ceremony: %d %v, want ceremony_expired", status, body)
	}
	status, body = doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/begin", offerBody(map[string]any{"passkey_offer": offer}))
	if status != 400 || body["code"] != "offer_expired" {
		t.Fatalf("the offer after a refused finish: %d %v, want offer_expired", status, body)
	}
}

// Whoever chooses a test account shares it: none of them makes a passkey for it.
func TestPasskeyOffer_NotForATestAccount(t *testing.T) {
	p := newOfferApp(t, true)
	p.handler.flows.accepted.Remember("flow-1", p.user.ID, "https://example.com/callback", testClientID)
	offer := p.handler.hostPasskeyOffer(fiberCtx(t, loginDomainOrigin), "flow-1", p.user, byPassword, "https://example.com/callback", "")
	if offer == "" {
		t.Fatal("a person got no offer")
	}
	p.user.Kind = user.KindTest
	if offer := p.handler.hostPasskeyOffer(fiberCtx(t, loginDomainOrigin), "flow-1", p.user, byChoice, "https://example.com/callback", ""); offer != "" {
		t.Error("a test account was offered a passkey")
	}
	if status, _ := doJSON(t, p.app, "/login-flows/flow-1/passkey-offer/begin", offerBody(map[string]any{"passkey_offer": offer})); status != 400 {
		t.Errorf("taking up an offer as a test account answered %d, want 400", status)
	}
}
