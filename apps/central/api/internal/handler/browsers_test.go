package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
)

// Two sign-ins of one browser are two sessions, and are known to be in one
// browser; another browser's is not.
func TestBrowsers_KnowTheSessionsOfOneBrowser(t *testing.T) {
	sessions := NewAuthenticationStore(newTestRedisClient(t))
	enter := func(secure bool, session, cookie string) (browser string, set *http.Cookie) {
		t.Helper()
		engine := &sessionHydra{login: hydra.LoginRequest{Challenge: "flow-1", SessionID: session, Client: &hydra.OAuth2Client{ClientID: testClientID}}}
		entry := NewFlowEntryHandler(testFrontendURL, nil)
		entry.KnowsBrowsersWith(NewBrowsers(engine.client(t), sessions, secure, zap.NewNop()))
		app := fiber.New()
		app.Get("/login", entry.Login)
		req := httptest.NewRequest("GET", "/login?login_challenge=flow-1", nil)
		req.Header.Set("Cookie", cookie)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != fiber.StatusFound {
			t.Fatalf("status %d", resp.StatusCode)
		}
		browser, err = sessions.BrowserOf(session)
		if err != nil {
			t.Fatal(err)
		}
		if cookies := resp.Cookies(); len(cookies) == 1 {
			set = cookies[0]
		}
		return browser, set
	}

	first, cookie := enter(true, "s-1", "")
	if first == "" || cookie == nil || cookie.Name != "__Host-authway_browser_id" || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("browser %q, cookie %v", first, cookie)
	}
	if again, _ := enter(true, "s-2", cookie.Name+"="+cookie.Value); again != first {
		t.Errorf("signing in again: browser %q, want %q", again, first)
	}
	if other, _ := enter(true, "s-3", ""); other == "" || other == first {
		t.Errorf("another browser is %q", other)
	}
	if made, _ := enter(true, "s-4", cookie.Name+"=made-up"); uuid.Validate(made) != nil {
		t.Errorf("a made-up id was taken: %q", made)
	}
	if same, set := enter(true, "s-1", ""); same != first || set == nil || set.Value != first {
		t.Errorf("a request without the cookie made the session another browser's: %q, %v", same, set)
	}
	if _, plain := enter(false, "s-5", ""); plain == nil || plain.Name != "authway_browser_id" || plain.Secure {
		t.Errorf("over http: %v", plain)
	}
}

// What outlived a sign-out is not refreshed: not for the web, not for the
// installed tool that asked for it, but for the other tools of the device.
func TestARefreshInASessionThatEndedIsRefused(t *testing.T) {
	store, person := newTestRedisClient(t), uuid.New()
	sessions := NewAuthenticationStore(store)
	for session, asking := range map[string]string{"web-out": "", "tool-out": "tool"} {
		if err := sessions.SessionEnding(session, asking); err != nil {
			t.Fatal(err)
		}
	}
	app := fiber.New()
	app.Post("/hook", NewTokenHook([]string{"k"}, nil, installedTools{"tool", "other-tool"}, zap.NewNop()).RefusesOutdatedSignIns(newFakeUserService(), store).Hook)
	for _, tc := range []struct {
		client, session string
		status          int
	}{
		{"web", "web-out", 403},
		{"tool", "web-out", 204},
		{"web", "tool-out", 403},
		{"tool", "tool-out", 403},
		{"other-tool", "tool-out", 204},
		{"web", "going-on", 204},
	} {
		req := httptest.NewRequest("POST", "/hook", strings.NewReader(`{"session":{"id_token":{"subject":"`+person.String()+`"},"extra":{"sid":"`+tc.session+`"}},
			"request":{"client_id":"`+tc.client+`","grant_types":["refresh_token"]}}`))
		req.Header.Set(TokenHookHeader, "k")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.status {
			t.Errorf("%s in %s: status %d, want %d", tc.client, tc.session, resp.StatusCode, tc.status)
		}
	}
}

type unreadableRegistrations struct{ installedTools }

func (unreadableRegistrations) OnDevice(string) (bool, error) {
	return false, errors.New("unreachable")
}

// An application takes a refusal for the end of its sign-in: one whose
// registration cannot be read just now is to try again.
func TestARefreshIsNotRefusedForWhatCannotBeRead(t *testing.T) {
	store := newTestRedisClient(t)
	if err := NewAuthenticationStore(store).SessionEnding("s-1", ""); err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Post("/hook", NewTokenHook([]string{"k"}, nil, unreadableRegistrations{}, zap.NewNop()).RefusesOutdatedSignIns(newFakeUserService(), store).Hook)
	req := httptest.NewRequest("POST", "/hook", strings.NewReader(`{"session":{"id_token":{"subject":"`+uuid.NewString()+`"},"extra":{"sid":"s-1"}},
		"request":{"client_id":"tool","grant_types":["refresh_token"]}}`))
	req.Header.Set(TokenHookHeader, "k")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 500 {
		t.Errorf("status %d, want 500", resp.StatusCode)
	}
}
