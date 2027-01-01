package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"authway/apps/central/api/internal/hydra"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type frontTenants map[string]string

func (t frontTenants) Registration(clientID string) (string, []string, error) {
	if clientID == "unreadable" {
		return "", nil, errors.New("connection refused")
	}
	if tenant, ok := t[clientID]; ok {
		return tenant, nil, nil
	}
	return "", nil, ErrNoSuchClient
}

type frontSessions struct {
	revoked []string
	used    string // the sign-out that went through
	fails   bool
}

func (s *frontSessions) GetLogoutRequest(challenge string) (*hydra.LogoutRequest, error) {
	if s.fails {
		return nil, errors.New("connection refused")
	}
	if challenge == s.used {
		return nil, hydra.ErrFlowExpired
	}
	return &hydra.LogoutRequest{Subject: "user-of-" + challenge, SessionID: "session-of-" + challenge}, nil
}

func (s *frontSessions) SignOutSession(subject, sessionID, _ string, _ func(string) (bool, error)) error {
	if sessionID != strings.Replace(subject, "user", "session", 1) {
		return errors.New("not the session of the sign-out")
	}
	s.revoked = append(s.revoked, subject)
	return nil
}

type front struct {
	app      *fiber.App
	sessions *frontSessions
	asked    []*http.Request
	answer   func(w http.ResponseWriter, r *http.Request)
}

func newFront(t *testing.T) *front {
	t.Helper()
	f := &front{sessions: &frontSessions{}}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.asked = append(f.asked, r)
		f.answer(w, r)
	}))
	t.Cleanup(engine.Close)
	h := NewSessionFront(engine.URL, "https://id.example.test", "https://api.example.test", "https://login.example.test/error",
		frontTenants{"app-a": "aaaa", "app-b": "bbbb"}, f.sessions, nil, zap.NewNop())
	h.now = func() time.Time { return time.Unix(2000, 0) }
	f.app = fiber.New()
	f.app.Get("/oauth2/auth", h.Authorize)
	f.app.Post("/oauth2/auth", h.Authorize)
	f.app.Get("/oauth2/sessions/logout", h.SignOut)
	return f
}

func (f *front) get(t *testing.T, target, cookies string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if cookies != "" {
		req.Header.Set("Cookie", cookies)
	}
	req.Header.Set("X-Forwarded-Host", "elsewhere.example.test")
	req.Header.Set("Authorization", "Bearer something")
	resp, err := f.app.Test(req, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func redirects(location string, cookies ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		for _, c := range cookies {
			w.Header().Add("Set-Cookie", c)
		}
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}
}

const (
	slotA      = "__Host-authway_session_aaaa=1000.ory_hydra_session=AA"
	slotB      = "__Host-authway_session_bbbb=1500.ory_hydra_session=BB"
	toConsent  = "https://api.example.test/flows/consent?consent_challenge=x"
	newSession = "ory_hydra_session=NEW; Path=/; Max-Age=60; HttpOnly; Secure; SameSite=Lax"
)

func TestSessionFront_SendsTheSessionOfTheClientsTenantAlone(t *testing.T) {
	for name, tc := range map[string]struct{ query, cookies, want string }{
		"its own":                         {"client_id=app-b", slotA + "; " + slotB, "ory_hydra_session=BB"},
		"none of its own":                 {"client_id=app-b", slotA, ""},
		"what binds the request too":      {"client_id=app-a", slotA + "; ory_hydra_login_csrf_1=c; other=1", "ory_hydra_login_csrf_1=c; ory_hydra_session=AA"},
		"never the plain one":             {"client_id=app-a", "ory_hydra_session=OLD", ""},
		"a client nobody knows":           {"client_id=nobody", slotA + "; " + slotB, ""},
		"no client":                       {"", slotA, ""},
		"a name that comes twice":         {"client_id=app-a", slotA + "; __Host-authway_session_aaaa=1.ory_hydra_session=PLANTED", ""},
		"a name without the host prefix":  {"client_id=app-a", "authway_session_aaaa=1.ory_hydra_session=PLANTED", ""},
		"another cookie under our name":   {"client_id=app-a", "__Host-authway_session_aaaa=1.ory_hydra_login_csrf=x", ""},
		"the step that ends a sign-in":    {"client_id=app-a&login_verifier=v", slotA, ""},
		"the step that ends a consent":    {"client_id=app-a&consent_verifier=v", slotA, ""},
		"a request object":                {"client_id=app-a&request=e30.eyJzY29wZSI6Im9wZW5pZCJ9.s", slotA, "ory_hydra_session=AA"},
		"a verifier in a request object":  {"client_id=app-a&request=e30.eyJsb2dpbl92ZXJpZmllciI6InYifQ.s", slotA, ""},
		"an unreadable request object":    {"client_id=app-a&request=e30", slotA, ""},
		"the first of two client ids":     {"client_id=app-a&client_id=app-b", slotA + "; " + slotB, "ory_hydra_session=AA"},
		"a second client id after no one": {"client_id=nobody&client_id=app-b", slotB, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFront(t)
			f.answer = redirects("https://api.example.test/flows/login?login_challenge=x")
			resp := f.get(t, "/oauth2/auth?"+tc.query, tc.cookies)
			if resp.StatusCode != http.StatusFound || len(f.asked) != 1 {
				t.Fatalf("status %d, asked %d times", resp.StatusCode, len(f.asked))
			}
			if got := f.asked[0].Header.Get("Cookie"); got != tc.want {
				t.Errorf("sent cookies %q, want %q", got, tc.want)
			}
			if f.asked[0].URL.RawQuery != tc.query {
				t.Errorf("query changed to %q", f.asked[0].URL.RawQuery)
			}
			for _, h := range []string{"X-Forwarded-Host", "Authorization"} {
				if f.asked[0].Header.Get(h) != "" {
					t.Errorf("%s went along", h)
				}
			}
		})
	}
}

