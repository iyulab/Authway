package handler

import (
	"errors"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/console"
	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/user"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// ConsoleInvitationHandler invites people to administer: one call from an
// address to somebody who signs in to the console with a role.
type ConsoleInvitationHandler struct {
	clients     client.Service
	console     *console.Service
	users       user.Service
	memberships *console.Handler
	invitations *invitation.Handler
	consoleURLs []string
	logger      *zap.Logger
}

// NewConsoleInvitationHandler builds the handler. consoleURLs are the public
// addresses the console is served at.
func NewConsoleInvitationHandler(clients client.Service, consoleService *console.Service, users user.Service, memberships *console.Handler, invitations *invitation.Handler, consoleURLs []string, logger *zap.Logger) *ConsoleInvitationHandler {
	return &ConsoleInvitationHandler{clients: clients, console: consoleService, users: users, memberships: memberships, invitations: invitations, consoleURLs: consoleURLs, logger: logger}
}

// ConsoleInvitationRequest is who is to administer, and what.
type ConsoleInvitationRequest struct {
	Email    string `json:"email"`
	Role     string `json:"role"`
	TenantID string `json:"tenant_id"`
	Message  string `json:"message"`
	Locale   string `json:"locale"`
}

// Invite handles POST /api/v1/console/invitations, for operators and the admin
// key. An address that has an account of the system tenant is given the role at
// once (Give); any other is mailed an invitation that gives it when accepted. A
// deployment without a system tenant gets one.
func (h *ConsoleInvitationHandler) Invite(c *fiber.Ctx) error {
	if len(h.consoleURLs) == 0 {
		return apierror.RefuseWith(c, fiber.StatusConflict, "console_sign_in_unavailable",
			"This deployment names no console address, so nobody could sign in to it.",
			fiber.Map{"hint": "Set AUTHWAY_APP_CONSOLE_URL."})
	}
	var req ConsoleInvitationRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid request body")
	}
	if req.Email == "" {
		return apierror.Write(c, apierror.RejectField("email", "email is required"))
	}
	var tenantID *uuid.UUID
	if req.TenantID != "" {
		id, err := uuid.Parse(req.TenantID)
		if err != nil {
			return apierror.Write(c, apierror.RejectField("tenant_id", "tenant_id must be a tenant id, or absent for the operator role"))
		}
		tenantID = &id
	}
	if err := h.console.CheckGrant(c.Context(), tenantID, req.Role); err != nil {
		return h.memberships.RefuseGrant(c, err)
	}
	invite := &invitation.CreateInvitationRequest{Email: req.Email, Message: req.Message, Locale: req.Locale}
	if refused, err := h.invitations.Refused(c, invite); refused {
		return err
	}
	system, created, err := h.console.EnsureSystemTenant(c.Context())
	if errors.Is(err, console.ErrNoSystemTenant) {
		return apierror.RefuseWith(c, fiber.StatusConflict, "no_system_tenant",
			"No tenant has been chosen for console accounts, and another has, or had, the slug \"console\".",
			fiber.Map{"hint": "Choose one with PUT /api/v1/console/system-tenant."})
	}
	if err != nil {
		return h.memberships.RefuseGrant(c, err)
	}
	if created {
		h.memberships.RecordSystemTenant(c, system)
	}

	account, err := h.users.GetByEmailAndTenant(system.ID, emailaddr.Normalize(req.Email))
	if err == nil {
		// Whoever uses the account must be the person who holds the address.
		if !account.EmailVerified || !account.Active || !account.IsPerson() {
			return apierror.RefuseWith(c, fiber.StatusConflict, "account_not_eligible",
				"The account with this address is suspended, belongs to a program, or has not shown that the address is its own.",
				fiber.Map{"field": "email"})
		}
		m, _, err := h.memberships.Give(c, account.ID, tenantID, req.Role)
		if err != nil {
			return h.memberships.RefuseGrant(c, err)
		}
		return c.JSON(fiber.Map{"membership": m})
	}
	if !errors.Is(err, user.ErrUserNotFound) {
		h.logger.Error("Failed to look for a console account", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to look for the account")
	}

	// The console's own application: the page that accepts the invitation offers
	// its ways to sign in, and leads on to it.
	app, err := h.clients.EnsureConsoleClient(system.ID, h.consoleURLs...)
	if err != nil {
		h.logger.Error("Failed to get the console's client", zap.String("tenant_id", system.ID.String()), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadGateway, "console_sign_in_unavailable", "Console sign-in is not available right now. Try again shortly.")
	}
	invite.ClientID = app.ClientID
	return h.invitations.InviteToConsole(c, system.ID, invite, invitation.ConsoleRole{Role: req.Role, TenantID: tenantID})
}
