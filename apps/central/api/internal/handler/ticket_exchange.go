package handler

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/delegation"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/user"
)

// TicketExchange answers what the token endpoint asks about a sign-in ticket
// presented for an access token (delegation.TicketAccounts). Only accounts a
// program operates get one: a person's ticket opens a login screen and nothing
// else.
type TicketExchange struct {
	auth    *AuthHandler
	tickets *user.Tickets
	clients client.Service
	logger  *zap.Logger
}

// NewTicketExchange reads accounts, claims and groups the way auth does for a
// sign-in, so that the token says what a sign-in's token says.
func NewTicketExchange(auth *AuthHandler, tickets *user.Tickets, clients client.Service, logger *zap.Logger) *TicketExchange {
	return &TicketExchange{auth: auth, tickets: tickets, clients: clients, logger: logger}
}

// FindTicket implements delegation.TicketAccounts.
func (t *TicketExchange) FindTicket(_ context.Context, ticket string) (*delegation.TicketStanding, error) {
	found, err := t.tickets.Find(ticket)
	if errors.Is(err, user.ErrTicketNotValid) {
		return nil, delegation.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u, err := t.auth.userService.GetByID(found.UserID)
	if err != nil {
		return nil, delegation.ErrNotFound
	}
	return &delegation.TicketStanding{
		ID: found.ID, TenantID: u.TenantID, UserID: u.ID, ClientID: found.ClientID,
		Refuse: t.refusal(u, found.ClientID),
	}, nil
}

// refusal says why u may not be given a token at clientID, or "".
func (t *TicketExchange) refusal(u *user.User, clientID string) string {
	switch {
	case !u.IsAutomation():
		return "it is not for an account a program operates"
	case !u.Active:
		return "the account is suspended"
	case t.auth.automationAccounts == nil || !t.auth.automationAccounts(u.TenantID):
		return "the tenant does not allow accounts a program operates"
	}
	cl, err := t.clients.GetByClientID(clientID)
	if err != nil || cl.System || cl.TenantID != u.TenantID || !t.clients.InForce(cl) {
		return "the client is not in force"
	}
	return ""
}

// UseTicket implements delegation.TicketAccounts.
func (t *TicketExchange) UseTicket(ctx context.Context, id, userID uuid.UUID, clientID string, scopes []string) (map[string]any, string) {
	u, err := t.auth.userService.GetByID(userID)
	if err != nil {
		return nil, "the account cannot be read"
	}
	if why := t.refusal(u, clientID); why != "" {
		return nil, why
	}
	// Read before the ticket is used, so that a failure here leaves it.
	stored, err := t.auth.claimsService.List(ctx, u.ID, u.TenantID)
	if err != nil {
		t.logger.Error("Failed to read an account's claims for a ticket", zap.String("user_id", u.ID.String()), zap.Error(err))
		return nil, "the account's claims cannot be read"
	}
	said := issuedFor(u).AccessToken(stored)
	if t.auth.groupClaims != nil && slices.Contains(scopes, group.Scope) {
		groups, err := t.auth.groupClaims(ctx, u.TenantID, u.ID)
		if err != nil {
			t.logger.Error("Failed to read an account's groups for a ticket", zap.String("user_id", u.ID.String()), zap.Error(err))
			return nil, "the account's groups cannot be read"
		}
		maps.Copy(said, groups)
	}
	if err := t.tickets.Use(id, userID, clientID); err != nil {
		return nil, "the ticket is used or past its end"
	}
	return said, ""
}