func TestSessionFront_KeepsASessionOnceItsRequestWasChecked(t *testing.T) {
	for name, tc := range map[string]struct {
		location string
		kept     bool
	}{
		"on to consent":                                 {toConsent, true},
		"refused at the application's address":          {"https://app.example.test/cb?error=invalid_client", false},
		"refused at an address that looks like consent": {"https://api.example.test/flows/consent?consent_challenge=x&error=invalid_client", false},
		"consent of another host":                       {"https://elsewhere.example.test/flows/consent?consent_challenge=x", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFront(t)
			f.answer = redirects(tc.location, newSession, "ory_hydra_consent_csrf_1=c; Path=/; Max-Age=30; HttpOnly")
			resp := f.get(t, "/oauth2/auth?client_id=app-b&login_verifier=v", slotA+"; "+slotB)
			got := strings.Join(resp.Header.Values("Set-Cookie"), "\n")
			if !strings.Contains(got, "ory_hydra_consent_csrf_1=c; Path=/; Max-Age=30; HttpOnly") {
				t.Errorf("the binding cookie was not passed as it was: %s", got)
			}
			want := "__Host-authway_session_bbbb=2000.ory_hydra_session=NEW; Path=/; Max-Age=60; HttpOnly; Secure; SameSite=Lax"
			if strings.Contains(got, want) != tc.kept {
				t.Errorf("kept = %v, want %v: %s", !tc.kept, tc.kept, got)
			}
			if strings.Contains(got, "\nory_hydra_session") || strings.HasPrefix(got, "ory_hydra_session") || strings.Contains(got, "aaaa") {
				t.Errorf("another session was touched: %s", got)
			}
			if resp.Header.Get("Location") != tc.location || resp.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("answer changed: %v", resp.Header)
			}
		})
	}
}

func TestSessionFront_ASignInNotRememberedLeavesNobodySignedIn(t *testing.T) {
	const ended = "ory_hydra_session=; Path=/; Max-Age=0"
	for location, gone := range map[string]bool{toConsent: true, "https://app.example.test/cb?error=invalid_client": false} {
		f := newFront(t)
		f.answer = redirects(location, ended)
		got := strings.Join(f.get(t, "/oauth2/auth?client_id=app-a&login_verifier=v", slotA+"; "+slotB).Header.Values("Set-Cookie"), "\n")
		if strings.HasPrefix(got, "__Host-authway_session_aaaa=; ") != gone || strings.Contains(got, "bbbb") {
			t.Errorf("to %s: %q", location, got)
		}
	}
}

