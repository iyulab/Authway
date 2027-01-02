package approle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"
)

// The scopes of a service credential for a tenant's applications.
const (
	ScopeRead   = "admin.applications:read"
	ScopeWrite  = "admin.applications:write"
	ScopeAssign = "admin.role-assignments:write"
)

// TenantFinder finds the tenant a request names.
type TenantFinder interface {
	GetTenantByID(id uuid.UUID) (*tenant.Tenant, error)
}

// Handler serves a tenant's applications to an administrator or to the
// tenant's service credential. The route's middleware authenticates the caller
// and checks its scope.
type Handler struct {
	store   *Store
	tenants TenantFinder
	audit   audit.Service
	logger  *zap.Logger
}

// NewHandler returns a Handler. auditService may be nil.
func NewHandler(store *Store, tenants TenantFinder, auditService audit.Service, logger *zap.Logger) *Handler {
	return &Handler{store: store, tenants: tenants, audit: auditService, logger: logger}
}

// Reached keeps a service credential that is held to one application to it: the
// application the path names is answered as one that does not exist when it is
// another.
func Reached(c *fiber.Ctx) error {
	if only, held := serviceclient.OnlyApplication(c); held {
		if id, err := uuid.Parse(c.Params("id")); err != nil || id != only {
			return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Application not found")
		}
	}
	return c.Next()
}

// GuardGroup refuses to put somebody in a group that carries a role when the
// caller may not give that role: it would be giving the role by another way. A
// people manager may where whoever may give each of the roles has said so.
func (h *Handler) GuardGroup(c *fiber.Ctx, held *gorm.DB, tenantID, groupID uuid.UUID, manager bool) error {
	store := NewStore(held)
	var carries bool
	var err error
	if manager {
		carries, err = store.GroupClosedToManagers(c.Context(), tenantID, groupID)
	} else {
		besides := uuid.Nil
		if mayGiveRoles(c, tenantID) {
			only, one := serviceclient.OnlyApplication(c)
			if !one {
				return nil
			}
			besides = only
		}
		carries, err = store.GroupCarries(c.Context(), tenantID, groupID, besides)
	}
	if err != nil {
		h.logger.Error("Failed to read whether a group carries a role", zap.Error(err))
		return apierror.Reject(fiber.StatusInternalServerError, "internal_server_error", "The request could not be completed")
	}
	if carries {
		return apierror.Reject(fiber.StatusForbidden, "group_carries_roles", "This group gives its members a role in an application. Someone who may give roles has to add them.")
	}
	return nil
}

// mayGiveRoles reports whether the caller may give roles in the tenant: an
// administrator of it, or a service credential with the scope for it, which
// may be held to one application. An agent and a people manager may not.
func mayGiveRoles(c *fiber.Ctx, tenantID uuid.UUID) bool {
	scope, ok := tenantscope.ScopeOf(c)
	if !ok {
		return false
	}
	switch role, _ := scope.Role(tenantID); role {
	case tenantscope.RoleOwner, tenantscope.RoleAdmin:
		return true
	default:
		return !serviceclient.IsAgent(c) && serviceclient.HasScope(c, ScopeAssign)
	}
}

func (h *Handler) tenantOf(c *fiber.Ctx) (uuid.UUID, error) {
	id, err := tenantscope.FromRequest(c)
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := h.tenants.GetTenantByID(id); err != nil {
		return uuid.Nil, apierror.Reject(fiber.StatusNotFound, "not_found", "Tenant not found")
	}
	return id, nil
}

// target is the tenant and the ids the path names.
func (h *Handler) target(c *fiber.Ctx, params ...string) (uuid.UUID, []uuid.UUID, error) {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return uuid.Nil, nil, err
	}
	ids := make([]uuid.UUID, len(params))
	for i, p := range params {
		if ids[i], err = uuid.Parse(c.Params(p)); err != nil {
			return uuid.Nil, nil, apierror.Reject(fiber.StatusBadRequest, "invalid_request", "Invalid id")
		}
	}
	return tenantID, ids, nil
}

