package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"authway/apps/central/api/pkg/clientdoc"
	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

type admitterStub struct {
	asked    []string
	refusing string
}

func (a *admitterStub) Admit(_ context.Context, clientID, redirectURI, _ string) error {
	a.asked = append(a.asked, clientID+" "+redirectURI)
	if a.refusing != "" {
		return &clientdoc.RefusedError{Reason: a.refusing}
	}
	return nil
}

func authorizeApp(a ClientAdmitter) *fiber.App {
	app := fiber.New()
	h := NewAuthorizationEndpoint("https://issuer.example/", "https://login.example/error", a, zap.NewNop())
	app.Get("/oauth2/authorize", h.Authorize)
	app.Post("/oauth2/authorize", h.Authorize)
	return app
}

// Every authorization request goes on to the authorization server with its
// query as it came; only a client named by an address is let in first.
func TestAuthorizationEndpoint_PassesTheRequestOnUnchanged(t *testing.T) {
	stub := &admitterStub{}
	app := authorizeApp(stub)
	query := "client_id=my-app&response_type=code&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&scope=openid+email&state=s%2Bt&resource=https%3A%2F%2Fapi.example"
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/oauth2/authorize?"+query, nil))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "https://issuer.example/oauth2/auth?"+query {
		t.Fatalf("%d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if len(stub.asked) != 0 {
		t.Errorf("a registered client was looked at: %v", stub.asked)
	}

	req := httptest.NewRequest(http.MethodPost, "/oauth2/authorize", strings.NewReader("client_id=my-app&response_type=code"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ = app.Test(req)
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusSeeOther || loc.Host != "issuer.example" || loc.Query().Get("client_id") != "my-app" || loc.Query().Get("response_type") != "code" {
		t.Fatalf("POST: %d %s", res.StatusCode, loc)
	}
}

func TestAuthorizationEndpoint_LetsADocumentClientInOrSendsTheRefusalToTheErrorScreen(t *testing.T) {
	stub := &admitterStub{}
	app := authorizeApp(stub)
	query := "client_id=" + url.QueryEscape("https://client.example/meta") + "&redirect_uri=" + url.QueryEscape("http://localhost:4000/callback") + "&response_type=code"
	res, _ := app.Test(httptest.NewRequest(http.MethodGet, "/oauth2/authorize?"+query, nil))
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "https://issuer.example/oauth2/auth?") {
		t.Fatalf("%d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if len(stub.asked) != 1 || stub.asked[0] != "https://client.example/meta http://localhost:4000/callback" {
		t.Errorf("asked %v", stub.asked)
	}

	stub.refusing = "No tenant of this server trusts the client."
	res, _ = app.Test(httptest.NewRequest(http.MethodGet, "/oauth2/authorize?"+query, nil))
	loc, _ := url.Parse(res.Header.Get("Location"))
	if loc.Host != "login.example" || loc.Query().Get("error") != "invalid_client" || loc.Query().Get("error_description") != stub.refusing {
		t.Fatalf("refusal went to %s", loc)
	}
}

// Only the requests that name a client by its document are counted: an
// application's ordinary sign-in is never limited here.
func TestOnlyForDocumentClients_LimitsOnlyDocumentClients(t *testing.T) {
	limited := 0
	app := fiber.New()
	app.All("/oauth2/authorize", OnlyForDocumentClients(func(c *fiber.Ctx) error {
		limited++
		return c.Next()
	}), func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })

	for _, target := range []string{
		"/oauth2/authorize?client_id=my-app&response_type=code",
		"/oauth2/authorize?client_id=" + url.QueryEscape("https://client.example/meta"),
	} {
		if _, err := app.Test(httptest.NewRequest(http.MethodGet, target, nil)); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth2/authorize", strings.NewReader("client_id="+url.QueryEscape("https://client.example/meta")))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
	if limited != 2 {
		t.Fatalf("limited %d requests, want the 2 naming a document", limited)
	}
}
