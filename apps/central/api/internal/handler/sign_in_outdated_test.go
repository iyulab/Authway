package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/user"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// A sign-in that passed its first factor and waits for another step was begun
// with a password that may since have been replaced, or in an account whose
// address has since been proved by someone else. It cannot be finished then.
func TestWaitingSignIn_EndsWhenTheCredentialsChange(t *testing.T) {
	const everySession = "every session ended"
	changes := map[string]func(*user.User){
		"nothing":           func(*user.User) {},
		everySession:        func(*user.User) {},
		"the password":      func(u *user.User) { u.PasswordHash = "replaced" },
		"the first proof":   func(u *user.User) { u.EmailVerified = true },
		"only the last use": func(u *user.User) { u.TOTPLastStep = new(int64) },
	}
	for what, change := range changes {
		ended := what == "the password" || what == "the first proof" || what == everySession
		t.Run(what, func(t *testing.T) {
			u := buildTestUser(t, "unused", true)
			u.EmailVerified = false
			engine := &sessionHydra{}
			h := NewAuthHandler(newFakeUserService(u), newFakeClientService(), fakeClaimsService{}, &fakeMFAService{enabled: true, validTOTPCode: "123456"}, engine.client(t), zap.NewNop(), nil, newTestRedisClient(t), allowedSignInMethods{}, SignInPolicy{})
			step, err := h.flows.afterFirstFactor("flow-1", u, byPassword, false)
			if err != nil {
				t.Fatal(err)
			}
			standing, err := h.authentications.Standing(u)
			if err != nil {
				t.Fatal(err)
			}
			waiting, err := h.flows.park(&pendingTerms{HydraChallenge: "flow-1", UserID: u.ID, Standing: standing}, nil)
			if err != nil {
				t.Fatal(err)
			}
			change(u)
			if what == everySession {
				if err := h.authentications.SessionsEnding(u.ID.String(), ""); err != nil {
					t.Fatal(err)
				}
			}

			parked, ok := h.flows.owing.Get(waiting.TermsChallenge, "flow-1")
			if gone, err := h.authentications.lapsed(parked.Standing, "", u); !ok || err != nil || gone != ended {
				t.Errorf("terms step: kept %v, outdated %v, want %v", ok, !ended, ended)
			}
			app := fiber.New()
			app.Post("/login-flows/:flow/terms", h.AcceptTerms)
			app.Post("/login-flows/:flow/mfa", h.VerifyMFALogin)
			post := func(path, body string) int {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				resp, err := app.Test(req, -1)
				if err != nil {
					t.Fatal(err)
				}
				return resp.StatusCode
			}
			if ended {
				if status := post("/login-flows/flow-1/terms", `{"terms_challenge":"`+waiting.TermsChallenge+`"}`); status != http.StatusBadRequest {
					t.Errorf("terms step answered %d, want 400", status)
				}
			}
			status := post("/login-flows/flow-1/mfa", `{"mfa_challenge":"`+step.MFAChallenge+`","code":"123456"}`)
			if (status == http.StatusBadRequest) != ended || (engine.acceptedLogin == nil) != ended {
				t.Errorf("second factor answered %d, accepted %v", status, engine.acceptedLogin != nil)
			}
		})
	}
}

// The password was checked, and replaced before the flow was accepted.
func TestAccept_RefusesAPasswordReplacedMeanwhile(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	engine := &sessionHydra{}
	flows := newSignIn(engine.client(t), newFakeUserService(u), zap.NewNop(), newTestRedisClient(t), SignInPolicy{})
	checked := *u
	u.PasswordHash = "replaced"
	if _, _, err := flows.accept("flow-1", &checked, byPassword, false, ""); !errors.Is(err, hydra.ErrFlowExpired) || engine.acceptedLogin != nil {
		t.Errorf("err %v, accepted %v", err, engine.acceptedLogin != nil)
	}
}