func (h *Handler) refuse(c *fiber.Ctx, err error) error {
	var invalid *InvalidError
	var assigned *AssignedError
	var taken *AudienceTakenError
	switch {
	case errors.As(err, &invalid):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", invalid.Reason, fiber.Map{"field": invalid.Field})
	case errors.As(err, &assigned):
		return apierror.RefuseWith(c, fiber.StatusConflict, "role_assigned", "Somebody still has a role the declaration leaves out. Take it from them first; nothing was changed.", fiber.Map{"roles": assigned.Roles})
	case errors.As(err, &taken):
		return apierror.RefuseWith(c, fiber.StatusConflict, "audience_taken", "Another application of the tenant has this resource server", fiber.Map{"field": "audience", "audience": taken.Audience})
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Application not found")
	case errors.Is(err, ErrNoRole):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "The application declares no such role")
	case errors.Is(err, ErrNoAccount):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	case errors.Is(err, ErrNoGroup):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Group not found")
	case errors.Is(err, ErrNoClient):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Client not found")
	case errors.Is(err, ErrNameTaken):
		return apierror.RefuseWith(c, fiber.StatusConflict, "application_name_taken", "Another application of the tenant has this name", fiber.Map{"field": "name"})
	case errors.Is(err, ErrClientTaken):
		return apierror.Refuse(c, fiber.StatusConflict, "client_taken", "The client belongs to another application; take it out of that one first")
	case errors.Is(err, ErrFull):
		return apierror.Refuse(c, fiber.StatusConflict, "applications_full", ErrFull.Error())
	}
	h.logger.Error("An applications request failed", zap.String("path", c.Route().Path), zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The request could not be completed")
}

// record writes what happened to an application to the audit log, which is
// also what the webhook events are sent from.
func (h *Handler) record(c *fiber.Ctx, tenantID uuid.UUID, action audit.AuditAction, id uuid.UUID, details map[string]any) {
	if h.audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, action, "application", id.String())
	if caller, ok := c.Locals(CallerLocal).(Caller); ok {
		entry.ActorType = "client"
		entry.ActorID = nil
		entry.ActorEmail = ""
		entry.Details["client_id"] = caller.ClientID
	}
	for k, v := range details {
		entry.Details[k] = v
	}
	h.audit.LogAsync(entry)
}

func described(a *Application) map[string]any {
	return map[string]any{"name": a.Name, "description": a.Description, "audience": a.Audience}
}

func page(c *fiber.Ctx) (limit, offset int) {
	limit, err := strconv.Atoi(c.Query("limit", "20"))
	switch {
	case err != nil || limit < 1:
		limit = 20
	case limit > 100:
		limit = 100
	}
	offset, err = strconv.Atoi(c.Query("offset", "0"))
	if err != nil || offset < 0 {
		offset = 0
	}
	return limit, offset
}

// List handles GET /api/v1/applications.
func (h *Handler) List(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	limit, offset := page(c)
	var only *uuid.UUID
	if id, held := serviceclient.OnlyApplication(c); held {
		only = &id
	}
	found, total, err := h.store.List(c.Context(), tenantID, only, c.Query("q"), limit, offset)
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(fiber.Map{"applications": found, "total": total, "limit": limit, "offset": offset})
}

// CreateRequest is the body of POST /api/v1/applications.
type CreateRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Audience    []string `json:"audience"`
}

// Create handles POST /api/v1/applications.
func (h *Handler) Create(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var req CreateRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	a, err := h.store.Create(c.Context(), tenantID, req.Name, req.Description, req.Audience)
	if err != nil {
		return h.refuse(c, err)
	}
	h.record(c, tenantID, audit.ActionApplicationCreated, a.ID, described(a))
	return c.Status(fiber.StatusCreated).JSON(a)
}

