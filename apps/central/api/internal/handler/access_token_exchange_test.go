package handler

import (
	"context"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/delegation"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/user"
)

type exchangeUsers struct {
	user.Service
	users map[uuid.UUID]*user.User
	down  bool
}

func (u exchangeUsers) GetByID(id uuid.UUID) (*user.User, error) {
	if found, ok := u.users[id]; ok {
		return found, nil
	}
	if u.down {
		return nil, errors.New("the database does not answer")
	}
	return nil, apierror.NewPublic("user not found")
}

type exchangeTokens struct{ said hydra.IntrospectResponse }

func (t *exchangeTokens) IntrospectToken(string) (*hydra.IntrospectResponse, error) {
	said := t.said
	return &said, nil
}

// What an access token has to be for a service to exchange it, and that all of
// it is looked at again when the new one is about to be issued.
func TestAccessTokenExchange_TakesOnlyAPersonsTokenForTheService(t *testing.T) {
	const own = "https://a.example.com"
	type world struct {
		tokens   *exchangeTokens
		service  *client.Client
		from     *client.Client
		person   *user.User
		sessions *AuthenticationStore
	}
	for name, tc := range map[string]struct {
		change func(w *world)
		found  bool
		// stands is whether the token would still be issued when the change
		// came after the request was read.
		stands bool
	}{
		"a person's, for the service":       {func(*world) {}, true, true},
		"ended":                             {func(w *world) { w.tokens.said.Active = false }, false, true},
		"a refresh token":                   {func(w *world) { w.tokens.said.TokenUse = "refresh_token" }, false, true},
		"exchanged already":                 {func(w *world) { w.tokens.said.Ext["act"] = map[string]any{"sub": "x"} }, false, true},
		"a client's own":                    {func(w *world) { w.tokens.said.Subject = w.tokens.said.ClientID }, false, true},
		"for another API":                   {func(w *world) { w.tokens.said.Audience = []string{"https://b.example.com"} }, false, true},
		"for no API":                        {func(w *world) { w.tokens.said.Audience = nil }, false, true},
		"of another tenant":                 {func(w *world) { w.person.TenantID = uuid.New() }, false, false},
		"of somebody suspended":             {func(w *world) { w.person.Active = false }, false, false},
		"of a program":                      {func(w *world) { w.person.Kind = user.KindAutomation }, false, false},
		"from an application turned off":    {func(w *world) { w.from.Active = false }, false, false},
		"from another tenant's application": {func(w *world) { w.from.TenantID = uuid.New() }, false, false},
		// The token was missed when the session ended, and still works.
		"of a sign-in that ended": {func(w *world) {
			if err := w.sessions.SessionEnding("s-1", ""); err != nil {
				t.Fatal(err)
			}
		}, false, false},
		"that names no sign-in":           {func(w *world) { delete(w.tokens.said.Ext, "sid") }, false, true},
		"to a service that is not it now": {func(w *world) { w.service.ExchangesTokensFor = []string{"https://c.example.com"} }, false, false},
		"to a service no longer let":      {func(w *world) { w.service.ExchangesTokensFor = nil }, false, false},
		"to a service without the grant":  {func(w *world) { w.service.GrantTypes = []string{"client_credentials"} }, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			tenantID := uuid.New()
			w := &world{
				service:  &client.Client{TenantID: tenantID, ClientID: "service", Active: true, GrantTypes: []string{client.TokenExchangeGrant}, ExchangesTokensFor: []string{own}},
				from:     &client.Client{TenantID: tenantID, ClientID: "app", Active: true, Public: true},
				person:   &user.User{ID: uuid.New(), TenantID: tenantID, Active: true},
				sessions: NewAuthenticationStore(ephemeral.NewRedis(redis.NewClient(&redis.Options{Addr: mr.Addr()}))),
			}
			id := w.person.ID
			w.tokens = &exchangeTokens{hydra.IntrospectResponse{
				Active: true, TokenUse: "access_token", Subject: id.String(), ClientID: "app", Audience: []string{own}, Scope: "openid profile",
				Ext: map[string]any{"sid": "s-1"},
			}}
			e := &AccessTokenExchange{
				Tokens:   w.tokens,
				Clients:  &introspectingClients{clients: map[string]*client.Client{"service": w.service, "app": w.from}},
				Users:    exchangeUsers{users: map[uuid.UUID]*user.User{id: w.person}},
				Sessions: w.sessions,
			}
			before, err := e.FindAccessToken(context.Background(), "token", "service")
			if err != nil {
				t.Fatalf("unchanged, it was refused: %v", err)
			}
			tc.change(w)
			if _, err := e.FindAccessToken(context.Background(), "token", "service"); (err == nil) != tc.found || (err != nil && !errors.Is(err, delegation.ErrNotFound)) {
				t.Errorf("found: %v, want %v", err, tc.found)
			}
			if _, why, err := e.Standing(context.Background(), *before, "service"); err != nil || (why == "") != tc.stands {
				t.Errorf("when it is issued: %q %v, want it to stand: %v", why, err, tc.stands)
			}
			// Nobody is told that a sign-in ended because nothing could be read.
			e.Users = exchangeUsers{down: true}
			if _, why, err := e.Standing(context.Background(), *before, "service"); err == nil && why == "" || (tc.stands && err == nil) {
				t.Errorf("with the database down: %q %v", why, err)
			}
		})
	}
}

func TestOthersKept_LeavesTheReachOfAnExchangingClientToAdministrators(t *testing.T) {
	theirs := &client.Client{ExchangesTokensFor: []string{"https://a.example.com"}}
	for name, asked := range map[string]client.AgentUpdateClientRequest{
		"its scopes": {Scopes: []string{"openid"}},
		"its APIs":   {Audience: []string{"https://b.example.com"}},
	} {
		if othersKept(theirs, &asked) == nil {
			t.Errorf("an agent changed %s", name)
		}
	}
	if err := othersKept(theirs, &client.AgentUpdateClientRequest{Name: "x"}); err != nil {
		t.Errorf("its name: %v", err)
	}
}
