package handler

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"authway/apps/central/api/internal/hydra"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

func TestTargetRefusal(t *testing.T) {
	registered := []string{"https://orders.example", "https://billing.example/v1", "api", "urn:example:orders"}
	for name, tc := range map[string]struct {
		values []string
		ok     bool
	}{
		"none":                              {nil, true},
		"one registered":                    {[]string{"https://orders.example"}, true},
		"two registered":                    {[]string{"https://billing.example/v1", "https://orders.example"}, true},
		"not registered":                    {[]string{"https://stranger.example"}, false},
		"one of two not registered":         {[]string{"https://orders.example", "https://stranger.example"}, false},
		"registered without the slash only": {[]string{"https://orders.example/"}, false},
		"a fragment":                        {[]string{"https://orders.example#x"}, false},
		"an empty fragment":                 {[]string{"https://orders.example#"}, false},
		"relative":                          {[]string{"api"}, false},
		"a registered URN":                  {[]string{"urn:example:orders"}, true},
		"empty":                             {[]string{""}, false},
	} {
		if got := targetRefusal(tc.values, registered) == ""; got != tc.ok {
			t.Errorf("%s: allowed=%v, want %v", name, got, tc.ok)
		}
	}
}

func TestSameTargets(t *testing.T) {
	if !sameTargets([]string{"a", "b"}, []string{"b", "a", "a"}) {
		t.Error("order and repeats should not matter")
	}
	if sameTargets([]string{"a"}, []string{"a", "b"}) || sameTargets([]string{"a", "b"}, []string{"a"}) {
		t.Error("a subset is not the same targets")
	}
}

func jwtWithAudience(aud any) string {
	payload, _ := json.Marshal(map[string]any{"aud": aud})
	return "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func TestJWTAudience(t *testing.T) {
	if got, ok := jwtAudience(jwtWithAudience([]string{"https://a", "https://b"})); !ok || !slices.Equal(got, []string{"https://a", "https://b"}) {
		t.Errorf("list: %v %v", got, ok)
	}
	if got, ok := jwtAudience(jwtWithAudience("https://a")); !ok || !slices.Equal(got, []string{"https://a"}) {
		t.Errorf("string: %v %v", got, ok)
	}
	if _, ok := jwtAudience("ory_at_opaque.value"); ok {
		t.Error("an opaque token read as a JWT")
	}
}

// stubAudiences answers the aud of the tokens it knows, all of them the
// client "m2m"'s except "theirs".
type stubAudiences map[string][]string

func (s stubAudiences) AudienceOf(token string) (hydra.TokenFacts, error) {
	if token == "unreachable" {
		return hydra.TokenFacts{}, errors.New("down")
	}
	aud, ok := s[token]
	owner := "m2m"
	switch token {
	case "theirs":
		owner = "another"
	case "held-by-confidential":
		owner = "confidential"
	}
	return hydra.TokenFacts{Audience: aud, ClientID: owner, Active: ok}, nil
}

// resourceEndpoint is a token endpoint in front of a stand-in authorization
// server that issues a token for issued.
func resourceEndpoint(t *testing.T, issued string, audiences TokenAudiences) (*fiber.App, *engineSeen) {
	t.Helper()
	seen := &engineSeen{}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.calls++
		b, _ := io.ReadAll(r.Body)
		seen.body = string(b)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": issued, "token_type": "bearer"})
	}))
	t.Cleanup(engine.Close)
	endpoint := NewTokenEndpoint(engine.URL, stubRegistrations{}, zap.NewNop())
	if audiences != nil {
		endpoint.ReadsAudiencesWith(audiences)
	}
	app := fiber.New()
	app.Post("/oauth2/token", endpoint.Token)
	return app, seen
}

func tokenErrorOf(t *testing.T, resp *http.Response) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return body.Error
}

