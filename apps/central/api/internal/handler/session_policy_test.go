package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/user"
)

func TestSessionPolicy_Lifetime(t *testing.T) {
	tenant := uuid.New()
	of := func(d time.Duration) SessionPolicy {
		return SessionPolicy{Timeout: func(uuid.UUID) time.Duration { return d }}
	}
	cases := []struct {
		name         string
		policy       SessionPolicy
		keepSignedIn bool
		want         time.Duration
	}{
		{"no tenant lookup: the default", SessionPolicy{}, false, defaultSessionTimeout},
		{"a tenant without a timeout: the default", of(0), false, defaultSessionTimeout},
		{"the tenant's timeout", of(8 * time.Hour), false, 8 * time.Hour},
		{"keep me signed in outlasts the tenant's timeout", of(8 * time.Hour), true, keepSignedInFor},
		{"keep me signed in without a tenant lookup", SessionPolicy{}, true, keepSignedInFor},
		{"a timeout past what a session can last is cut to it", of(365 * 24 * time.Hour), false, keepSignedInFor},
	}
	for _, tc := range cases {
		if got := tc.policy.lifetime(tenant, tc.keepSignedIn); got != tc.want {
			t.Errorf("%s: lifetime = %s, want %s", tc.name, got, tc.want)
		}
	}
}

// Using a sliding session makes it last its length again, never past its last
// day; any other session ends when its sign-in said.
func TestSessionPolicy_Extension(t *testing.T) {
	on := SessionPolicy{Slides: func(uuid.UUID) bool { return true }}
	off := SessionPolicy{Slides: func(uuid.UUID) bool { return false }}
	now := time.Now()
	const week = 7 * 24 * time.Hour
	signedIn := func(ago, slides time.Duration) Authentication {
		return Authentication{At: now.Add(-ago), Slides: slides, Ends: now.Add(time.Hour)}
	}
	for name, tc := range map[string]struct {
		policy SessionPolicy
		opened Authentication
		want   time.Duration
	}{
		"used within its length":             {on, signedIn(week, 2*week), 2 * week},
		"near its last day: only until then": {on, signedIn(longestSlidingSession-week, 2*week), week},
		"past its last day":                  {on, signedIn(longestSlidingSession+time.Hour, week), 0},
		"less than a second before the end":  {on, signedIn(longestSlidingSession-time.Millisecond, week), 0},
		"over, and its cookie copied":        {on, Authentication{At: now.Add(-week), Slides: week, Ends: now.Add(-time.Second)}, 0},
		"opened before the setting was on":   {on, signedIn(week, 0), 0},
		"the setting was turned off since":   {off, signedIn(week, week), 0},
		"a deployment without the setting":   {SessionPolicy{}, signedIn(week, week), 0},
	} {
		if got := tc.policy.extension(uuid.New(), tc.opened, now); got != tc.want {
			t.Errorf("%s: extension = %s, want %s", name, got, tc.want)
		}
	}
}