func TestSessionFront_LetsGoOfTheOldestSession(t *testing.T) {
	f := newFront(t)
	f.answer = redirects(toConsent, newSession)
	var held []string
	for i := range maxTenantSessions {
		held = append(held, "__Host-authway_session_t"+strconv.Itoa(i)+"="+strconv.Itoa(100+i)+".ory_hydra_session=S")
	}
	got := strings.Join(f.get(t, "/oauth2/auth?client_id=app-a&login_verifier=v", strings.Join(held, "; ")).Header.Values("Set-Cookie"), "\n")
	if !strings.Contains(got, "__Host-authway_session_t0=; ") || strings.Count(got, "Max-Age=0") != 1 {
		t.Errorf("want the oldest alone let go: %s", got)
	}
}

func TestSessionFront_DoesNotCallAnUnreadableTenantSignedOut(t *testing.T) {
	f := newFront(t)
	resp := f.get(t, "/oauth2/auth?client_id=unreadable&prompt=none", slotA)
	to, _ := url.Parse(resp.Header.Get("Location"))
	if len(f.asked) != 0 || to.Query().Get("error") != "temporarily_unavailable" {
		t.Errorf("asked %d times, sent to %s", len(f.asked), to)
	}
}

func TestSessionFront_TurnsAPostIntoAGet(t *testing.T) {
	f := newFront(t)
	req := httptest.NewRequest(http.MethodPost, "/oauth2/auth", strings.NewReader("client_id=app-a&scope=openid"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/oauth2/auth?client_id=app-a&scope=openid" || len(f.asked) != 0 {
		t.Errorf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestSessionFront_PassesAPageThrough(t *testing.T) {
	f := newFront(t)
	f.answer = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html;charset=UTF-8")
		_, _ = io.WriteString(w, "<form method=post>")
	}
	resp := f.get(t, "/oauth2/auth?client_id=app-a&consent_verifier=v", "")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "<form method=post>" || resp.Header.Get("Content-Type") != "text/html;charset=UTF-8" {
		t.Errorf("%d %q %v", resp.StatusCode, body, resp.Header)
	}
}

func TestSessionFront_SignsOut(t *testing.T) {
	// The engine opens a sign-out for the session it is shown, unless it ended.
	engine := func(ended string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			to := "https://id.example.test/oauth2/fallbacks/logout/callback"
			if c, err := r.Cookie("ory_hydra_session"); err == nil && c.Value != ended && r.URL.Query().Get("logout_verifier") == "" {
				to = "https://api.example.test/flows/logout?logout_challenge=" + c.Value
			}
			redirects(to)(w, r)
		}
	}
	all := slotA + "; " + slotB + "; ory_hydra_session=OLD"

	t.Run("naming nothing asks about the newest session still alive", func(t *testing.T) {
		f := newFront(t)
		f.answer = engine("BB")
		resp := f.get(t, "/oauth2/sessions/logout", all)
		if to := resp.Header.Get("Location"); !strings.HasSuffix(to, "logout_challenge=AA") {
			t.Errorf("sent to %s", to)
		}
		if got := resp.Header.Get("Set-Cookie"); !strings.HasPrefix(got, "__Host-authway_sign_out_all=AA; Path=/; ") || len(f.sessions.revoked) != 0 {
			t.Errorf("before it is confirmed: %s, ended %v", got, f.sessions.revoked)
		}
	})
	t.Run("a state with no address to return to is not the authorization server's to refuse", func(t *testing.T) {
		f := newFront(t)
		f.answer = engine("BB")
		f.get(t, "/oauth2/sessions/logout?state=s&ui_locales=ko", all)
		if got := f.asked[len(f.asked)-1].URL.RawQuery; got != "ui_locales=ko" {
			t.Errorf("asked with %q", got)
		}
		f.get(t, "/oauth2/sessions/logout?state=s&post_logout_redirect_uri=https%3A%2F%2Fapp.example.test", all)
		if got := f.asked[len(f.asked)-1].URL.Query(); got.Get("state") != "s" {
			t.Errorf("the state of a request with an address was dropped: %v", got)
		}
	})
	t.Run("and ends every one when confirmed", func(t *testing.T) {
		f := newFront(t)
		f.answer = engine("AA")
		f.sessions.used = "asked"
		resp := f.get(t, "/oauth2/sessions/logout?logout_verifier=v", all+"; __Host-authway_sign_out_all=asked")
		if got := strings.Join(f.sessions.revoked, " "); got != "user-of-BB user-of-OLD" {
			t.Errorf("ended %s", got)
		}
		if got := resp.Header.Values("Set-Cookie"); len(got) != 4 || strings.Count(strings.Join(got, " "), "Max-Age=0") != 4 {
			t.Errorf("cookies left: %v", got)
		}
	})
	for _, verifier := range []string{"made-up", ""} {
		t.Run("and ends none when a page only claims it, with verifier "+strconv.Quote(verifier), func(t *testing.T) {
			f := newFront(t)
			f.answer = engine("")
			f.get(t, "/oauth2/sessions/logout?logout_verifier="+verifier, all+"; __Host-authway_sign_out_all=asked")
			if len(f.sessions.revoked) != 0 {
				t.Errorf("ended %v", f.sessions.revoked)
			}
		})
	}
	t.Run("does not call someone signed out whose session could not be read", func(t *testing.T) {
		f := newFront(t)
		f.answer = engine("")
		f.sessions.fails = true
		if to := f.get(t, "/oauth2/sessions/logout", slotA).Header.Get("Location"); !strings.Contains(to, "error=temporarily_unavailable") {
			t.Errorf("sent to %s", to)
		}
	})
	t.Run("asks about no more sessions than a browser is given", func(t *testing.T) {
		f := newFront(t)
		f.answer = redirects("https://id.example.test/done")
		var held []string
		for i := range 3 * maxTenantSessions {
			held = append(held, "__Host-authway_session_t"+strconv.Itoa(i)+"=1.ory_hydra_session=S")
		}
		f.get(t, "/oauth2/sessions/logout", strings.Join(held, "; "))
		if len(f.asked) != maxTenantSessions+1 {
			t.Errorf("asked %d times", len(f.asked))
		}
	})
	t.Run("naming a token leaves the others", func(t *testing.T) {
		f := newFront(t)
		f.answer = engine("")
		f.get(t, "/oauth2/sessions/logout?id_token_hint=h", all)
		resp := f.get(t, "/oauth2/sessions/logout?logout_verifier=v", all)
		if len(f.sessions.revoked) != 0 || strings.Contains(strings.Join(resp.Header.Values("Set-Cookie"), " "), "session") {
			t.Errorf("ended %v, cookies %v", f.sessions.revoked, resp.Header.Values("Set-Cookie"))
		}
		for _, r := range f.asked {
			if r.Header.Get("Cookie") != "" {
				t.Errorf("a session went along: %s", r.Header.Get("Cookie"))
			}
		}
	})
}

func TestSessionFront_LogsNothingOfTheAddress(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	h := NewSessionFront("http://127.0.0.1:1", "https://id.example.test", "https://api.example.test", "https://login.example.test/error",
		frontTenants{"app-a": "aaaa"}, &frontSessions{}, nil, zap.New(core))
	app := fiber.New()
	app.Get("/oauth2/auth", h.Authorize)
	app.Get("/oauth2/sessions/logout", h.SignOut)
	for _, target := range []string{"/oauth2/auth?client_id=app-a&login_verifier=SECRET", "/oauth2/sessions/logout?id_token_hint=SECRET"} {
		if _, err := app.Test(httptest.NewRequest(http.MethodGet, target, nil), 10_000); err != nil {
			t.Fatal(err)
		}
	}
	if logs.Len() != 2 {
		t.Errorf("logged %d entries, want 2", logs.Len())
	}
	for _, entry := range logs.All() {
		if strings.Contains(entry.Message, "SECRET") || strings.Contains(fmt.Sprint(entry.ContextMap()), "SECRET") {
			t.Errorf("logged the address: %v", entry.ContextMap())
		}
	}
}