// Get handles GET /api/v1/applications/:id.
func (h *Handler) Get(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	a, err := h.store.Get(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(a)
}

// UpdateRequest is the body of PUT /api/v1/applications/:id; what it leaves
// out stays.
type UpdateRequest struct {
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Audience    *[]string `json:"audience"`
}

// Update handles PUT /api/v1/applications/:id.
func (h *Handler) Update(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	var req UpdateRequest
	if err := c.BodyParser(&req); err != nil || (req.Name == nil && req.Description == nil && req.Audience == nil) {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Send name, description, audience or more than one of them")
	}
	a, changed, err := h.store.Update(c.Context(), tenantID, ids[0], req.Name, req.Description, req.Audience)
	if err != nil {
		return h.refuse(c, err)
	}
	if changed {
		h.record(c, tenantID, audit.ActionApplicationUpdated, a.ID, described(a))
	}
	return c.JSON(a)
}

// Delete handles DELETE /api/v1/applications/:id.
func (h *Handler) Delete(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	a, err := h.store.Delete(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	h.record(c, tenantID, audit.ActionApplicationDeleted, a.ID, map[string]any{"name": a.Name})
	return c.SendStatus(fiber.StatusNoContent)
}

// Roles handles GET /api/v1/applications/:id/roles.
func (h *Handler) Roles(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	declared, err := h.store.Roles(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(Declaration{Roles: declared})
}

// Declare handles PUT /api/v1/applications/:id/roles.
func (h *Handler) Declare(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	return h.declare(c, tenantID, ids[0])
}

func (h *Handler) declare(c *fiber.Ctx, tenantID, id uuid.UUID) error {
	d, err := ParseDeclaration(c.Body())
	if err != nil {
		return h.refuse(c, err)
	}
	declared, changed, err := h.store.Declare(c.Context(), tenantID, id, d)
	if err != nil {
		return h.refuse(c, err)
	}
	if changed {
		// The whole document: what a role allowed on a given day is a question
		// the audit log is asked.
		h.record(c, tenantID, audit.ActionApplicationRolesDeclared, id, map[string]any{"roles": declared})
	}
	return c.JSON(Declaration{Roles: declared})
}

// Caller is a confidential client that authenticated itself, for the routes an
// application calls about itself.
type Caller struct {
	TenantID uuid.UUID
	ClientID string
}

// CallerLocal holds the Caller of a request.
const CallerLocal = "application_caller"

// own is the application the calling client belongs to.
func (h *Handler) own(c *fiber.Ctx) (uuid.UUID, uuid.UUID, error) {
	caller, ok := c.Locals(CallerLocal).(Caller)
	if !ok {
		return uuid.Nil, uuid.Nil, apierror.Reject(fiber.StatusUnauthorized, "unauthorized", "Authenticate as the application's client")
	}
	id, err := h.store.ApplicationOf(c.Context(), caller.TenantID, caller.ClientID)
	if errors.Is(err, ErrNotFound) {
		return uuid.Nil, uuid.Nil, NoApplication()
	}
	if err != nil {
		h.logger.Error("Failed to read a client's application", zap.Error(err))
		return uuid.Nil, uuid.Nil, apierror.Reject(fiber.StatusInternalServerError, "internal_server_error", "The request could not be completed")
	}
	return caller.TenantID, id, nil
}

// NoApplication refuses a client that belongs to no application.
func NoApplication() *apierror.Refusal {
	return apierror.Reject(fiber.StatusForbidden, "no_application", "The client belongs to no application. An administrator adds it to one.")
}

// OwnRoles handles GET /api/v1/application/roles: what the calling client's
// application declares.
func (h *Handler) OwnRoles(c *fiber.Ctx) error {
	tenantID, id, err := h.own(c)
	if err != nil {
		return err
	}
	declared, err := h.store.Roles(c.Context(), tenantID, id)
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(Declaration{Roles: declared})
}

// DeclareOwn handles PUT /api/v1/application/roles. It reaches the calling
// client's application and gives nobody a role.
func (h *Handler) DeclareOwn(c *fiber.Ctx) error {
	tenantID, id, err := h.own(c)
	if err != nil {
		return err
	}
	return h.declare(c, tenantID, id)
}

// Clients handles GET /api/v1/applications/:id/clients.
func (h *Handler) Clients(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	clients, err := h.store.Clients(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(fiber.Map{"clients": clients})
}

// AddClient handles PUT /api/v1/applications/:id/clients/:client.
func (h *Handler) AddClient(c *fiber.Ctx) error {
	return h.client(c, h.store.AddClient, audit.ActionApplicationClientAdded)
}

// RemoveClient handles DELETE /api/v1/applications/:id/clients/:client.
func (h *Handler) RemoveClient(c *fiber.Ctx) error {
	return h.client(c, h.store.RemoveClient, audit.ActionApplicationClientRemoved)
}

// Assignments handles GET /api/v1/applications/:id/assignments. Who an account
// is, beyond the id, is read with the scope for reading users, so a service
// credential is answered ids alone.
func (h *Handler) Assignments(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	limit, offset := page(c)
	found, total, err := h.store.Assignments(c.Context(), tenantID, ids[0], c.Query("role"), limit, offset)
	if err != nil {
		return h.refuse(c, err)
	}
	if c.Locals("actor_type") == "service_client" {
		for _, a := range found {
			if a.User != nil {
				*a.User = HolderPerson{ID: a.User.ID}
			}
		}
	}
	return c.JSON(fiber.Map{"assignments": found, "total": total, "limit": limit, "offset": offset})
}

// Assign handles PUT /api/v1/applications/:id/roles/:role/users/:user and
// …/groups/:group.
func (h *Handler) Assign(c *fiber.Ctx) error {
	return h.assignment(c, h.store.Assign, audit.ActionRoleAssigned)
}

// AssignGroup handles PUT /api/v1/applications/:id/roles/:role/groups/:group.
// Its body may say whether people managers may put somebody in the group; one
// that does not leaves it as it is, which is no for a role given now.
func (h *Handler) AssignGroup(c *fiber.Ctx) error {
	managersMayAdd, err := managersMayAddIn(c.Body())
	if err != nil {
		return h.refuse(c, err)
	}
	if managersMayAdd == nil {
		return h.Assign(c)
	}
	tenantID, ids, role, err := h.assigned(c, "group")
	if err != nil {
		return err
	}
	given, changed, err := h.store.AssignGroup(c.Context(), tenantID, ids[0], role, ids[1], *managersMayAdd)
	if err != nil {
		return h.refuse(c, err)
	}
	if given || changed {
		action := audit.ActionRoleAssigned
		if changed {
			action = audit.ActionRoleManagersMayAdd
		}
		h.record(c, tenantID, action, ids[0], map[string]any{audit.DetailRole: role, audit.DetailGroupID: ids[1].String(), "managers_may_add": *managersMayAdd})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// GroupRoleRequest is what may be said of a role given to a group. The member
// is kept as it was sent: null is refused, and is not the same as leaving it out.
type GroupRoleRequest struct {
	ManagersMayAdd json.RawMessage `json:"managers_may_add"`
}

// managersMayAddIn reads managers_may_add in a body, nil when there is none or
// it says nothing of it.
func managersMayAddIn(body []byte) (*bool, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}
	var said *GroupRoleRequest
	if err := json.Unmarshal(body, &said); err != nil || said == nil {
		return nil, &InvalidError{Reason: "The body is a JSON object, or is left out."}
	}
	if said.ManagersMayAdd == nil {
		return nil, nil
	}
	var may *bool
	if err := json.Unmarshal(said.ManagersMayAdd, &may); err != nil || may == nil {
		return nil, &InvalidError{Field: "managers_may_add", Reason: "managers_may_add is true or false."}
	}
	return may, nil
}

// Unassign handles DELETE of the same.
func (h *Handler) Unassign(c *fiber.Ctx) error {
	return h.assignment(c, h.store.Unassign, audit.ActionRoleUnassigned)
}

// OfUser handles GET /api/v1/users/:id/roles.
func (h *Handler) OfUser(c *fiber.Ctx) error { return h.of(c, h.store.OfUser) }

// OfGroup handles GET /api/v1/groups/:id/roles.
func (h *Handler) OfGroup(c *fiber.Ctx) error { return h.of(c, h.store.OfGroup) }

func (h *Handler) of(c *fiber.Ctx, read func(context.Context, uuid.UUID, uuid.UUID) ([]Held, error)) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	held, err := read(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	if only, one := serviceclient.OnlyApplication(c); one {
		held = slices.DeleteFunc(held, func(a Held) bool { return a.ID != only })
	}
	return c.JSON(fiber.Map{"applications": held})
}

func (h *Handler) client(c *fiber.Ctx, act func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (bool, error), action audit.AuditAction) error {
	tenantID, ids, err := h.target(c, "id", "client")
	if err != nil {
		return err
	}
	changed, err := act(c.Context(), tenantID, ids[0], ids[1])
	if err != nil {
		return h.refuse(c, err)
	}
	// Saying again what is so already changes nothing, and is not recorded.
	if changed {
		h.record(c, tenantID, action, ids[0], map[string]any{"client_id": ids[1].String()})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// assigned reads the tenant, the ids of the application and of who the path
// says has the role, and the role.
func (h *Handler) assigned(c *fiber.Ctx, who string) (uuid.UUID, []uuid.UUID, string, error) {
	tenantID, ids, err := h.target(c, "id", who)
	if err != nil {
		return uuid.Nil, nil, "", err
	}
	// A key may hold a colon, which a caller may write as %3A.
	role, err := url.PathUnescape(c.Params("role"))
	if err != nil {
		return uuid.Nil, nil, "", apierror.Reject(fiber.StatusNotFound, "not_found", "The application declares no such role")
	}
	// The request's bytes are used again for the next one, and the audit entry
	// is written later.
	return tenantID, ids, strings.Clone(role), nil
}

func (h *Handler) assignment(c *fiber.Ctx, act func(context.Context, uuid.UUID, uuid.UUID, string, Holder) (bool, error), action audit.AuditAction) error {
	who, detail := "user", audit.DetailUserID
	if c.Params("group") != "" {
		who, detail = "group", audit.DetailGroupID
	}
	tenantID, ids, role, err := h.assigned(c, who)
	if err != nil {
		return err
	}
	holder := Holder{User: &ids[1]}
	if who == "group" {
		holder = Holder{Group: &ids[1]}
	}
	changed, err := act(c.Context(), tenantID, ids[0], role, holder)
	if err != nil {
		return h.refuse(c, err)
	}
	if changed {
		h.record(c, tenantID, action, ids[0], map[string]any{audit.DetailRole: role, detail: ids[1].String()})
	}
	return c.SendStatus(fiber.StatusNoContent)
}