// From the sign-in to the reuse: a sliding session is opened as one, and
// reusing it asks the authorization server to count again; without the
// setting a reuse asks for nothing.
func TestSignIn_ASlidingSessionGoesOnWhenItIsReused(t *testing.T) {
	for _, slides := range []bool{true, false} {
		u := buildTestUser(t, "unused", false)
		h := &sessionHydra{login: hydra.LoginRequest{Challenge: "flow-1", SessionID: "session-1", Client: &hydra.OAuth2Client{ClientID: testClientID}}}
		flows := newSignIn(h.client(t), newFakeUserService(u), zap.NewNop(), newTestRedisClient(t), SignInPolicy{Sessions: SessionPolicy{
			Timeout: func(uuid.UUID) time.Duration { return 2 * time.Hour },
			Slides:  func(uuid.UUID) bool { return slides },
		}})
		if _, err := flows.afterFirstFactor("flow-1", u, byPassword, false); err != nil {
			t.Fatal(err)
		}
		if h.acceptedLogin.ExtendSession {
			t.Errorf("slides=%v: the sign-in itself asked to extend a session", slides)
		}

		if _, err := flows.reuse("flow-2", "session-1", u, nil); err != nil {
			t.Fatal(err)
		}
		got, want := h.acceptedLogin, 0
		if slides {
			want = int((2 * time.Hour).Seconds())
		}
		a, ok := flows.authentications.Lookup("session-1", u.ID.String())
		if left := time.Until(a.Ends); !ok || left < 2*time.Hour-time.Minute || left > 2*time.Hour {
			t.Errorf("slides=%v: the session is kept as ending in %s, want two hours", slides, left)
		}
		if got.ExtendSession != slides || got.RememberFor != want {
			t.Errorf("slides=%v: the reuse asked for extend=%v, %ds; want %v, %ds", slides, got.ExtendSession, got.RememberFor, slides, want)
		}
	}
}

// The end of a session is kept with it; one recorded before ends were kept
// ends when the longest would, and one nothing is known of is over.
func TestAuthentication_Over(t *testing.T) {
	store := NewAuthenticationStore(newTestRedisClient(t))
	now := time.Now()
	for name, tc := range map[string]struct {
		at, ends time.Time
		want     bool
	}{
		"before its end":                      {now.Add(-time.Hour), now.Add(time.Minute), false},
		"after its end":                       {now.Add(-time.Hour), now.Add(-time.Minute), true},
		"no end kept":                         {now.Add(-time.Hour), time.Time{}, false},
		"no end kept, older than any session": {now.Add(-keepSignedInFor), time.Time{}, true},
	} {
		store.Record("session-1", "user-1", Authentication{At: tc.at, Ends: tc.ends})
		if a, ok := store.Lookup("session-1", "user-1"); !ok || a.over(now) != tc.want {
			t.Errorf("%s: kept=%v, over=%v, want %v", name, ok, a.over(now), tc.want)
		}
	}
	if a, _ := store.Lookup("unknown", "user-1"); !a.over(now) {
		t.Error("a session nothing is known of is not over")
	}
}

func TestStartAgain(t *testing.T) {
	const request = "https://issuer.example/oauth2/auth?client_id=a&state=s"
	for requestURL, want := range map[string]string{
		request: request,
		"https://issuer.example/oauth2/device/verify?user_code=ABCDEFGH": "",
		"javascript:alert(1)//oauth2/auth":                               "",
		"/oauth2/auth?client_id=a":                                       "",
		"":                                                               "",
	} {
		if got := startAgain(requestURL); got != want {
			t.Errorf("startAgain(%q) = %q, want %q", requestURL, got, want)
		}
	}
}

func TestAsksForNoPrompt(t *testing.T) {
	cases := map[string]bool{
		"https://issuer.example/oauth2/auth?client_id=a&prompt=none":       true,
		"https://issuer.example/oauth2/auth?prompt=none&client_id=a":       true,
		"https://issuer.example/oauth2/auth?client_id=a&prompt=login":      false,
		"https://issuer.example/oauth2/auth?client_id=a":                   false,
		"https://issuer.example/oauth2/auth?client_id=a&state=prompt=none": false,
		"":      false,
		"%zz:/": false,
	}
	for requestURL, want := range cases {
		if got := asksForNoPrompt(requestURL); got != want {
			t.Errorf("asksForNoPrompt(%q) = %v, want %v", requestURL, got, want)
		}
	}
}

// sessionHydra stands in for the authorization server's admin API and keeps
// what it was told to accept or reject.
type sessionHydra struct {
	login   hydra.LoginRequest
	consent hydra.ConsentRequest

	acceptedLogin   *hydra.AcceptLoginRequest
	rejectedLogin   map[string]string
	acceptedConsent *hydra.AcceptConsentRequest
	// revokedFor lists the subjects whose login sessions were ended.
	revokedFor []string
}

