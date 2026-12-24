package handler

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/terms"
	"authway/apps/central/api/pkg/user"
)

// oneOwed is a ledger whose users owe one document.
type oneOwed struct{ accepted int }

func (l *oneOwed) Owed(context.Context, uuid.UUID, uuid.UUID) ([]terms.Document, error) {
	return []terms.Document{{Kind: "terms", Version: "1", URL: "https://app.example/terms"}}, nil
}

func (l *oneOwed) Accept(context.Context, uuid.UUID, uuid.UUID, []terms.KindVersion, string) error {
	l.accepted++
	return nil
}

// What a sign-in was parked with is what it goes on with.
func TestTermsChallengeStore_KeepsTheWholeSignIn(t *testing.T) {
	parked := &pendingTerms{
		HydraChallenge: "flow-1", UserID: uuid.New(), Audit: "password", AMR: []string{"pwd", "otp"}, Provider: "google",
		KeepSignedIn: true, Reused: true, SessionID: testSessionID, Credentials: "state",
	}
	for i, v := 0, reflect.ValueOf(*parked); i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Fatalf("%s is not set: this test would not notice it being lost", v.Type().Field(i).Name)
		}
	}
	store := NewTermsChallengeStore(newTestRedisClient(t))
	if err := store.Set("challenge", parked); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.Get("challenge", "flow-1"); !ok || !reflect.DeepEqual(got, parked) {
		t.Errorf("parked %+v, got back %+v", parked, got)
	}
}

// A session that ends while its user reads the documents signs no one in.
func TestAcceptTerms_ASessionThatEndedMeanwhile(t *testing.T) {
	for _, ended := range []bool{false, true} {
		tenantID := uuid.New()
		u := &user.User{ID: uuid.New(), TenantID: tenantID, Email: "user@example.com", Active: true}
		c := &client.Client{Active: true, ID: uuid.New(), TenantID: tenantID, ClientID: testClientID}
		h := &sessionHydra{login: hydra.LoginRequest{
			Challenge: "flow-1", Skip: true, SessionID: testSessionID, Subject: u.ID.String(),
			Client: &hydra.OAuth2Client{ClientID: testClientID},
		}}
		ledger := &oneOwed{}
		handler := NewAuthHandler(newFakeUserService(u), newFakeClientService(c), fakeClaimsService{}, &fakeMFAService{}, h.client(t), zap.NewNop(), nil, newTestRedisClient(t), allowedSignInMethods{}, SignInPolicy{Terms: ledger})
		signedInJustNow(handler, u)
		app := fiber.New()
		app.Get("/login-flows/:flow", handler.GetLoginFlow)
		app.Post("/login-flows/:flow/terms", handler.AcceptTerms)

		_, step := getJSON(t, app, "/login-flows/flow-1")
		challenge, _ := step["terms_challenge"].(string)
		if step["next"] != nextTerms || challenge == "" {
			t.Fatalf("step = %v, want the terms", step)
		}
		if ended {
			handler.authentications.Record(testSessionID, u.ID.String(), Authentication{At: time.Now().Add(-time.Hour), Ends: time.Now().Add(-time.Second)})
		}
		status, body := doConsent(t, app, "POST", "/login-flows/flow-1/terms", `{"terms_challenge":"`+challenge+`","accepted":[{"kind":"terms","version":"1"}]}`)
		switch {
		case !ended && (status != fiber.StatusOK || h.acceptedLogin == nil):
			t.Errorf("a session that goes on: status %d body %v", status, body)
		case ended && (status != fiber.StatusBadRequest || body["code"] != "invalid_terms_challenge" || h.acceptedLogin != nil || ledger.accepted != 0):
			t.Errorf("a session that ended: status %d body %v, signed in %v, accepted %d", status, body, h.acceptedLogin != nil, ledger.accepted)
		}
	}
}