// So were the sessions: what the sign-in began with decides, not what is so when
// it is accepted.
func TestAccept_RefusesASignInBegunBeforeTheSessionsEnded(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	engine := &sessionHydra{}
	flows := newSignIn(engine.client(t), newFakeUserService(u), zap.NewNop(), newTestRedisClient(t), SignInPolicy{})
	standing, err := flows.authentications.Standing(u)
	if err != nil {
		t.Fatal(err)
	}
	if err := flows.authentications.SessionsEnding(u.ID.String(), ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := flows.accept("flow-1", u, byPassword, false, standing); !errors.Is(err, hydra.ErrFlowExpired) || engine.acceptedLogin != nil {
		t.Errorf("err %v, accepted %v", err, engine.acceptedLogin != nil)
	}
}

// A session opened while the earlier ways in are being removed ends too.
func TestHandOver_EndsSessionsBeforeAndAfter(t *testing.T) {
	log := &eventLog{}
	hc := revokingHydra(t, log, http.StatusNoContent)
	if err := handOver(hc, zap.NewNop(), uuid.New(), func(uuid.UUID) error { log.add("claim"); return nil }); err != nil {
		t.Fatal(err)
	}
	at := slices.Index(log.events, "claim")
	if at < 1 || at == len(log.events)-1 {
		t.Errorf("calls were %v, want the claim between two revocations", log.events)
	}
}

// The authorization server opens a session when the browser follows the answer
// to a sign-in, which may be after the account's sessions were ended. What the
// sign-in rested on is asked again at the consent, at a reuse of the session
// and when the code is exchanged.
func TestOutdatedSignIn_IsRefusedAtTheStepsThatFollow(t *testing.T) {
	const requestURL = "https://issuer.example/oauth2/auth?client_id=" + testClientID
	for what, change := range map[string]func(*user.User){
		"nothing":          func(*user.User) {},
		"the password":     func(u *user.User) { u.PasswordHash = "replaced" },
		"the first proof":  func(u *user.User) { u.EmailVerified = true },
		"it was suspended": func(u *user.User) { u.Active = false },
		"sessions ended":   func(*user.User) {},
		"others ended":     func(*user.User) {},
		"it ended":         func(*user.User) {},
		"another ended":    func(*user.User) {},
	} {
		t.Run(what, func(t *testing.T) {
			u := buildTestUser(t, "unused", false)
			u.EmailVerified = false
			cl := &client.Client{Active: true, ID: uuid.New(), TenantID: u.TenantID, ClientID: testClientID}
			consent := consentRequestFor(u, false, true, nil)
			consent.LoginSessionID, consent.RequestURL = "session-1", requestURL
			engine := &sessionHydra{consent: consent, login: hydra.LoginRequest{
				Challenge: "flow-1", SessionID: "session-1", Client: &hydra.OAuth2Client{ClientID: testClientID},
			}}
			store := newTestRedisClient(t)
			h := NewAuthHandler(newFakeUserService(u), newFakeClientService(cl), fakeClaimsService{}, &fakeMFAService{}, engine.client(t), zap.NewNop(), nil, store, allowedSignInMethods{}, SignInPolicy{})
			standing, err := h.authentications.Standing(u)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.flows.accept("flow-1", u, byPassword, false, standing); err != nil {
				t.Fatal(err)
			}
			// Someone else signing in on the same browser does not clear it.
			other := &user.User{ID: uuid.New(), PasswordHash: "theirs"}
			if err := h.authentications.RecordCredentials("session-1", other, Authentication{}); err != nil {
				t.Fatal(err)
			}
			change(u)
			ended := what != "nothing" && what != "others ended" && what != "another ended"
			if one, ends := map[string]string{"it ended": "session-1", "another ended": "session-2"}[what]; ends {
				if err := h.authentications.SessionEnding(one, ""); err != nil {
					t.Fatal(err)
				}
			}
			spared := map[string]string{"sessions ended": "", "others ended": "session-1"}
			if keep, ends := spared[what]; ends {
				if err := h.authentications.SessionsEnding(u.ID.String(), keep); err != nil {
					t.Fatal(err)
				}
			}

			app := fiber.New()
			app.Get("/login-flows/:flow", h.GetLoginFlow)
			app.Get("/consent-flows/:flow", h.GetConsentFlow)
			hook := NewTokenHook([]string{"hook-key"}, nil, nil, zap.NewNop()).RefusesOutdatedSignIns(newFakeUserService(u), store)
			app.Post("/token-hook", hook.Hook)

			if _, body := getJSON(t, app, "/consent-flows/cf-1"); (engine.acceptedConsent == nil) != ended || (body["redirect_to"] == requestURL+"&prompt=login") != ended {
				t.Errorf("consent: accepted %v, answered %v", engine.acceptedConsent != nil, body)
			}
			exchange := func(grant string) int {
				body := `{"session":{"id_token":{"subject":"` + u.ID.String() + `"},"extra":{"sid":"session-1"}},"request":{"client_id":"c","grant_types":["` + grant + `"]}}`
				req := httptest.NewRequest(http.MethodPost, "/token-hook", strings.NewReader(body))
				req.Header.Set(TokenHookHeader, "hook-key")
				resp, err := app.Test(req, -1)
				if err != nil {
					t.Fatal(err)
				}
				return resp.StatusCode
			}
			if status := exchange("authorization_code"); (status == http.StatusForbidden) != ended {
				t.Errorf("exchanging the code answered %d", status)
			}
			// A token that was to end with the session and was missed.
			missed := what == "sessions ended" || what == "it ended"
			if status := exchange("refresh_token"); status != map[bool]int{true: http.StatusForbidden, false: http.StatusNoContent}[missed] {
				t.Errorf("refreshing answered %d", status)
			}
			if what == "it was suspended" {
				return // the reuse of a session refuses a suspended account by itself
			}
			engine.acceptedLogin = nil
			engine.login = hydra.LoginRequest{
				Challenge: "flow-2", Skip: true, Subject: u.ID.String(), SessionID: "session-1", RequestURL: requestURL,
				Client: &hydra.OAuth2Client{ClientID: testClientID},
			}
			if _, body := getJSON(t, app, "/login-flows/flow-2"); (engine.acceptedLogin == nil) != ended {
				t.Errorf("reusing the session: accepted %v, answered %v", engine.acceptedLogin != nil, body)
			}
		})
	}
}

// The offer made to one sign-in is not taken up once the account changed hands.
func TestPasskeyOffer_EndsWhenTheCredentialsChange(t *testing.T) {
	u := buildTestUser(t, "unused", false)
	store := newTestRedisClient(t)
	offers, authentications := NewPasskeyOfferStore(store), NewAuthenticationStore(store)
	standing, err := authentications.Standing(u)
	if err != nil {
		t.Fatal(err)
	}
	ended := func(standing string) bool {
		gone, err := authentications.lapsed(standing, "", u)
		return err != nil || gone
	}
	made := passkeyOffer{Flow: "flow-1", UserID: u.ID, TenantID: u.TenantID, Host: "login.example.com", Standing: standing}
	if err := offers.put(t.Context(), "offer", made); err != nil {
		t.Fatal(err)
	}
	kept, ok := offers.read(t.Context(), "offer", "flow-1", false)
	if !ok || ended(kept.Standing) {
		t.Fatalf("kept %v, outdated before anything changed", ok)
	}
	u.PasswordHash = "replaced"
	if !ended(kept.Standing) {
		t.Error("the offer outlived the password it was made with")
	}
}
