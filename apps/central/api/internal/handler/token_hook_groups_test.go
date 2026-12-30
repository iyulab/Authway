package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/sessiongrant"
	"authway/apps/central/api/pkg/user"
)

func askHookForGroups(t *testing.T, now map[string]any, failure error, body string) (status int, answer string, asked int) {
	t.Helper()
	tenant := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	app := fiber.New()
	app.Post("/hook", NewTokenHook([]string{"k"}, nil, registeredIn{tenant}, zap.NewNop()).TellsGroups(func(_ context.Context, tenantID, userID uuid.UUID) (map[string]any, error) {
		asked++
		if tenantID != tenant || userID.String() != "22222222-2222-4222-8222-222222222222" {
			t.Errorf("asked for %s in %s", userID, tenantID)
		}
		return now, failure
	}).Hook)
	req := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(body))
	req.Header.Set(TokenHookHeader, "k")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(got), asked
}

const groupsRefresh = `{"session":{
  "extra":{"sid":"s-1","groups":["old"],"big":12345678901234567890},
  "id_token":{"subject":"22222222-2222-4222-8222-222222222222","id_token_claims":{"ext":{"sid":"s-1","groups":["old"]}}}},
 "request":{"client_id":"shop","grant_types":["refresh_token"],"granted_scopes":["openid","groups"]}}`

func TestARefreshedTokenSaysTheGroupsOfNowAndKeepsTheRest(t *testing.T) {
	for name, c := range map[string]struct {
		now     map[string]any
		failure error
		says    string
	}{
		"other groups":     {now: map[string]any{"groups": []string{"new"}}, says: `"groups":["new"],`},
		"none any more":    {now: map[string]any{"groups": []string{}}, says: `"groups":[],`},
		"too many to list": {now: map[string]any{"groups_overage": true}, says: `"groups_overage":true,`},
		"cannot be read":   {failure: errors.New("down")},
	} {
		status, body, _ := askHookForGroups(t, c.now, c.failure, groupsRefresh)
		want := `{"session":{"access_token":{"big":12345678901234567890,` + c.says + `"sid":"s-1"},"id_token":{` + c.says + `"sid":"s-1"}}}`
		if status != 200 || body != want {
			t.Errorf("%s: status %d\n%s\nwant\n%s", name, status, body, want)
		}
	}
	// Back under the limit: the list, and no word of too many.
	_, body, _ := askHookForGroups(t, map[string]any{"groups": []string{"new"}}, nil, strings.ReplaceAll(groupsRefresh, `"groups":["old"]`, `"groups_overage":true`))
	if strings.Contains(body, "overage") || strings.Count(body, `"groups":["new"]`) != 2 {
		t.Errorf("under the limit again: %s", body)
	}
}

// The authorization server names no scopes when a code is exchanged: what the
// consent put into the session says whether they were asked for.
func TestTheFirstTokensSayTheGroupsOfNow(t *testing.T) {
	code := strings.NewReplacer(`"refresh_token"`, `"authorization_code"`, `["openid","groups"]`, `[]`).Replace(groupsRefresh)
	if status, body, _ := askHookForGroups(t, map[string]any{"groups": []string{"new"}}, nil, code); status != 200 || strings.Count(body, `"groups":["new"]`) != 2 {
		t.Errorf("status %d: %s", status, body)
	}
	unasked := strings.ReplaceAll(code, `,"groups":["old"]`, ``)
	if status, body, asked := askHookForGroups(t, nil, nil, unasked); status != 204 || asked != 0 {
		t.Errorf("not asked for: status %d %s, asked %d times", status, body, asked)
	}
}

func TestARefreshWithoutTheScopeSaysNothingOfGroups(t *testing.T) {
	without := strings.Replace(groupsRefresh, `"openid","groups"`, `"openid"`, 1)
	status, body, asked := askHookForGroups(t, nil, nil, without)
	if status != 200 || strings.Contains(body, `"groups"`) || !strings.Contains(body, `"big":12345678901234567890`) || asked != 0 {
		t.Errorf("status %d %s, asked %d times", status, body, asked)
	}
	if status, _, _ := askHookForGroups(t, nil, nil, strings.ReplaceAll(without, `,"groups":["old"]`, ``)); status != 204 {
		t.Errorf("nothing to take out: status %d", status)
	}
}

type recordedGrants struct {
	grants []sessiongrant.Grant
	err    error
}

