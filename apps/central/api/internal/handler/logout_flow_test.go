package handler

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
)

// fakeHydraLogout serves the Hydra admin calls a logout makes and records the
// session revocations.
type fakeHydraLogout struct {
	mu           sync.Mutex
	revokeStatus int
	unnamed      bool   // no application asked for the sign-out
	asking       string // the one that did; "app" when not set
	acceptBody   string
	acceptCalls  int
	revokedLogin string
	bySubject    bool     // a call named the whole subject
	revoked      []string // consents, by id
	signOuts     recordedSignOuts
}

// recordedSignOuts keeps the subjects a logout recorded as signed out.
type recordedSignOuts struct{ subjects, clients []string }

func (r *recordedSignOuts) RecordSignOut(_ *fiber.Ctx, subject, clientID string, everywhere bool) {
	if everywhere {
		clientID += " everywhere"
	}
	r.subjects, r.clients = append(r.subjects, subject), append(r.clients, clientID)
}

func (f *fakeHydraLogout) server(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/admin/oauth2/auth/requests/logout":
			if r.URL.Query().Get("logout_challenge") != "chal-1=" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"not_found"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"challenge":"chal-1=","subject":"user-123","sid":"here","rp_initiated":` + strconv.FormatBool(!f.unnamed) + `,"client":{"client_id":"` + cmp.Or(f.asking, "app") + `"}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/admin/oauth2/auth/requests/logout/accept":
			f.acceptCalls++
			if r.Body != nil {
				var b strings.Builder
				buf := make([]byte, 512)
				for {
					n, err := r.Body.Read(buf)
					b.Write(buf[:n])
					if err != nil {
						break
					}
				}
				f.acceptBody = b.String()
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"redirect_to":"https://example.com/logged-out"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sessions/consent"):
			// The subject's sessions are listed before they are ended.
			_, _ = w.Write([]byte(`[
				{"consent_request_id":"c-app","consent_request":{"login_session_id":"here","client":{"client_id":"app"}}},
				{"consent_request_id":"c-other-app","consent_request":{"login_session_id":"here","client":{"client_id":"other-app"}}},
				{"consent_request_id":"c-tool","consent_request":{"login_session_id":"here","client":{"client_id":"tool"}}},
				{"consent_request_id":"c-phone","consent_request":{"login_session_id":"elsewhere","client":{"client_id":"app"}}}
			]`))
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/sessions/login"):
			f.revokedLogin += r.URL.Query().Get("sid")
			f.bySubject = f.bySubject || r.URL.Query().Has("subject")
			w.WriteHeader(f.revokeStatus)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/sessions/consent"):
			f.revoked = append(f.revoked, r.URL.Query().Get("consent_request_id"))
			f.bySubject = f.bySubject || r.URL.Query().Has("subject")
			w.WriteHeader(f.revokeStatus)
		default:
			t.Errorf("unexpected Hydra call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// installedTools are the clients installed on a device.
type installedTools []string

func (installedTools) Registration(string) (string, []string, error) { return "", nil, nil }
func (i installedTools) OnDevice(clientID string) (bool, error) {
	return slices.Contains(i, clientID), nil
}

func runLogout(t *testing.T, f *fakeHydraLogout, flow string) (int, map[string]any) {
	t.Helper()
	return runLogoutWith(t, f, flow, "")
}

func runLogoutWith(t *testing.T, f *fakeHydraLogout, flow, sent string) (int, map[string]any) {
	t.Helper()
	srv := f.server(t)
	t.Cleanup(srv.Close)
	h := NewLogoutFlowHandler(hydra.NewClient(srv.URL), &f.signOuts, installedTools{"tool"}, zap.NewNop())
	app := fiber.New()
	app.Post("/logout-flows/:flow", h.CompleteLogout)
	req := httptest.NewRequest("POST", "/logout-flows/"+flow, strings.NewReader(sent))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

// Accepting a logout only ends the browser session; tokens issued before it
// in it must also stop working. The user's other sessions go on — a sign-out in
// one browser signed every other device out too — and so does a tool installed
// on the device, which only borrowed the browser to sign in. Where the browser
// goes next is Hydra's answer, passed through unchanged.
func TestLogoutFlow_EndsWhatWasGivenInTheSessionAfterAccept(t *testing.T) {
	f := &fakeHydraLogout{revokeStatus: http.StatusNoContent}
	status, body := runLogout(t, f, "chal-1%3D")

	if status != fiber.StatusOK || body["next"] != "redirect" || body["redirect_to"] != "https://example.com/logged-out" {
		t.Fatalf("status %d body %v, want next=redirect to Hydra's redirect_to", status, body)
	}
	if got := strings.Join(f.revoked, " "); f.revokedLogin != "here" || got != "c-app c-other-app" || f.bySubject {
		t.Errorf("ended the session %q and the consents %q, by subject: %v", f.revokedLogin, got, f.bySubject)
	}
	if f.acceptBody != "" {
		t.Errorf("accept sent body %q; Hydra takes none and decides the destination itself", f.acceptBody)
	}
	// Signing out through the screen is the same event as through the API:
	// it was audited (and announced to webhooks) only on the API.
	if len(f.signOuts.subjects) != 1 || f.signOuts.subjects[0] != "user-123" {
		t.Errorf("recorded sign-outs %v, want [user-123]", f.signOuts.subjects)
	}
	if f.signOuts.clients[0] != "app" {
		t.Errorf("recorded as asked for by %q", f.signOuts.clients[0])
	}
}

// The tool that signs out is signed out.
func TestLogoutFlow_AnInstalledToolThatSignsOutDoesNotStay(t *testing.T) {
	f := &fakeHydraLogout{revokeStatus: http.StatusNoContent, asking: "tool"}
	runLogout(t, f, "chal-1%3D")
	if got := strings.Join(f.revoked, " "); got != "c-app c-other-app c-tool" {
		t.Errorf("ended the consents %q", got)
	}
}

// Any page can send a browser to a sign-out that names nobody; it ends nothing
// until the user says so.
func TestLogoutFlow_AsksFirstWhenNoApplicationSignsOut(t *testing.T) {
	for _, sent := range []string{"", "{}", `{"confirmed":false}`} {
		f := &fakeHydraLogout{revokeStatus: http.StatusNoContent, unnamed: true}
		status, body := runLogoutWith(t, f, "chal-1%3D", sent)
		if status != fiber.StatusOK || body["next"] != "confirm" || f.acceptCalls != 0 || f.revokedLogin != "" {
			t.Errorf("%q: status %d body %v, accepted %d, revoked %q", sent, status, body, f.acceptCalls, f.revokedLogin)
		}
	}
	f := &fakeHydraLogout{revokeStatus: http.StatusNoContent, unnamed: true}
	if _, body := runLogoutWith(t, f, "chal-1%3D", `{"confirmed":true}`); body["next"] != "redirect" || f.revokedLogin != "here" {
		t.Errorf("confirmed: body %v, revoked %q", body, f.revokedLogin)
	}
}

// Revocation is best effort on this browser path: the user still gets sent
// back to their application when Hydra's revoke calls fail.
func TestLogoutFlow_RevocationFailureStillRedirects(t *testing.T) {
	f := &fakeHydraLogout{revokeStatus: http.StatusInternalServerError}
	status, body := runLogout(t, f, "chal-1%3D")
	if status != fiber.StatusOK || body["redirect_to"] != "https://example.com/logged-out" {
		t.Fatalf("status %d body %v, want the redirect despite revocation failure", status, body)
	}
}

func TestLogoutFlow_UnknownFlowIsAClientError(t *testing.T) {
	f := &fakeHydraLogout{revokeStatus: http.StatusNoContent}
	status, body := runLogout(t, f, "no-such-flow")
	if status != fiber.StatusBadRequest || body["code"] != "invalid_flow" {
		t.Fatalf("status %d body %v, want 400 invalid_flow", status, body)
	}
	if f.acceptCalls != 0 {
		t.Errorf("accept called %d times for an unknown flow", f.acceptCalls)
	}
}
