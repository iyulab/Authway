package handler

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/delegation"
	"authway/apps/central/api/pkg/user"
)

// AccessTokenExchange answers what the token endpoint asks about a person's
// access token presented for another (delegation.AccessTokens).
type AccessTokenExchange struct {
	Tokens interface {
		IntrospectToken(token string) (*hydra.IntrospectResponse, error)
	}
	Clients  client.Service
	Users    user.Service
	Accounts AccountStanding
	// Sessions tells of sign-ins that ended while a token given in them was
	// missed; Registrations, which applications go on all the same.
	Sessions      *AuthenticationStore
	Registrations ClientRegistrations
}

var _ delegation.AccessTokens = (*AccessTokenExchange)(nil)

// MayExchange implements delegation.AccessTokens.
func (e *AccessTokenExchange) MayExchange(clientID string) (bool, error) {
	cl, err := e.Clients.GetByClientID(clientID)
	if errors.Is(err, client.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return e.exchanges(cl), nil
}

func (e *AccessTokenExchange) exchanges(cl *client.Client) bool {
	return len(cl.ExchangesTokensFor) > 0 && cl.MayActForUsers() && !cl.Public && !cl.System && e.Clients.InForce(cl)
}

// FindAccessToken implements delegation.AccessTokens.
func (e *AccessTokenExchange) FindAccessToken(ctx context.Context, token, clientID string) (*delegation.HeldToken, error) {
	if token == "" {
		return nil, delegation.ErrNotFound
	}
	said, err := e.Tokens.IntrospectToken(token)
	if err != nil {
		return nil, err
	}
	// A refresh token is active too. A token that has an actor was exchanged
	// already: one made from it would outlast the person's sign-in, again and
	// again.
	if _, acted := said.Ext["act"]; !said.Active || said.TokenUse != "access_token" || said.Subject == said.ClientID || acted {
		return nil, delegation.ErrNotFound
	}
	userID, err := uuid.Parse(said.Subject)
	if err != nil {
		return nil, delegation.ErrNotFound
	}
	cl, err := e.Clients.GetByClientID(clientID)
	if err != nil {
		return nil, err
	}
	session, _ := said.Ext[sessionClaim].(string)
	held := delegation.HeldToken{UserID: userID, TenantID: cl.TenantID, IssuedTo: said.ClientID, SessionID: session, Audience: said.Audience, Scopes: strings.Fields(said.Scope)}
	why, err := e.refusal(ctx, held, cl)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return nil, delegation.ErrNotFound
	}
	return &held, nil
}

// Standing implements delegation.AccessTokens.
func (e *AccessTokenExchange) Standing(ctx context.Context, t delegation.HeldToken, clientID string) (uuid.UUID, string, error) {
	cl, err := e.Clients.GetByClientID(clientID)
	if err != nil {
		return uuid.Nil, "", err
	}
	why, err := e.refusal(ctx, t, cl)
	return cl.TenantID, why, err
}

// refusal says why cl may not exchange a token of this person now, or "".
func (e *AccessTokenExchange) refusal(ctx context.Context, t delegation.HeldToken, cl *client.Client) (string, error) {
	if !e.exchanges(cl) {
		return "the client does not exchange people's access tokens", nil
	}
	if !slices.ContainsFunc(t.Audience, func(a string) bool { return slices.Contains(cl.ExchangesTokensFor, a) }) {
		return "the token is not for the client", nil
	}
	// Without the sign-in it was given in, nobody can tell that it ended.
	if t.SessionID == "" {
		return "the token names no sign-in", nil
	}
	from, err := e.Clients.GetByClientID(t.IssuedTo)
	if errors.Is(err, client.ErrNotFound) || (err == nil && (from.TenantID != cl.TenantID || !e.Clients.InForce(from))) {
		return "the client the token was issued to is not in force", nil
	}
	if err != nil {
		return "", err
	}
	u, err := e.Users.GetByID(t.UserID)
	var unknown *apierror.Public
	switch {
	case errors.As(err, &unknown):
		return "the account does not exist", nil
	case err != nil:
		return "", err
	case u.TenantID != cl.TenantID:
		return "the account is not one of the client's tenant", nil
	case !u.Active:
		return "the account is suspended", nil
	case u.IsAutomation():
		// The new token would not say so, and an API that refuses programs
		// would take it for a person's.
		return "the account is a program's", nil
	}
	if why, err := e.Accounts.Stopped(ctx, u.ID); err != nil || why != "" {
		return why, err
	}
	ended, err := e.Sessions.EndedFor(t.SessionID, u.ID.String(), func(asking string) (bool, error) {
		return stayingSignedIn(e.Registrations, asking)(t.IssuedTo)
	})
	if err != nil {
		return "", err
	}
	if ended {
		return "the person signed out", nil
	}
	return "", nil
}
