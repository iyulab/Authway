package delegation

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// HeldToken is a person's access token that the client presenting it may
// exchange.
type HeldToken struct {
	UserID   uuid.UUID
	TenantID uuid.UUID
	// IssuedTo is the client the person signed in to, and SessionID the sign-in,
	// "" when the token names none.
	IssuedTo  string
	SessionID string
	Audience  []string
	Scopes    []string
}

// AccessTokens reads the access tokens a client presents for an exchange
// (dev-docs/token-exchange.md).
type AccessTokens interface {
	// MayExchange reports whether the client was let exchange people's access
	// tokens.
	MayExchange(clientID string) (bool, error)
	// FindAccessToken returns whose token it is. ErrNotFound when it is not a
	// person's, ended, or is not for a resource server the client is: whoever
	// picks up a token exchanges nothing with it.
	FindAccessToken(ctx context.Context, token, clientID string) (*HeldToken, error)
	// Standing answers, when the token is about to be issued, which tenant it
	// is of, or why it is not to be issued.
	Standing(ctx context.Context, t HeldToken, clientID string) (tenantID uuid.UUID, refuse string, err error)
}

// ExchangesAccessTokens has the exchanger take the access tokens of people who
// are using a client, for other resource servers.
func (x *Exchanger) ExchangesAccessTokens(t AccessTokens) { x.accessTokens = t }

// OffersAccessTokens reports whether people's access tokens are exchanged.
func (x *Exchanger) OffersAccessTokens() bool {
	return x != nil && x.accessTokens != nil && x.verifier != nil
}

// notPassedOn are scopes an exchanged token never has: there is no refresh
// token, and the person delegated nothing to whoever reads it.
var notPassedOn = []string{"offline_access", "offline", "delegation"}

// PrepareAccessToken checks the exchange of a person's access token and builds
// the assertion grant request for it. A refusal of a token the client may
// exchange comes with it, so the refusal can be recorded. The client is verified
// before anything is said of the token: what is answered would tell whoever
// found one whether it still works.
func (x *Exchanger) PrepareAccessToken(ctx context.Context, form url.Values, authorization string) (*Exchanged, *HeldToken, *OAuthError) {
	if t := form.Get("requested_token_type"); t != "" && t != AccessTokenType {
		return nil, nil, refuse(400, "invalid_request", "Only an access token can be requested.")
	}
	if form.Get("actor_token") != "" || form.Get("actor_token_type") != "" {
		return nil, nil, refuse(400, "invalid_request", "actor_token is not accepted; the client authenticates as itself.")
	}
	clientID, _, ok := x.verifier.VerifyClient(ctx, authorization, form)
	if !ok {
		return nil, nil, refuse(401, "invalid_client", clientAuthHint)
	}
	may, err := x.accessTokens.MayExchange(clientID)
	switch {
	case err != nil:
		return nil, nil, refuse(500, "server_error", "The client could not be read.")
	case !may:
		return nil, nil, refuse(400, "unauthorized_client", "The client is not registered to exchange people's access tokens (exchanges_tokens_for).")
	}
	t, err := x.accessTokens.FindAccessToken(ctx, form.Get("subject_token"), clientID)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, nil, refuse(400, "invalid_grant", "The access token is not a person's, has ended, or is not for a resource server this client is.")
	case err != nil:
		return nil, nil, refuse(500, "server_error", "The access token could not be read.")
	}
	clientScopes, clientAudience, _, err := x.clients.ExchangeScopes(clientID)
	if err != nil {
		return nil, t, refuse(500, "server_error", "The client could not be read.")
	}
	// One resource server for one token: whoever reads a token for two could
	// call the other with it.
	audiences := slices.DeleteFunc(slices.Clone(form["audience"]), func(a string) bool { return a == "" })
	if len(audiences) != 1 {
		return nil, t, refuse(400, "invalid_request", "audience must name the one resource server the token is for.")
	}
	if !slices.Contains(clientAudience, audiences[0]) {
		return nil, t, refuse(400, "invalid_target", fmt.Sprintf("%q is not an audience the client is registered for.", audiences[0]))
	}
	scopes := slices.DeleteFunc(intersect(t.Scopes, clientScopes), func(s string) bool { return slices.Contains(notPassedOn, s) })
	if requested := strings.Fields(form.Get("scope")); len(requested) > 0 {
		for _, s := range requested {
			if !slices.Contains(scopes, s) {
				return nil, t, refuse(400, "invalid_scope", fmt.Sprintf("%q is not a scope of both the access token and the client.", s))
			}
		}
		scopes = requested
	}
	if len(scopes) == 0 {
		return nil, t, refuse(400, "invalid_scope", "The access token and the client have no scope in common.")
	}
	out, refused := x.assertionForm(t.UserID, clientID, clientScopes, scopes, audiences, form, map[string]any{"exchanged_from": t.IssuedTo, "exchanged_session": t.SessionID, "exchanged_audience": t.Audience})
	if refused != nil {
		return nil, t, refused
	}
	return &Exchanged{Form: out}, t, nil
}

// judgeAccessToken answers for a token exchanged for a person's: who it is
// about, and the client as the actor. It says nothing of how or when the
// person signed in, and none of their roles: the one who calls is the client.
func (x *Exchanger) judgeAccessToken(ctx context.Context, claims map[string]any, clientID string) HookAnswer {
	if x.accessTokens == nil {
		return HookAnswer{Refuse: "access tokens are not exchanged"}
	}
	userID, err := uuid.Parse(fmt.Sprint(claims["sub"]))
	if err != nil {
		return HookAnswer{Refuse: "the assertion names no account"}
	}
	from, _ := claims["exchanged_from"].(string)
	session, _ := claims["exchanged_session"].(string)
	audience := []string{}
	if named, ok := claims["exchanged_audience"].([]any); ok {
		for _, a := range named {
			audience = append(audience, fmt.Sprint(a))
		}
	}
	tenantID, why, err := x.accessTokens.Standing(ctx, HeldToken{UserID: userID, IssuedTo: from, SessionID: session, Audience: audience}, clientID)
	if err != nil {
		return HookAnswer{Err: err}
	}
	if why != "" {
		return HookAnswer{Refuse: why}
	}
	return HookAnswer{Claims: map[string]any{
		"act":       map[string]any{"sub": clientID},
		"tenant_id": tenantID.String(),
	}}
}