func TestTokenEndpoint_ResourceIndicators(t *testing.T) {
	orders := "https%3A%2F%2Forders.example"
	billing := "https%3A%2F%2Fbilling.example"
	stranger := "https%3A%2F%2Fstranger.example"

	t.Run("a client's own token is for the resource servers named", func(t *testing.T) {
		app, seen := resourceEndpoint(t, jwtWithAudience([]string{"https://orders.example"}), nil)
		resp := postToken(t, app, "grant_type=client_credentials&client_id=m2m&client_secret=s&resource="+orders, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d", resp.StatusCode)
		}
		form, _ := url.ParseQuery(seen.body)
		if !slices.Equal(form["audience"], []string{"https://orders.example"}) || form.Has("resource") {
			t.Errorf("reached the engine as %q", seen.body)
		}
	})

	refusedBeforeTheEngine := map[string]string{
		"a client's own token for a resource server not registered": "grant_type=client_credentials&client_id=m2m&client_secret=s&resource=" + stranger,
		"a malformed resource indicator":                            "grant_type=authorization_code&code=c&client_id=m2m&resource=orders",
		"a code for a resource server not registered":               "grant_type=authorization_code&code=c&client_id=m2m&resource=" + stranger,
		"a token exchange":                                          "grant_type=" + url.QueryEscape(grantTypeTokenExchange) + "&client_id=m2m&resource=" + orders,
		"a refresh naming fewer than its grant":                     "grant_type=refresh_token&refresh_token=both&client_id=m2m&resource=" + orders,
		"a refresh naming another than its grant":                   "grant_type=refresh_token&refresh_token=orders&client_id=m2m&resource=" + billing,
	}
	for name, body := range refusedBeforeTheEngine {
		t.Run(name, func(t *testing.T) {
			app, seen := resourceEndpoint(t, jwtWithAudience([]string{"https://orders.example"}), stubAudiences{
				"both":   {"https://orders.example", "https://billing.example"},
				"orders": {"https://orders.example"},
			})
			resp := postToken(t, app, body, nil)
			if resp.StatusCode != http.StatusBadRequest || tokenErrorOf(t, resp) != errInvalidTarget {
				t.Errorf("answered %d, want 400 invalid_target", resp.StatusCode)
			}
			if seen.calls != 0 {
				t.Error("the request reached the authorization server")
			}
		})
	}

	t.Run("a token for other resource servers than named is not handed over", func(t *testing.T) {
		app, seen := resourceEndpoint(t, jwtWithAudience([]string{"https://orders.example"}), nil)
		resp := postToken(t, app, "grant_type=authorization_code&code=c&client_id=m2m&resource="+billing, nil)
		if resp.StatusCode != http.StatusBadRequest || tokenErrorOf(t, resp) != errInvalidTarget {
			t.Errorf("answered %d, want 400 invalid_target", resp.StatusCode)
		}
		if seen.calls != 1 {
			t.Errorf("engine calls %d", seen.calls)
		}
	})

	t.Run("an opaque token is read from the authorization server", func(t *testing.T) {
		app, _ := resourceEndpoint(t, "ory_at_x", stubAudiences{"ory_at_x": {"https://orders.example"}})
		resp := postToken(t, app, "grant_type=authorization_code&code=c&client_id=m2m&resource="+orders, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("answered %d", resp.StatusCode)
		}
	})

	t.Run("a token whose resource servers cannot be read is not handed over", func(t *testing.T) {
		app, _ := resourceEndpoint(t, "ory_at_x", nil)
		resp := postToken(t, app, "grant_type=authorization_code&code=c&client_id=m2m&resource="+orders, nil)
		if resp.StatusCode == http.StatusOK {
			t.Error("handed over a token that was not checked")
		}
	})

	t.Run("a refresh naming its grant's resource servers goes through", func(t *testing.T) {
		app, seen := resourceEndpoint(t, jwtWithAudience([]string{"https://orders.example"}), stubAudiences{"orders": {"https://orders.example"}})
		resp := postToken(t, app, "grant_type=refresh_token&refresh_token=orders&client_id=m2m&resource="+orders, nil)
		if resp.StatusCode != http.StatusOK || seen.calls != 1 {
			t.Errorf("answered %d after %d engine calls", resp.StatusCode, seen.calls)
		}
	})

	// Before the authorization server authenticated the client, the endpoint
	// does not tell whoever holds a refresh token whether it is live or what
	// it is for: a client with credentials, or a token of another client,
	// goes on to the authorization server, and what it issues is judged.
	for name, body := range map[string]string{
		"a client with a secret":                         "grant_type=refresh_token&refresh_token=both&client_id=m2m&client_secret=s&resource=" + orders,
		"a client with credentials that leaves them out": "grant_type=refresh_token&refresh_token=held-by-confidential&client_id=confidential&resource=" + orders,
		"another client's token":                         "grant_type=refresh_token&refresh_token=theirs&client_id=m2m&resource=" + orders,
	} {
		t.Run(name+": the grant is not read before the client is authenticated", func(t *testing.T) {
			app, seen := resourceEndpoint(t, jwtWithAudience([]string{"https://orders.example", "https://billing.example"}), stubAudiences{
				"both":                 {"https://orders.example", "https://billing.example"},
				"theirs":               {"https://orders.example", "https://billing.example"},
				"held-by-confidential": {"https://orders.example", "https://billing.example"},
			})
			resp := postToken(t, app, body, nil)
			if seen.calls != 1 {
				t.Fatal("the request did not reach the authorization server")
			}
			if resp.StatusCode != http.StatusBadRequest || tokenErrorOf(t, resp) != errInvalidTarget {
				t.Errorf("answered %d; a token for other resource servers than named must not be handed over", resp.StatusCode)
			}
		})
	}

	t.Run("an inactive refresh token is the authorization server's to refuse", func(t *testing.T) {
		app, seen := resourceEndpoint(t, jwtWithAudience([]string{"https://orders.example"}), stubAudiences{})
		postToken(t, app, "grant_type=refresh_token&refresh_token=spent&client_id=m2m&resource="+orders, nil)
		if seen.calls != 1 {
			t.Error("an inactive refresh token did not reach the authorization server")
		}
	})
}
