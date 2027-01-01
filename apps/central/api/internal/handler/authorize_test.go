package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/clientdoc"
	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

type clientsStub struct{}

func (clientsStub) GetByClientID(clientID string) (*client.Client, error) {
	if clientID != "my-app" && clientID != "switched-off" {
		return nil, errors.New("no such client")
	}
	return &client.Client{ClientID: clientID, Active: clientID == "my-app", RedirectURIs: []string{"https://app.example/cb", "https://app.example/cb?from=login"}}, nil
}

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
	h := NewAuthorizationEndpoint("https://issuer.example/", "https://login.example/error", a, clientsStub{}, zap.NewNop())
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

// A request object is refused where the application hears it: at the redirect
// URI, when the client registered it, and never at any other address.
func TestAuthorizationEndpoint_RefusesARequestObjectAtARegisteredAddressOnly(t *testing.T) {
	app := authorizeApp(&admitterStub{})
	for name, tc := range map[string]struct{ query, want string }{
		"at the registered address": {
			"client_id=my-app&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&state=s%2Bt&request=a.b.",
			"https://app.example/cb?error=request_not_supported&state=s%2Bt"},
		"beside the address's own query": {
			"client_id=my-app&redirect_uri=https%3A%2F%2Fapp.example%2Fcb%3Ffrom%3Dlogin&request=a.b.",
			"https://app.example/cb?error=request_not_supported&from=login"},
		"in the fragment": {
			"client_id=my-app&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&response_mode=fragment&request=a.b.",
			"https://app.example/cb#error=request_not_supported"},
		"by reference": {
			"client_id=my-app&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&request_uri=https%3A%2F%2Fapp.example%2Fr",
			"https://app.example/cb?error=request_uri_not_supported"},
		"an address nobody registered": {
			"client_id=my-app&redirect_uri=https%3A%2F%2Felsewhere.example%2Fcb&request=a.b.",
			"https://login.example/error?error=request_not_supported"},
		"a client nobody registered": {
			"client_id=other&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&request=a.b.",
			"https://login.example/error?error=request_not_supported"},
		"a client switched off": {
			"client_id=switched-off&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&request=a.b.",
			"https://login.example/error?error=request_not_supported"},
		"a form the browser would have to post": {
			"client_id=my-app&redirect_uri=https%3A%2F%2Fapp.example%2Fcb&response_mode=form_post&request=a.b.",
			"https://login.example/error?error=request_not_supported"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := app.Test(httptest.NewRequest(http.MethodGet, "/oauth2/authorize?"+tc.query, nil))
			if err != nil {
				t.Fatal(err)
			}
			address, answer, _ := strings.Cut(strings.Replace(res.Header.Get("Location"), "#", "?", 1), "?")
			values, _ := url.ParseQuery(answer)
			if values.Get("error_description") == "" {
				t.Errorf("no description: %s", res.Header.Get("Location"))
			}
			values.Del("error_description")
			got := address + "?" + values.Encode()
			if strings.Contains(res.Header.Get("Location"), "#") {
				got = address + "#" + values.Encode()
			}
			if res.StatusCode != http.StatusSeeOther || got != tc.want {
				t.Errorf("%d %s, want %s", res.StatusCode, got, tc.want)
			}
		})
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
