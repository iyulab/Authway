package handler

import (
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestFlowEntry_HandsTheLoginUIAnOpaqueFlowID(t *testing.T) {
	app := fiber.New()
	app.Get("/login", NewFlowEntryHandler(testFrontendURL+"/", nil).Login)

	resp := get(t, app, "/login?login_challenge=abc%3D%3D", "")
	if resp.StatusCode != fiber.StatusFound || resp.Header.Get("Location") != testFrontendURL+"/login?flow=abc%3D%3D" {
		t.Fatalf("status %d location %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp = get(t, app, "/login", "")
	if resp.StatusCode != fiber.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), testFrontendURL+"/error?error=invalid_request") {
		t.Fatalf("missing challenge: status %d location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// settlerStub settles the flows named in it.
type settlerStub map[string]string

func (s settlerStub) LoginWithoutScreen(_ *fiber.Ctx, flow string) (string, bool) {
	to, ok := s["login:"+flow]
	return to, ok
}

func (s settlerStub) ConsentWithoutScreen(_ *fiber.Ctx, flow string) (string, bool) {
	to, ok := s["consent:"+flow]
	return to, ok
}

// A flow that needs nothing from the user never reaches the login UI.
func TestFlowEntry_SettledFlowsSkipTheScreen(t *testing.T) {
	h := NewFlowEntryHandler(testFrontendURL, settlerStub{
		"login:reused":    "https://issuer.example/after-login",
		"consent:skipped": "https://issuer.example/after-consent",
	})
	app := fiber.New()
	app.Get("/login", h.Login)
	app.Get("/consent", h.Consent)
	app.Get("/logout", h.Logout)

	for path, want := range map[string]string{
		"/login?login_challenge=reused":      "https://issuer.example/after-login",
		"/login?login_challenge=fresh":       testFrontendURL + "/login?flow=fresh",
		"/consent?consent_challenge=skipped": "https://issuer.example/after-consent",
		"/consent?consent_challenge=asked":   testFrontendURL + "/consent?flow=asked",
		// Signing out always asks the screen: it is the user's confirmation.
		"/logout?logout_challenge=reused": testFrontendURL + "/logout?flow=reused",
	} {
		resp := get(t, app, path, "")
		if resp.StatusCode != fiber.StatusFound || resp.Header.Get("Location") != want {
			t.Errorf("%s: status %d location %q, want %q", path, resp.StatusCode, resp.Header.Get("Location"), want)
		}
	}
}

// screensStub opens the screens of the flows named in it at a host.
type screensStub map[string]string

func (s screensStub) LoginScreenHost(_ *fiber.Ctx, flow string) string   { return s["login:"+flow] }
func (s screensStub) ConsentScreenHost(_ *fiber.Ctx, flow string) string { return s["consent:"+flow] }
func (s screensStub) LogoutScreenHost(_ *fiber.Ctx, flow string) string  { return s["logout:"+flow] }

// A flow of a client with a proved login domain opens its screen there; any
// other flow, device codes and the error screen stay on the deployment's own.
func TestFlowEntry_OpensAClientsScreenAtItsLoginDomain(t *testing.T) {
	h := NewFlowEntryHandler(testFrontendURL, nil)
	h.OpensScreensWith(screensStub{"login:own": "login.example.org", "consent:own": "login.example.org", "logout:own": "login.example.org"})
	app := fiber.New()
	app.Get("/login", h.Login)
	app.Get("/consent", h.Consent)
	app.Get("/logout", h.Logout)
	app.Get("/device", h.Device)

	for path, want := range map[string]string{
		"/login?login_challenge=own":       "https://login.example.org/login?flow=own",
		"/login?login_challenge=other":     testFrontendURL + "/login?flow=other",
		"/consent?consent_challenge=own":   "https://login.example.org/consent?flow=own",
		"/consent?consent_challenge=other": testFrontendURL + "/consent?flow=other",
		"/logout?logout_challenge=own":     "https://login.example.org/logout?flow=own",
		"/logout?logout_challenge=other":   testFrontendURL + "/logout?flow=other",
		"/device?device_challenge=own":     testFrontendURL + "/device?flow=own",
	} {
		resp := get(t, app, path, "")
		if resp.StatusCode != fiber.StatusFound || resp.Header.Get("Location") != want {
			t.Errorf("%s: status %d location %q, want %q", path, resp.StatusCode, resp.Header.Get("Location"), want)
		}
	}
	if loc := get(t, app, "/login", "").Header.Get("Location"); !strings.HasPrefix(loc, testFrontendURL+"/error?") {
		t.Errorf("no flow: %q, want the deployment's error screen", loc)
	}
}
