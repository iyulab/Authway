package handler

import (
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/middleware"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"
)

// CreatedAccounts lets an administrator create an account without an
// invitation mail — one a program operates, or a person's where there is no
// mail to invite them — and ask for the sign-in tickets it signs in with (see
// accounts-without-mail in dev-docs).
type CreatedAccounts struct {
	users    user.Service
	tickets  *user.Tickets
	clients  client.Service
	tenants  func(uuid.UUID) (*tenant.Tenant, error)
	passkeys func(uuid.UUID) (int, error)
	audit    audit.Service
	logger   *zap.Logger
	// operators keeps which agent operates an account; sessions ends what the
	// one before signed in (KeepsOperators).
	operators *serviceclient.Operated
	sessions  sessionRevoker
}

// KeepsOperators has an account follow the agent that made it or last asked for
// its ticket.
func (h *CreatedAccounts) KeepsOperators(operators *serviceclient.Operated, sessions sessionRevoker) *CreatedAccounts {
	h.operators, h.sessions = operators, sessions
	return h
}

// operatedBy hands the account to who asks now: the agent of the request, or
// uuid.Nil for an administrator. The sign-ins of the agent before end with it,
// or they would last as long as the access of the next.
func (h *CreatedAccounts) operatedBy(c *fiber.Ctx, u *user.User) error {
	if h.operators == nil || !u.IsAutomation() {
		return nil
	}
	by := uuid.Nil
	if serviceclient.IsAgent(c) {
		by, _ = c.Locals("service_client_id").(uuid.UUID)
	}
	another, err := h.operators.Another(c.UserContext(), u.ID, by)
	if err != nil {
		return err
	}
	if another {
		if err := h.sessions.RevokeUserSessions(u.ID.String()); err != nil {
			return err
		}
	}
	return h.operators.By(c.UserContext(), u.ID, by)
}

func NewCreatedAccounts(users user.Service, tickets *user.Tickets, clients client.Service, tenants func(uuid.UUID) (*tenant.Tenant, error), passkeys func(uuid.UUID) (int, error), auditService audit.Service, logger *zap.Logger) *CreatedAccounts {
	return &CreatedAccounts{users: users, tickets: tickets, clients: clients, tenants: tenants, passkeys: passkeys, audit: auditService, logger: logger}
}

// CreateAccountRequest is the body of POST /api/v1/users.
type CreateAccountRequest struct {
	Email       string `json:"email"`
	Name        string `json:"name"`
	AccountKind string `json:"account_kind"`
}

// Create handles POST /api/v1/users: an account in the tenant the request
// names, of the kind it names, with no password and no mail sent. The address
// is the administrator's assertion and is stored unverified.
func (h *CreatedAccounts) Create(c *fiber.Ctx) error {
	tenantID, err := tenantscope.FromRequest(c)
	if err != nil {
		return err
	}
	if err := tenantscope.Admit(c, tenantID, "Tenant not found"); err != nil {
		return err
	}
	var req CreateAccountRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	req.Email = strings.TrimSpace(req.Email)
	req.Name = strings.TrimSpace(req.Name)
	if req.Email == "" || !strings.Contains(req.Email, "@") || req.Name == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "email and name are required")
	}
	kind := req.AccountKind
	if kind == "" {
		kind = user.KindPerson
	}
	if kind != user.KindPerson && kind != user.KindAutomation {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_account_kind", "account_kind is person or automation")
	}

	if kind != user.KindAutomation && serviceclient.IsAgent(c) {
		return apierror.Refuse(c, fiber.StatusForbidden, "insufficient_scope", "An agent creates accounts of the kind automation only")
	}

	t, err := h.tenants(tenantID)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Tenant not found")
	}
	// The system tenant's accounts are console accounts; they come from the
	// console's own invitations.
	if t.IsSystem {
		return apierror.Refuse(c, fiber.StatusForbidden, "not_allowed", "Accounts of the console are invited from the console")
	}
	if kind == user.KindAutomation && !t.Settings.AutomationAccounts {
		return apierror.Refuse(c, fiber.StatusForbidden, "automation_accounts_off", "The tenant does not allow accounts a program operates")
	}
	if !t.Settings.AllowsInviting(req.Email) {
		return apierror.Refuse(c, fiber.StatusBadRequest, "domain_not_allowed", "The tenant does not allow accounts for this address")
	}
	if _, err := h.users.GetByEmailAndTenant(tenantID, req.Email); err == nil {
		return apierror.Refuse(c, fiber.StatusConflict, "user_exists", "An account with this address exists in the tenant")
	}

	created, err := h.users.Create(tenantID, &user.CreateUserRequest{Email: req.Email, Name: req.Name, Kind: kind, Recorded: h.audit != nil})
	if errors.Is(err, user.ErrAddressHeld) {
		return apierror.RefuseWith(c, fiber.StatusConflict, "address_held", user.ErrAddressHeld.Error(), fiber.Map{"field": "email"})
	}
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return apierror.Refuse(c, fiber.StatusConflict, "user_exists", "An account with this address exists in the tenant")
		}
		h.logger.Error("Failed to create an account", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to create the account")
	}
	if h.audit != nil {
		entry := audit.EntryFromFiber(c, tenantID, audit.ActionUserCreated, "user", created.ID.String())
		entry.Details["account_kind"] = created.Kind
		h.audit.LogAsync(entry)
	}
	if err := h.operatedBy(c, created); err != nil {
		h.logger.Error("Failed to keep which agent made an account", zap.String("user_id", created.ID.String()), zap.Error(err))
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"user": created.ToPublic()})
}

// IssueTicketRequest is the body of POST /api/v1/users/:id/sign-in-tickets.
type IssueTicketRequest struct {
	ClientID string `json:"client_id"`
}

