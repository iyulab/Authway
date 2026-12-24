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

// TicketTokenType names a sign-in ticket as the subject_token of a token
// exchange: a program that operates an account gets an access token for it
// without a browser (dev-docs/agent-access.md).
const TicketTokenType = "urn:authway:params:oauth:token-type:sign-in-ticket"

// TicketStanding is a ticket that has not been used, with whom it signs in
// and where.
type TicketStanding struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	UserID   uuid.UUID
	ClientID string
	// Refuse is why it cannot be exchanged now, or "".
	Refuse string
}

// TicketAccounts reads and uses the sign-in tickets of accounts a program
// operates.
type TicketAccounts interface {
	// FindTicket returns the ticket without using it, ErrNotFound when it is
	// unknown, used, or past its end.
	FindTicket(ctx context.Context, ticket string) (*TicketStanding, error)
	// UseTicket uses the ticket up and returns what the account's access token
	// says, or why it is not to be issued.
	UseTicket(ctx context.Context, id uuid.UUID, userID uuid.UUID, clientID string, scopes []string) (claims map[string]any, refuse string)
}

// ExchangesTickets has the exchanger take sign-in tickets. The ticket is used
// up when the authorization server asks about the token (Judge), which is
// after it authenticated the client: a request with a wrong secret leaves the
// ticket as it was.
func (x *Exchanger) ExchangesTickets(t TicketAccounts) { x.tickets = t }

// OffersTickets reports whether sign-in tickets are exchanged.
func (x *Exchanger) OffersTickets() bool { return x != nil && x.tickets != nil }

// notForTickets are scopes a ticket never yields: there is no refresh token,
// and nobody who could delegate.
var notForTickets = []string{"offline_access", "offline", "delegation"}

// PrepareTicket checks the exchange of a sign-in ticket and builds the
// assertion grant request for it. A refusal of a ticket that exists comes with
// it, so the refusal can be recorded against its account.
func (x *Exchanger) PrepareTicket(ctx context.Context, form url.Values, clientID string) (*Exchanged, *TicketStanding, *OAuthError) {
	if t := form.Get("requested_token_type"); t != "" && t != AccessTokenType {
		return nil, nil, refuse(400, "invalid_request", "Only an access token can be requested.")
	}
	if form.Get("actor_token") != "" || form.Get("actor_token_type") != "" {
		return nil, nil, refuse(400, "invalid_request", "actor_token is not accepted; the client authenticates as itself.")
	}
	if clientID == "" {
		return nil, nil, refuse(401, "invalid_client", "The client must authenticate.")
	}
	const gone = "The sign-in ticket is not valid."
	t, err := x.tickets.FindTicket(ctx, form.Get("subject_token"))
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, nil, refuse(400, "invalid_grant", gone)
	case err != nil:
		return nil, nil, refuse(500, "server_error", "The sign-in ticket could not be read.")
	}
	if t.ClientID != clientID {
		return nil, t, refuse(400, "invalid_grant", gone)
	}
	if t.Refuse != "" {
		return nil, t, refuse(400, "invalid_grant", "The sign-in ticket cannot be exchanged: "+t.Refuse+".")
	}
	clientScopes, clientAudience, _, err := x.clients.ExchangeScopes(clientID)
	if err != nil {
		return nil, t, refuse(500, "server_error", "The client could not be read.")
	}
	scopes := []string{}
	for _, s := range clientScopes {
		if !slices.Contains(notForTickets, s) {
			scopes = append(scopes, s)
		}
	}
	if requested := strings.Fields(form.Get("scope")); len(requested) > 0 {
		for _, s := range requested {
			if !slices.Contains(scopes, s) {
				return nil, t, refuse(400, "invalid_scope", fmt.Sprintf("%q is not a scope the client can be given for a ticket.", s))
			}
		}
		scopes = requested
	}
	// Naming none gives all the client is registered for, as a sign-in does.
	audiences := form["audience"]
	for _, a := range audiences {
		if !slices.Contains(clientAudience, a) {
			return nil, t, refuse(400, "invalid_target", fmt.Sprintf("%q is not an audience the client is registered for.", a))
		}
	}
	if len(audiences) == 0 {
		audiences = clientAudience
	}
	out, refused := x.assertionForm(t.UserID, clientID, clientScopes, scopes, audiences, form, map[string]any{
		"ticket_id": t.ID.String(),
		"scope":     strings.Join(scopes, " "),
	})
	if refused != nil {
		return nil, t, refused
	}
	return &Exchanged{Form: out}, t, nil
}

// judgeTicket uses the ticket an assertion names and answers with what the
// account's token says.
func (x *Exchanger) judgeTicket(ctx context.Context, claims map[string]any, clientID string) HookAnswer {
	if x.tickets == nil {
		return HookAnswer{Refuse: "sign-in tickets are not exchanged"}
	}
	id, err := uuid.Parse(fmt.Sprint(claims["ticket_id"]))
	if err != nil {
		return HookAnswer{Refuse: "the assertion names no ticket"}
	}
	userID, err := uuid.Parse(fmt.Sprint(claims["sub"]))
	if err != nil {
		return HookAnswer{Refuse: "the assertion names no account"}
	}
	scope, _ := claims["scope"].(string)
	said, why := x.tickets.UseTicket(ctx, id, userID, clientID, strings.Fields(scope))
	if why != "" {
		return HookAnswer{Refuse: why}
	}
	return HookAnswer{Claims: said}
}
