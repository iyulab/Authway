package agentaccess

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"
)

// Handler serves /api/v1/agent-access-requests.
type Handler struct {
	store       *Store
	credentials serviceclient.Service
	tenants     *tenant.Service
	// emailOf is the address of a console account, for who approved.
	emailOf func(uuid.UUID) string
	audit   audit.Service
	// screen is where an owner decides; the request's id is added.
	screen string
	logger *zap.Logger
}

// NewHandler returns a Handler. consoleURL is the console's address.
func NewHandler(store *Store, credentials serviceclient.Service, tenants *tenant.Service, emailOf func(uuid.UUID) string, auditService audit.Service, consoleURL string, logger *zap.Logger) *Handler {
	return &Handler{store: store, credentials: credentials, tenants: tenants, emailOf: emailOf, audit: auditService, screen: strings.TrimRight(consoleURL, "/") + "/agent-access/", logger: logger}
}

const maxNameLength = 80

// plainName reports whether name is what a screen can show as one line: the
// person who decides reads it, and whoever asked wrote it.
func plainName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= maxNameLength &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// AskRequest is what an agent asks with.
type AskRequest struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	Days        *int     `json:"days"`
}

// CollectRequest is what it collects with.
type CollectRequest struct {
	Secret string `json:"request_secret"`
}

// ApproveRequest is what an owner allows.
type ApproveRequest struct {
	TenantID    uuid.UUID `json:"tenant_id"`
	Permissions []string  `json:"permissions"`
	Days        int       `json:"days"`
}

// Ask handles POST /api/v1/agent-access-requests. Anyone may ask: it gives
// nothing, and tells nothing about the tenants there are.
func (h *Handler) Ask(c *fiber.Ctx) error {
	var req AskRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	req.Name = strings.TrimSpace(req.Name)
	if !plainName(req.Name) {
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", "name says who asks, in up to 80 characters", fiber.Map{"field": "name"})
	}
	slices.Sort(req.Permissions)
	req.Permissions = slices.Compact(req.Permissions)
	if len(req.Permissions) == 0 || slices.ContainsFunc(req.Permissions, func(p string) bool { return !known(p) }) {
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_scope", "permissions are among "+strings.Join(serviceclient.AgentPermissions, ", "), fiber.Map{"field": "permissions"})
	}
	days := DefaultDays
	if req.Days != nil {
		days = *req.Days
	}
	if days < 1 || days > MaxDays {
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", "days is 1 to 365", fiber.Map{"field": "days"})
	}
	r, secret, err := h.store.Ask(c.Context(), req.Name, req.Permissions, days)
	if err != nil {
		return h.failed(c, "ask", err)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"request_secret": secret,
		"user_code":      r.UserCode,
		"approve_url":    h.screen + r.ID.String(),
		"expires_in":     int(Lifetime.Seconds()),
		"interval":       int(PollInterval.Seconds()),
	})
}

// Collect handles POST /api/v1/agent-access-requests/collect: how the request
// stands, and the credential once it is approved.
func (h *Handler) Collect(c *fiber.Ctx) error {
	var req CollectRequest
	if err := c.BodyParser(&req); err != nil || req.Secret == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "request_secret is required")
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	r, mine, err := h.store.Collect(c.Context(), req.Secret)
	if errors.Is(err, ErrNotFound) {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "The request does not exist, or has expired")
	}
	if err != nil {
		return h.failed(c, "collect", err)
	}
	if !mine {
		status := r.Status
		if status == StatusApproved {
			status = StatusCollected
		}
		return c.JSON(fiber.Map{"status": status})
	}
	ends := time.Now().UTC().AddDate(0, 0, r.Days).Truncate(time.Second)
	sc, credentials, err := h.credentials.CreateAgent(*r.TenantID, r.Name, r.Permissions, ends, r.ApprovedBy)
	if err != nil {
		if back := h.store.PutBack(c.Context(), r.ID); back != nil {
			h.logger.Error("Failed to let an agent access request be collected again", zap.Error(back))
		}
		if errors.Is(err, serviceclient.ErrTenantNotFound) {
			return apierror.Refuse(c, fiber.StatusConflict, "tenant_inactive", "The tenant is turned off")
		}
		return h.failed(c, "collect", err)
	}
	h.record(c, *r.TenantID, audit.ActionServiceClientCreated, "service_client", sc.ID.String(), map[string]any{
		"hydra_client_id": credentials.ClientID, "name": sc.Name, "scopes": []string(sc.GrantedScopes),
		"kind": sc.Kind, "approved_by": sc.ApprovedBy, "expires_at": ends.Format(time.RFC3339),
	})
	answer := fiber.Map{"status": StatusApproved, "credential": fiber.Map{
		"id": sc.ID, "tenant_id": sc.TenantID, "client_id": credentials.ClientID, "client_secret": credentials.ClientSecret,
		"permissions": sc.GrantedScopes, "expires_at": ends.Format(time.RFC3339),
	}}
	return c.JSON(answer)
}

// Get handles GET /api/v1/agent-access-requests/:id: what the person who
// decides is shown.
func (h *Handler) Get(c *fiber.Ctx) error {
	r, refusal := h.named(c)
	if r == nil {
		return refusal
	}
	return c.JSON(shown(r))
}

func shown(r *Request) fiber.Map {
	return fiber.Map{
		"id": r.ID, "name": r.Name, "user_code": r.UserCode, "permissions": r.Permissions, "days": r.Days,
		"status": r.Status, "created_at": r.CreatedAt.UTC().Format(time.RFC3339), "expires_at": r.ExpiresAt.UTC().Format(time.RFC3339),
	}
}

