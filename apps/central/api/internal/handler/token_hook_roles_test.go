package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/approle"
)

type registeredIn struct{ tenant uuid.UUID }

func (r registeredIn) Registration(string) (string, []string, error) {
	return r.tenant.String(), nil, nil
}

// tellingRoles tells the same to everyone, or fails, and keeps what it was
// asked.
type tellingRoles struct {
	told     approle.Told
	err      error
	tenant   uuid.UUID
	audience []string
	asked    int
}

func (r *tellingRoles) Tell(_ context.Context, tenantID, _ uuid.UUID, _ string, audience []string) (approle.Told, error) {
	r.tenant, r.audience = tenantID, audience
	r.asked++
	return r.told, r.err
}

func askHook(t *testing.T, roles RoleTeller, body string) (int, string) {
	t.Helper()
	tenant := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	app := fiber.New()
	app.Post("/hook", NewTokenHook([]string{"k"}, nil, registeredIn{tenant}, zap.NewNop()).TellsRoles(roles).Hook)
	req := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(body))
	req.Header.Set(TokenHookHeader, "k")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(answer)
}

// refreshCall is a refresh as the authorization server puts it: the session
// holds what the tokens before said.
const refreshCall = `{"session":{
  "extra":{"tenant_id":"11111111-1111-4111-8111-111111111111","sid":"s-1","roles":["admin"],"big":12345678901234567890},
  "id_token":{"subject":"22222222-2222-4222-8222-222222222222","id_token_claims":{"ext":{"sid":"s-1","delegation_grant":"h","roles":["admin"]}}}},
 "request":{"client_id":"shop","grant_types":["refresh_token"],"granted_scopes":["openid","roles"],"granted_audience":["https://shop.example"]}}`

func TestARefreshedTokenSaysTheRolesOfNowAndKeepsTheRest(t *testing.T) {
	roles := &tellingRoles{told: approle.Told{Roles: []string{"viewer"}, InAccessToken: true}}
	status, body := askHook(t, roles, refreshCall)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if roles.tenant.String() != "11111111-1111-4111-8111-111111111111" || len(roles.audience) != 1 {
		t.Errorf("asked for tenant %s, audience %v", roles.tenant, roles.audience)
	}
	want := `{"session":{"access_token":{"big":12345678901234567890,"roles":["viewer"],"sid":"s-1","tenant_id":"11111111-1111-4111-8111-111111111111"},"id_token":{"delegation_grant":"h","roles":["viewer"],"sid":"s-1"}}}`
	if body != want {
		t.Errorf("answered\n%s\nwant\n%s", body, want)
	}
}

func TestATokenNeverRepeatsRolesFromBefore(t *testing.T) {
	said := func(body string) (access, id map[string]any) {
		var a struct {
			Session struct {
				Access map[string]any `json:"access_token"`
				ID     map[string]any `json:"id_token"`
			} `json:"session"`
		}
		if err := json.Unmarshal([]byte(body), &a); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		return a.Session.Access, a.Session.ID
	}
	// For another application's resource server: the ID token alone says them.
	_, body := askHook(t, &tellingRoles{told: approle.Told{Roles: []string{}}}, refreshCall)
	access, id := said(body)
	if _, has := access["roles"]; has || id["roles"] == nil {
		t.Errorf("access token says %v, ID token %v", access["roles"], id["roles"])
	}
	// The client left its application: nothing is said any more.
	_, body = askHook(t, &tellingRoles{}, refreshCall)
	if access, id = said(body); access["roles"] != nil || id["roles"] != nil || id["sid"] != "s-1" {
		t.Errorf("access token %v, ID token %v", access, id)
	}
	// Unreadable: no token, and not a refusal the client would sign out over.
	if status, body := askHook(t, &tellingRoles{err: errors.New("down")}, refreshCall); status != 500 {
		t.Errorf("status %d: %s", status, body)
	}
}

// The authorization server names neither scopes nor audience when a code is
// exchanged: what the consent put into the session says which token says roles.
func TestTheFirstTokensSayTheRolesOfNowWhereTheConsentSaidSo(t *testing.T) {
	codeCall := strings.NewReplacer(`["refresh_token"]`, `["authorization_code"]`, `["openid","roles"]`, `[]`, `["https://shop.example"]`, `[]`).Replace(refreshCall)
	roles := &tellingRoles{told: approle.Told{Roles: []string{"viewer"}, InAccessToken: true}}
	if status, body := askHook(t, roles, codeCall); status != 200 || strings.Count(body, `"roles":["viewer"]`) != 2 {
		t.Errorf("status %d: %s", status, body)
	}
	idOnly := strings.Replace(codeCall, `"sid":"s-1","roles":["admin"],`, `"sid":"s-1",`, 1)
	if status, body := askHook(t, roles, idOnly); status != 200 || strings.Count(body, `"roles"`) != 1 {
		t.Errorf("for the ID token alone: status %d: %s", status, body)
	}
	neither := strings.Replace(idOnly, `,"roles":["admin"]`, ``, 1)
	if status, body := askHook(t, roles, neither); status != 204 {
		t.Errorf("without roles: status %d: %s", status, body)
	}
}

func TestATokenWithoutTheScopeIsLeftAsItIs(t *testing.T) {
	roles := &tellingRoles{told: approle.Told{Roles: []string{"admin"}, InAccessToken: true}}
	without := strings.Replace(refreshCall, `"openid","roles"`, `"openid"`, 1)
	if status, body := askHook(t, roles, strings.ReplaceAll(without, `,"roles":["admin"]`, ``)); status != 204 || roles.asked != 0 {
		t.Errorf("status %d %s, asked %d times", status, body, roles.asked)
	}
	// A claim of that name a backend stored before it was Authway's own.
	if status, body := askHook(t, roles, without); status != 200 || strings.Contains(body, `"roles"`) || !strings.Contains(body, `"big":12345678901234567890`) || roles.asked != 0 {
		t.Errorf("a stored claim: status %d %s, asked %d times", status, body, roles.asked)
	}
}
