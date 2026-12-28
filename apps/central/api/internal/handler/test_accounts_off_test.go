package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/user"
)

// Where test accounts are off, one that is there from when they were on gets
// no token by any grant, and a failure to tell is not a refusal.
func TestTokenHook_IssuesNothingForATestAccountWhereTheyAreOff(t *testing.T) {
	test, person, unknown := uuid.New(), uuid.New(), uuid.New()
	has := func(_ context.Context, id uuid.UUID) (bool, error) {
		if id == unknown {
			return false, errors.New("the database is away")
		}
		return id == test, nil
	}
	app := fiber.New()
	app.Post("/token-hook", NewTokenHook([]string{"hook-key"}, nil, nil, zap.NewNop()).RefusesAccounts(AccountStanding{IsTestAccount: has}).Hook)
	for _, tc := range []struct {
		subject uuid.UUID
		grant   string
		want    int
	}{
		{test, "authorization_code", http.StatusForbidden},
		{test, "refresh_token", http.StatusForbidden},
		{person, "refresh_token", http.StatusNoContent},
		{unknown, "refresh_token", http.StatusInternalServerError},
	} {
		req := httptest.NewRequest(http.MethodPost, "/token-hook", strings.NewReader(
			`{"session":{"id_token":{"subject":"`+tc.subject.String()+`"}},"request":{"client_id":"c","grant_types":["`+tc.grant+`"]}}`))
		req.Header.Set(TokenHookHeader, "hook-key")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.want {
			t.Errorf("%s: answered %d, want %d", tc.grant, resp.StatusCode, tc.want)
		}
	}
}

// Also one that chose while they were on, and still owes a step.
func TestSignIn_AdmitsATestAccountOnlyWhereTheyAreOn(t *testing.T) {
	u := &user.User{Active: true, Kind: user.KindTest}
	if err := (&signIn{}).admits(u, byChoice); !errors.Is(err, errNotThisWay) {
		t.Errorf("off: %v, want %v", err, errNotThisWay)
	}
	if err := (&signIn{testAccounts: true}).admits(u, byChoice); err != nil {
		t.Errorf("on: %v", err)
	}
}