// IssueTicket handles POST /api/v1/users/:id/sign-in-tickets: a single-use
// ticket that signs the account in to one client within two minutes. It is
// returned once. An account a program operates may have one any time its
// tenant allows such accounts; a person's account only while it has no other
// way in — tickets are a first way in, never a path around the person.
func (h *CreatedAccounts) IssueTicket(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	u, err := h.users.GetByID(id)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	if err := tenantscope.Admit(c, u.TenantID, "User not found"); err != nil {
		return err
	}
	var req IssueTicketRequest
	if err := c.BodyParser(&req); err != nil || req.ClientID == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "client_id is required")
	}
	if !u.Active {
		return apierror.Refuse(c, fiber.StatusForbidden, "account_suspended", "The account is suspended")
	}
	if reason := h.ticketRefusal(u); reason != "" {
		return apierror.Refuse(c, fiber.StatusForbidden, "ticket_not_allowed", reason)
	}
	cl, err := h.clients.GetByClientID(req.ClientID)
	if err != nil || cl.TenantID != u.TenantID {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_client", "client_id is not a client of the account's tenant")
	}
	// The account screen and the console add ways in and roles: a ticket is
	// for the tenant's applications.
	if cl.System {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_client", "Tickets are not issued for the account screen or the console")
	}
	if !h.clients.InForce(cl) {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_client", "The client is turned off")
	}

	if err := h.operatedBy(c, u); err != nil {
		h.logger.Error("Failed to hand an account to who asks for its ticket", zap.String("user_id", u.ID.String()), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to issue the ticket")
	}
	ticket, expiresAt, err := h.tickets.Issue(u.ID, cl.ClientID)
	if err != nil {
		h.logger.Error("Failed to issue a sign-in ticket", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to issue the ticket")
	}
	if h.audit != nil {
		entry := audit.EntryFromFiber(c, u.TenantID, audit.ActionUserSignInTicketIssued, "user", u.ID.String())
		entry.Details["client_id"] = cl.ClientID
		entry.Details["account_kind"] = u.Kind
		h.audit.LogAsync(entry)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"ticket":     ticket,
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
		"client_id":  cl.ClientID,
	})
}

// ticketRefusal says why u may not have a ticket now, or "" when it may.
func (h *CreatedAccounts) ticketRefusal(u *user.User) string {
	if u.IsAutomation() {
		t, err := h.tenants(u.TenantID)
		if err != nil || !t.Settings.AutomationAccounts {
			return "The tenant does not allow accounts a program operates"
		}
		return ""
	}
	if u.IsTest() {
		return "A test account is chosen on the login screen"
	}
	if hasWayIn(u, h.passkeys) {
		return "The account already has a way to sign in"
	}
	return ""
}

// hasWayIn reports whether a person's account can sign in by anything but a
// ticket. An account whose passkeys cannot be read is taken to have one.
func hasWayIn(u *user.User, passkeys func(uuid.UUID) (int, error)) bool {
	n, err := passkeys(u.ID)
	if err != nil {
		return true
	}
	return u.HasAWayIn(n)
}

// TicketLoginRequest is the body of POST /api/v1/login-flows/:flow/ticket.
type TicketLoginRequest struct {
	Ticket string `json:"ticket"`
}

// SubmitTicket signs the account a ticket was issued for in to a login flow
// of the ticket's client. The ticket travels in the body, never in a URL.
// Whoever posts it, the session is the browser's that follows redirect_to.
// Every refusal is the answer a wrong password gets.
func (h *AuthHandler) SubmitTicket(c *fiber.Ctx) error {
	if h.tickets == nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Not found")
	}
	flow := flowParam(c)
	var req TicketLoginRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	loginReq, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	if loginReq.Client == nil {
		return respondFlowLookupError(c, errors.New("the login flow names no client"))
	}
	requestedClient, err := h.clientService.GetByClientID(loginReq.Client.ClientID)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "client_not_registered", "This application is not registered with Authway.")
	}
	refuse := func(reason string, u *user.User) error {
		account, email := uuid.Nil, ""
		if u != nil {
			account, email = u.ID, u.Email
		}
		h.logRefusedSignIn(c, requestedClient.TenantID, account, email, reason, map[string]any{"method": byTicket.audit})
		middleware.IncrementRateLimitOnFailure(c)
		return respondInvalidCredentials(c)
	}
	if !h.clientService.InForce(requestedClient) {
		return refuse("client_turned_off", nil)
	}
	userID, err := h.tickets.Redeem(req.Ticket, requestedClient.ClientID)
	if err != nil {
		return refuse("ticket_not_valid", nil)
	}
	u, err := h.userService.GetByID(userID)
	if err != nil || u.TenantID != requestedClient.TenantID {
		return refuse("ticket_not_valid", nil)
	}
	if u.IsAutomation() {
		if h.automationAccounts == nil || !h.automationAccounts(u.TenantID) {
			return refuse("automation_accounts_off", u)
		}
	} else if hasWayIn(u, h.passkeyCount) {
		return refuse("account_has_a_way_in", u)
	}
	return h.firstFactorPassed(c, flow, u, byTicket, false)
}

// AcceptsTickets lets the login flow take sign-in tickets: automationAccounts
// says whether a tenant allows accounts a program operates, passkeys how many
// passkeys an account has.
func (h *AuthHandler) AcceptsTickets(tickets *user.Tickets, automationAccounts func(uuid.UUID) bool, passkeys func(uuid.UUID) (int, error)) {
	h.tickets = tickets
	h.automationAccounts = automationAccounts
	h.passkeyCount = passkeys
}