// named is the request the address names, or nil once the answer is written.
func (h *Handler) named(c *fiber.Ctx) (*Request, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, apierror.Refuse(c, fiber.StatusNotFound, "not_found", "The request does not exist, or has expired")
	}
	r, err := h.store.Get(c.Context(), id)
	if err != nil {
		return nil, h.refused(c, "read", err)
	}
	return r, nil
}

// Approve handles POST /api/v1/agent-access-requests/:id/approve. The person
// owns the tenant they name.
func (h *Handler) Approve(c *fiber.Ctx) error {
	r, refusal := h.named(c)
	if r == nil {
		return refusal
	}
	var req ApproveRequest
	if err := c.BodyParser(&req); err != nil || req.TenantID == uuid.Nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "tenant_id, permissions and days are required")
	}
	if err := h.owner(c, req.TenantID); err != nil {
		return err
	}
	t, err := h.tenants.GetTenantByID(req.TenantID)
	if err != nil || !t.Active {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Tenant not found or inactive")
	}
	// The system tenant's accounts administer the others.
	if t.IsSystem {
		return apierror.Refuse(c, fiber.StatusForbidden, "not_allowed", "Agents are not given access to the tenant of the console's accounts")
	}
	slices.Sort(req.Permissions)
	req.Permissions = slices.Compact(req.Permissions)
	accounts := slices.Contains(req.Permissions, serviceclient.AgentAccounts)
	decided, err := h.store.Approve(c.Context(), r.ID, t.ID, req.Permissions, req.Days, h.approver(c))
	if err != nil {
		return h.refused(c, "approve", err)
	}
	// What was approved is of no use while the tenant does not allow such
	// accounts; the screen says that approving turns it on.
	if accounts && !t.Settings.AutomationAccounts {
		if err := h.tenants.AllowAutomationAccounts(t.ID); err != nil {
			h.logger.Error("Failed to let a tenant have accounts a program operates", zap.String("tenant_id", t.ID.String()), zap.Error(err))
			return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The access was approved, but accounts a program operates could not be turned on for the tenant. Turn them on in its settings.")
		}
		h.record(c, t.ID, audit.ActionTenantUpdated, "tenant", t.ID.String(), map[string]any{"automation_accounts": true, "agent_access_request": r.ID.String()})
	}
	h.record(c, t.ID, audit.ActionAgentAccessApproved, "agent_access_request", r.ID.String(), map[string]any{
		"name": r.Name, "permissions": req.Permissions, "days": req.Days,
	})
	return c.JSON(shown(decided))
}

// Refuse handles POST /api/v1/agent-access-requests/:id/refuse. The request
// names no tenant, so there is no tenant's log to record it in.
func (h *Handler) Refuse(c *fiber.Ctx) error {
	r, refusal := h.named(c)
	if r == nil {
		return refusal
	}
	// The request names no tenant yet: it is for whoever could approve it.
	scope, _ := tenantscope.ScopeOf(c)
	if !scope.IsPlatform() && !slices.ContainsFunc(scope.Tenants(), func(id uuid.UUID) bool { role, _ := scope.Role(id); return role == tenantscope.RoleOwner }) {
		return apierror.Refuse(c, fiber.StatusForbidden, "insufficient_scope", "Only an owner of a tenant can do this.")
	}
	decided, err := h.store.Refuse(c.Context(), r.ID)
	if err != nil {
		return h.refused(c, "refuse", err)
	}
	h.logger.Info("An agent's request for access was refused", zap.String("request", r.ID.String()), zap.String("by", h.approver(c)))
	return c.JSON(shown(decided))
}

// owner holds the caller to the tenants they own.
func (h *Handler) owner(c *fiber.Ctx, tenantID uuid.UUID) error {
	if err := tenantscope.Admit(c, tenantID, "Tenant not found or inactive"); err != nil {
		return err
	}
	scope, _ := tenantscope.ScopeOf(c)
	if role, _ := scope.Role(tenantID); role != tenantscope.RoleOwner {
		return apierror.Reject(fiber.StatusForbidden, "insufficient_scope", "Only an owner of the tenant can do this.")
	}
	return nil
}

// approver is who decides, as the credential keeps it.
func (h *Handler) approver(c *fiber.Ctx) string {
	actorType, id, _, _ := audit.ActorFromFiber(c)
	if id != nil {
		if email := h.emailOf(*id); email != "" {
			return email
		}
		return id.String()
	}
	return actorType
}

func (h *Handler) refused(c *fiber.Ctx, doing string, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "The request does not exist, or has expired")
	case errors.Is(err, ErrDecided):
		return apierror.Refuse(c, fiber.StatusConflict, "already_decided", "The request was decided already")
	case errors.Is(err, ErrMoreThanAsked):
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Approve at least one of the permissions asked for, and no more days than asked")
	}
	return h.failed(c, doing, err)
}

func (h *Handler) failed(c *fiber.Ctx, doing string, err error) error {
	h.logger.Error("Failed to "+doing+" agent access", zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "That did not work. Try again shortly.")
}

func (h *Handler) record(c *fiber.Ctx, tenantID uuid.UUID, action audit.AuditAction, kind, id string, details map[string]any) {
	if h.audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, action, kind, id)
	for k, v := range details {
		entry.Details[k] = v
	}
	h.audit.LogAsync(entry)
}