func (r *recordedGrants) Record(_ context.Context, g sessiongrant.Grant) error {
	r.grants = append(r.grants, g)
	return r.err
}

// In which session a grant was made is written down as its tokens are issued,
// with when the last of them runs out; tokens nobody could end later are not
// issued.
func TestAGrantIsWrittenDownWithItsSession(t *testing.T) {
	store := newTestRedisClient(t)
	sessions := NewAuthenticationStore(store)
	if err := sessions.RecordBrowser("s-1", "b-1"); err != nil {
		t.Fatal(err)
	}
	person, access, refresh := uuid.New(), time.Now().Add(time.Hour).UTC().Truncate(time.Second), time.Now().Add(720*time.Hour).UTC().Truncate(time.Second)
	session := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	sessions.Record("s-1", person.String(), Authentication{At: time.Now(), Ends: session})
	ask := func(grants *recordedGrants, consent, scopes, extra, idExtra string) int {
		app := fiber.New()
		app.Post("/hook", NewTokenHook([]string{"k"}, nil, nil, zap.NewNop()).RefusesOutdatedSignIns(newFakeUserService(&user.User{ID: person, Active: true}), store).RecordsGrants(grants).Hook)
		req := httptest.NewRequest("POST", "/hook", strings.NewReader(`{"session":{"id_token":{"subject":"`+person.String()+`",
			"expires_at":{"access_token":"`+access.Format(time.RFC3339)+`","refresh_token":"`+refresh.Format(time.RFC3339)+`"},
			"id_token_claims":{"ext":`+idExtra+`}},"extra":`+extra+`,"consent_challenge":"`+consent+`"},
			"request":{"client_id":"app","requested_scopes":`+scopes+`,"granted_scopes":[],"grant_types":["authorization_code"]}}`))
		req.Header.Set(TokenHookHeader, "k")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	for name, tc := range map[string]struct {
		consent, scopes, extra, idExtra string
		ends                            time.Time
	}{
		"with a refresh token":         {"c-1", `["openid","offline_access"]`, `{"sid":"s-1"}`, `{}`, refresh},
		"without one":                  {"c-1", `["openid"]`, `{"sid":"s-1"}`, `{}`, session},
		"named in the ID token alone":  {"c-1", `["openid"]`, `{}`, `{"sid":"s-1"}`, session},
		"under no consent":             {"", `["openid"]`, `{"sid":"s-1"}`, `{}`, time.Time{}},
		"in no session of the browser": {"c-1", `["openid"]`, `{}`, `{}`, time.Time{}},
	} {
		grants := &recordedGrants{}
		if status := ask(grants, tc.consent, tc.scopes, tc.extra, tc.idExtra); status != 204 {
			t.Errorf("%s: status %d", name, status)
		}
		if tc.ends.IsZero() {
			if len(grants.grants) != 0 {
				t.Errorf("%s: wrote down %v", name, grants.grants)
			}
			continue
		}
		want := sessiongrant.Grant{ConsentID: "c-1", SessionID: "s-1", BrowserID: "b-1", UserID: person, ClientID: "app", EndsAt: tc.ends}
		if len(grants.grants) != 1 || !grants.grants[0].EndsAt.Equal(want.EndsAt) || grants.grants[0].SessionID != want.SessionID || grants.grants[0].BrowserID != want.BrowserID || grants.grants[0].ConsentID != want.ConsentID || grants.grants[0].UserID != want.UserID || grants.grants[0].ClientID != want.ClientID {
			t.Errorf("%s: wrote down %v, want %v", name, grants.grants, want)
		}
	}
	if status := ask(&recordedGrants{err: errors.New("unreachable")}, "c-1", `["openid"]`, `{"sid":"s-1"}`, `{}`); status != 500 {
		t.Errorf("not written down: status %d, want 500", status)
	}
}

// A program that acts for a person is not told the person's groups.
func TestAnAssertionGrantDoesNotReadGroups(t *testing.T) {
	call := strings.Replace(groupsRefresh, `"refresh_token"`, `"urn:ietf:params:oauth:grant-type:jwt-bearer"`, 1)
	if _, body, asked := askHookForGroups(t, map[string]any{"groups": []string{"new"}}, nil, call); asked != 0 || strings.Contains(body, "groups") {
		t.Errorf("asked %d times, answered %s", asked, body)
	}
}