func (f *sessionHydra) client(t *testing.T) *hydra.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/requests/login"):
			_ = json.NewEncoder(w).Encode(f.login)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/requests/login/accept"):
			f.acceptedLogin = &hydra.AcceptLoginRequest{}
			_ = json.NewDecoder(r.Body).Decode(f.acceptedLogin)
			_, _ = w.Write([]byte(`{"redirect_to":"https://issuer.example/after-login"}`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/requests/login/reject"):
			f.rejectedLogin = map[string]string{}
			_ = json.NewDecoder(r.Body).Decode(&f.rejectedLogin)
			_, _ = w.Write([]byte(`{"redirect_to":"https://app.example/callback?error=login_required"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sessions/consent"):
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/sessions/"):
			if strings.HasSuffix(r.URL.Path, "/sessions/login") {
				f.revokedFor = append(f.revokedFor, r.URL.Query().Get("subject"))
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/requests/consent"):
			_ = json.NewEncoder(w).Encode(f.consent)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/requests/consent/accept"):
			f.acceptedConsent = &hydra.AcceptConsentRequest{}
			_ = json.NewDecoder(r.Body).Decode(f.acceptedConsent)
			_, _ = w.Write([]byte(`{"redirect_to":"https://issuer.example/after-consent"}`))
		default:
			t.Errorf("unexpected call to the authorization server: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return hydra.NewClient(srv.URL)
}

// Every sign-in opens a session, and the user's choice only sets its length.
func TestSignIn_OpensASessionWhateverTheUserChose(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	policy := SessionPolicy{Timeout: func(tenantID uuid.UUID) time.Duration {
		if tenantID != u.TenantID {
			t.Errorf("the policy was asked about tenant %s, want the user's %s", tenantID, u.TenantID)
		}
		return 2 * time.Hour
	}}
	for _, tc := range []struct {
		name         string
		method       signInMethod
		keepSignedIn bool
		want         time.Duration
	}{
		{"password, box left unticked", byPassword, false, 2 * time.Hour},
		{"password, keep me signed in", byPassword, true, keepSignedInFor},
		{"emailed link", byEmailedLink, false, 2 * time.Hour},
		{"another identity provider", byProvider("google"), false, 2 * time.Hour},
	} {
		h := &sessionHydra{login: hydra.LoginRequest{Challenge: "flow-1", Client: &hydra.OAuth2Client{ClientID: testClientID}}}
		flows := newSignIn(h.client(t), newFakeUserService(u), zap.NewNop(), newTestRedisClient(t), SignInPolicy{Sessions: policy})

		step, err := flows.afterFirstFactor("flow-1", u, tc.method, tc.keepSignedIn)
		if err != nil || step.RedirectTo == "" {
			t.Fatalf("%s: step %+v, err %v", tc.name, step, err)
		}
		got := h.acceptedLogin
		if got == nil || !got.Remember {
			t.Fatalf("%s: the login was accepted as %+v, want a remembered one", tc.name, got)
		}
		if got.RememberFor != int(tc.want.Seconds()) {
			t.Errorf("%s: session lifetime = %ds, want %s", tc.name, got.RememberFor, tc.want)
		}
	}
}

// The choice made with the first factor survives the second factor step.
func TestSignIn_KeepsTheChoiceAcrossTheSecondFactor(t *testing.T) {
	u := buildTestUser(t, "unused", true)
	h := &sessionHydra{}
	flows := newSignIn(h.client(t), newFakeUserService(u), zap.NewNop(), newTestRedisClient(t), SignInPolicy{})

	step, err := flows.afterFirstFactor("flow-1", u, byPassword, true)
	if err != nil || step.MFAChallenge == "" {
		t.Fatalf("step %+v, err %v, want a second factor owed", step, err)
	}
	if h.acceptedLogin != nil {
		t.Fatal("the login was accepted before the second factor")
	}
	pending, ok := flows.pending.Get(step.MFAChallenge)
	if !ok || !pending.KeepSignedIn {
		t.Errorf("parked sign-in = %+v, want the keep-me-signed-in choice kept", pending)
	}
}

func newSessionFlowApp(t *testing.T, h *sessionHydra, u *user.User, clients ...*client.Client) *fiber.App {
	t.Helper()
	handler := NewAuthHandler(newFakeUserService(u), newFakeClientService(clients...), fakeClaimsService{}, &fakeMFAService{}, h.client(t), zap.NewNop(), nil, newTestRedisClient(t), allowedSignInMethods{}, SignInPolicy{})
	signedInJustNow(handler, u)
	app := fiber.New()
	app.Get("/api/v1/login-flows/:flow", handler.GetLoginFlow)
	app.Get("/consent-flows/:flow", handler.GetConsentFlow)
	app.Post("/consent-flows/:flow/accept", handler.AcceptConsent)
	return app
}

// A browser session of another tenant is not this client's to use. Asked for
// an answer without a prompt, the application is told so; asked plainly, the
// request starts again as one that asks the user to sign in — a request that
// reuses the session can only be accepted for the session's own user, so a
// sign-in accepted on it would be thrown away and the user asked a second time.
func TestGetLoginFlow_AnotherTenantsSession(t *testing.T) {
	u := &user.User{ID: uuid.New(), TenantID: uuid.New(), Email: "user@example.com", Active: true}
	c := &client.Client{Active: true, ID: uuid.New(), TenantID: uuid.New(), ClientID: testClientID}
	request := func(requestURL string) *sessionHydra {
		return &sessionHydra{login: hydra.LoginRequest{
			Challenge: "flow-1", Skip: true, SessionID: testSessionID, Subject: u.ID.String(), RequestURL: requestURL,
			Client: &hydra.OAuth2Client{ClientID: testClientID, ClientName: "Test App"},
		}}
	}

	silent := request("https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=none")
	status, body := getJSON(t, newSessionFlowApp(t, silent, u, c), "/api/v1/login-flows/flow-1")
	if status != fiber.StatusOK || body["next"] != "redirect" || body["redirect_to"] != "https://app.example/callback?error=login_required" {
		t.Fatalf("silent request: status %d body %v, want a redirect back to the application", status, body)
	}
	if silent.rejectedLogin["error"] != "login_required" {
		t.Errorf("silent request: rejected with %v, want login_required", silent.rejectedLogin)
	}
	if silent.acceptedLogin != nil {
		t.Error("silent request: another tenant's session was accepted")
	}

	for _, tc := range []struct {
		name       string
		requestURL string
		want       string // redirect_to, or "" for the sign-in form
	}{
		{"plain request", "https://issuer.example/oauth2/auth?client_id=" + testClientID + "&state=s1",
			"https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=login&state=s1"},
		{"another prompt is kept", "https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=consent",
			"https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=consent+login"},
		// The request already asks for a sign-in and the session still answers
		// it: starting again would only come back here.
		{"already asking for a sign-in", "https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=login", ""},
		{"no request address to start again from", "", ""},
	} {
		h := request(tc.requestURL)
		status, body = getJSON(t, newSessionFlowApp(t, h, u, c), "/api/v1/login-flows/flow-1")
		if status != fiber.StatusOK {
			t.Fatalf("%s: status %d body %v", tc.name, status, body)
		}
		if tc.want == "" {
			if body["next"] != "form" {
				t.Errorf("%s: body %v, want the sign-in form", tc.name, body)
			}
		} else if body["next"] != "redirect" || body["redirect_to"] != tc.want {
			t.Errorf("%s: body %v, want a redirect to %s", tc.name, body, tc.want)
		}
		if h.rejectedLogin != nil || h.acceptedLogin != nil {
			t.Errorf("%s: the flow was settled (accept %v, reject %v) before the user signed in", tc.name, h.acceptedLogin, h.rejectedLogin)
		}
	}
}

// A browser session whose user is gone is ended, and the user is asked to sign
// in on a request that does not reuse it. Rejecting the request instead sends
// the browser back to the application with an error: the first attempt is lost.
func TestGetLoginFlow_SessionOfAUserWhoIsGone(t *testing.T) {
	u := &user.User{ID: uuid.New(), TenantID: uuid.New(), Email: "user@example.com", Active: true}
	c := &client.Client{Active: true, ID: uuid.New(), TenantID: u.TenantID, ClientID: testClientID}
	gone := uuid.NewString()
	request := func(requestURL string) *sessionHydra {
		return &sessionHydra{login: hydra.LoginRequest{
			Challenge: "flow-1", Skip: true, Subject: gone, RequestURL: requestURL,
			Client: &hydra.OAuth2Client{ClientID: testClientID, ClientName: "Test App"},
		}}
	}

	for _, tc := range []struct {
		name       string
		requestURL string
		want       string
		rejected   bool
	}{
		{"plain request", "https://issuer.example/oauth2/auth?client_id=" + testClientID,
			"https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=login", false},
		{"asked without a prompt", "https://issuer.example/oauth2/auth?client_id=" + testClientID + "&prompt=none",
			"https://app.example/callback?error=login_required", true},
		{"no request address to start again from", "", "https://app.example/callback?error=login_required", true},
	} {
		h := request(tc.requestURL)
		status, body := getJSON(t, newSessionFlowApp(t, h, u, c), "/api/v1/login-flows/flow-1")
		if status != fiber.StatusOK || body["next"] != "redirect" || body["redirect_to"] != tc.want {
			t.Errorf("%s: status %d body %v, want a redirect to %s", tc.name, status, body, tc.want)
		}
		if (h.rejectedLogin != nil) != tc.rejected {
			t.Errorf("%s: rejected = %v, want rejected = %v", tc.name, h.rejectedLogin, tc.rejected)
		}
		if len(h.revokedFor) != 1 || h.revokedFor[0] != gone {
			t.Errorf("%s: sessions ended for %v, want the session's subject", tc.name, h.revokedFor)
		}
		if h.acceptedLogin != nil {
			t.Errorf("%s: a session without a user was accepted", tc.name)
		}
	}
}

// Reusing a session neither lengthens it nor marks the consent step.
func TestGetLoginFlow_ReusedSessionKeepsItsLifetime(t *testing.T) {
	tenantID := uuid.New()
	u := &user.User{ID: uuid.New(), TenantID: tenantID, Email: "user@example.com", Active: true}
	c := &client.Client{Active: true, ID: uuid.New(), TenantID: tenantID, ClientID: testClientID}
	h := &sessionHydra{login: hydra.LoginRequest{
		Challenge: "flow-1", Skip: true, SessionID: testSessionID, Subject: u.ID.String(),
		Client: &hydra.OAuth2Client{ClientID: testClientID},
	}}

	status, body := getJSON(t, newSessionFlowApp(t, h, u, c), "/api/v1/login-flows/flow-1")
	if status != fiber.StatusOK || body["next"] != "redirect" {
		t.Fatalf("status %d body %v, want next=redirect", status, body)
	}
	got := h.acceptedLogin
	if got == nil || got.Subject != u.ID.String() {
		t.Fatalf("accepted %+v, want the session's user", got)
	}
	if got.Remember || got.RememberFor != 0 {
		t.Errorf("accepted with remember=%v for %ds: a reused session's lifetime was set when it was opened", got.Remember, got.RememberFor)
	}
	if _, marked := got.Context["sso"]; marked {
		t.Error("the reused session marks the consent step: arriving on a session is no reason to skip the question")
	}
}

func consentRequestFor(u *user.User, skip, clientSkips bool, context map[string]any) hydra.ConsentRequest {
	return hydra.ConsentRequest{
		Challenge: "cf-1", Subject: u.ID.String(), RequestedScope: []string{"openid", "email"},
		Client:  &hydra.OAuth2Client{ClientID: testClientID, ClientName: "App", SkipConsent: clientSkips},
		Skip:    skip,
		Context: context,
	}
}

// The authorization server reports a client registered to skip consent only
// as client.skip_consent — `skip` stays false until a consent is remembered.
func TestConsentFlow_ClientRegisteredToSkipIsNotAsked(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	h := &sessionHydra{consent: consentRequestFor(u, false, true, nil)}

	status, body := doConsent(t, newSessionFlowApp(t, h, u), "GET", "/consent-flows/cf-1", "")
	if status != fiber.StatusOK || body["next"] != "redirect" {
		t.Fatalf("status %d body %v, want next=redirect", status, body)
	}
	got := h.acceptedConsent
	if got == nil || !got.Remember || got.RememberFor != int(autoConsentRememberedFor.Seconds()) {
		t.Errorf("consent accepted as %+v, want it remembered for %s — a silent request needs a remembered consent", got, autoConsentRememberedFor)
	}
}

// Arriving on an existing session says who the user is, not what they allowed
// this client.
func TestConsentFlow_ExistingSessionIsNoReasonToSkip(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	h := &sessionHydra{consent: consentRequestFor(u, false, false, map[string]any{"sso": true, "prompt": "none"})}

	status, body := doConsent(t, newSessionFlowApp(t, h, u), "GET", "/consent-flows/cf-1", "")
	if status != fiber.StatusOK || body["next"] != "form" {
		t.Fatalf("status %d body %v, want the question to be asked", status, body)
	}
	if h.acceptedConsent != nil {
		t.Error("consent was given on the user's behalf")
	}
}

// An answer the user asked to be remembered is kept until it is revoked; how
// long is not the screen's to say.
func TestConsentFlow_RememberedAnswerIsKeptUntilRevoked(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	for _, tc := range []struct {
		body     string
		remember bool
	}{
		{`{"grant_scope":["openid"],"remember":true,"remember_for":60}`, true},
		{`{"grant_scope":["openid"]}`, false},
	} {
		h := &sessionHydra{consent: consentRequestFor(u, false, false, nil)}
		status, body := doConsent(t, newSessionFlowApp(t, h, u), "POST", "/consent-flows/cf-1/accept", tc.body)
		if status != fiber.StatusOK || body["next"] != "redirect" {
			t.Fatalf("%s: status %d body %v", tc.body, status, body)
		}
		got := h.acceptedConsent
		if got == nil || got.Remember != tc.remember || got.RememberFor != 0 {
			t.Errorf("%s: accepted as %+v, want remember=%v with no end", tc.body, got, tc.remember)
		}
	}
}

// The same decisions, taken where the authorization server sends the browser
// first: a flow that is settled there never opens a screen.
func TestFlowSettler_SettlesWhatNeedsNoScreen(t *testing.T) {
	tenantID := uuid.New()
	u := &user.User{ID: uuid.New(), TenantID: tenantID, Email: "user@example.com", Active: true}
	own := &client.Client{Active: true, ID: uuid.New(), TenantID: tenantID, ClientID: testClientID}
	foreign := &client.Client{Active: true, ID: uuid.New(), TenantID: uuid.New(), ClientID: testClientID}
	session := func(requestURL string) hydra.LoginRequest {
		return hydra.LoginRequest{
			Challenge: "flow-1", Skip: true, SessionID: testSessionID, Subject: u.ID.String(), RequestURL: requestURL,
			Client: &hydra.OAuth2Client{ClientID: testClientID},
		}
	}
	silent := "https://issuer.example/oauth2/auth?prompt=none"
	unknown := func(requestURL string) hydra.LoginRequest {
		request := session(requestURL)
		request.SessionID = "a session nothing is known of"
		return request
	}

	settle := func(h *sessionHydra, c *client.Client, method string) (string, bool) {
		handler := NewAuthHandler(newFakeUserService(u), newFakeClientService(c), fakeClaimsService{}, &fakeMFAService{}, h.client(t), zap.NewNop(), nil, newTestRedisClient(t), allowedSignInMethods{}, SignInPolicy{})
		signedInJustNow(handler, u)
		entry := NewFlowEntryHandler(testFrontendURL, handler)
		app := fiber.New()
		app.Get("/login", entry.Login)
		app.Get("/consent", entry.Consent)
		resp := get(t, app, method, "")
		if resp.StatusCode != fiber.StatusFound {
			t.Fatalf("%s: status %d", method, resp.StatusCode)
		}
		location := resp.Header.Get("Location")
		return location, !strings.HasPrefix(location, testFrontendURL)
	}

	for _, tc := range []struct {
		name    string
		hydra   *sessionHydra
		client  *client.Client
		path    string
		settled bool
		want    string
	}{
		{"a session the client can use", &sessionHydra{login: session("")}, own, "/login?login_challenge=flow-1", true, "https://issuer.example/after-login"},
		{"no session: the user signs in", &sessionHydra{login: hydra.LoginRequest{Challenge: "flow-1", Client: &hydra.OAuth2Client{ClientID: testClientID}}}, own, "/login?login_challenge=flow-1", false, testFrontendURL + "/login?flow=flow-1"},
		{"another tenant's session: the request starts again to ask for a sign-in", &sessionHydra{login: session("https://issuer.example/oauth2/auth?client_id=x")}, foreign, "/login?login_challenge=flow-1", true, "https://issuer.example/oauth2/auth?client_id=x&prompt=login"},
		{"another tenant's session, no request to start again: the user signs in", &sessionHydra{login: session("")}, foreign, "/login?login_challenge=flow-1", false, testFrontendURL + "/login?flow=flow-1"},
		{"another tenant's session, asked without a prompt", &sessionHydra{login: session(silent)}, foreign, "/login?login_challenge=flow-1", true, "https://app.example/callback?error=login_required"},
		{"a session that is over: the request starts again to ask for a sign-in", &sessionHydra{login: unknown("https://issuer.example/oauth2/auth?client_id=x")}, own, "/login?login_challenge=flow-1", true, "https://issuer.example/oauth2/auth?client_id=x&prompt=login"},
		{"a session that is over, asked without a prompt", &sessionHydra{login: unknown(silent)}, own, "/login?login_challenge=flow-1", true, "https://app.example/callback?error=login_required"},
		{"a client registered to skip consent", &sessionHydra{consent: consentRequestFor(u, false, true, nil)}, own, "/consent?consent_challenge=cf-1", true, "https://issuer.example/after-consent"},
		{"a remembered consent", &sessionHydra{consent: consentRequestFor(u, true, false, nil)}, own, "/consent?consent_challenge=cf-1", true, "https://issuer.example/after-consent"},
		{"a consent to ask for", &sessionHydra{consent: consentRequestFor(u, false, false, nil)}, own, "/consent?consent_challenge=cf-1", false, testFrontendURL + "/consent?flow=cf-1"},
	} {
		location, settled := settle(tc.hydra, tc.client, tc.path)
		if settled != tc.settled || location != tc.want {
			t.Errorf("%s: went to %q (settled=%v), want %q (settled=%v)", tc.name, location, settled, tc.want, tc.settled)
		}
		if !tc.settled && (tc.hydra.acceptedLogin != nil || tc.hydra.rejectedLogin != nil || tc.hydra.acceptedConsent != nil) {
			t.Errorf("%s: the flow was settled behind a screen that is still to be shown", tc.name)
		}
	}
}
