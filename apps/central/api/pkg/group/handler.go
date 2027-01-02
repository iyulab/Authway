package group

import (
	"context"
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"
)

// TenantFinder finds the tenant a request names.
type TenantFinder interface {
	GetTenantByID(id uuid.UUID) (*tenant.Tenant, error)
}

// Handler serves a tenant's groups to an administrator or to the tenant's
// service credential. The route's middleware authenticates the caller and
// checks its scope.
type Handler struct {
	store   *Store
	tenants TenantFinder
	audit   audit.Service
	logger  *zap.Logger
	mayAdd  MayAdd
}

// NewHandler returns a Handler. auditService may be nil.
func NewHandler(store *Store, tenants TenantFinder, auditService audit.Service, logger *zap.Logger) *Handler {
	return &Handler{store: store, tenants: tenants, audit: auditService, logger: logger}
}

// MayAdd says whether the caller may put somebody in a group; an error is the
// answer. held is where to read: the group does not change there meanwhile.
// manager says that a people manager of the tenant asks, with their own token.
type MayAdd func(c *fiber.Ctx, held *gorm.DB, tenantID, id uuid.UUID, manager bool) error

// GuardsAdding asks mayAdd before somebody is put in a group. A group may stand
// for more than the right to change groups covers.
func (h *Handler) GuardsAdding(mayAdd MayAdd) {
	h.mayAdd = mayAdd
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
	switch {
	case errors.As(err, &invalid):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", invalid.Reason, fiber.Map{"field": invalid.Field})
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Group not found")
	case errors.Is(err, ErrNoAccount):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	case errors.Is(err, ErrNameTaken):
		return apierror.RefuseWith(c, fiber.StatusConflict, "group_name_taken", "Another group of the tenant has this name", fiber.Map{"field": "name"})
	case errors.Is(err, ErrFull):
		return apierror.Refuse(c, fiber.StatusConflict, "groups_full", ErrFull.Error())
	}
	h.logger.Error("A groups request failed", zap.String("path", c.Route().Path), zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The request could not be completed")
}

// record writes what happened to a group to the audit log, which is also what
// the webhook events are sent from.
func (h *Handler) record(c *fiber.Ctx, tenantID uuid.UUID, action audit.AuditAction, id uuid.UUID, details map[string]any) {
	if h.audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, action, "group", id.String())
	for k, v := range details {
		entry.Details[k] = v
	}
	h.audit.LogAsync(entry)
}

func described(g *Group) map[string]any {
	return map[string]any{audit.DetailGroupName: g.Name, audit.DetailGroupDescription: g.Description}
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

// List handles GET /api/v1/groups.
func (h *Handler) List(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	limit, offset := page(c)
	groups, total, err := h.store.List(c.Context(), tenantID, c.Query("q"), limit, offset)
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(fiber.Map{"groups": groups, "total": total, "limit": limit, "offset": offset})
}

// CreateRequest is the body of POST /api/v1/groups.
type CreateRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Create handles POST /api/v1/groups.
func (h *Handler) Create(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var req CreateRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	g, err := h.store.Create(c.Context(), tenantID, req.Name, req.Description)
	if err != nil {
		return h.refuse(c, err)
	}
	h.record(c, tenantID, audit.ActionGroupCreated, g.ID, described(g))
	return c.Status(fiber.StatusCreated).JSON(g)
}

// Get handles GET /api/v1/groups/:id.
func (h *Handler) Get(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	g, err := h.store.Get(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(g)
}

// UpdateRequest is the body of PUT /api/v1/groups/:id; what it leaves out stays.
type UpdateRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

// Update handles PUT /api/v1/groups/:id.
func (h *Handler) Update(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	var req UpdateRequest
	if err := c.BodyParser(&req); err != nil || (req.Name == nil && req.Description == nil) {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Send name, description or both")
	}
	g, changed, err := h.store.Update(c.Context(), tenantID, ids[0], req.Name, req.Description)
	if err != nil {
		return h.refuse(c, err)
	}
	if changed {
		h.record(c, tenantID, audit.ActionGroupUpdated, g.ID, described(g))
	}
	return c.JSON(g)
}

// Delete handles DELETE /api/v1/groups/:id.
func (h *Handler) Delete(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	g, err := h.store.Delete(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	h.record(c, tenantID, audit.ActionGroupDeleted, g.ID, described(g))
	return c.SendStatus(fiber.StatusNoContent)
}

// Members handles GET /api/v1/groups/:id/members. Who a member is, beyond the
// id, is read with the scope for reading users, so a service credential is
// answered ids alone.
func (h *Handler) Members(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	limit, offset := page(c)
	members, total, err := h.store.Members(c.Context(), tenantID, ids[0], limit, offset)
	if err != nil {
		return h.refuse(c, err)
	}
	if c.Locals("actor_type") == "service_client" {
		for i := range members {
			members[i].Email, members[i].Name, members[i].Suspended = "", "", false
		}
	}
	return c.JSON(fiber.Map{"members": members, "total": total, "limit": limit, "offset": offset})
}

// AddMember handles PUT /api/v1/groups/:id/members/:user.
func (h *Handler) AddMember(c *fiber.Ctx) error {
	return h.member(c, true)
}

// RemoveMember handles DELETE /api/v1/groups/:id/members/:user.
func (h *Handler) RemoveMember(c *fiber.Ctx) error {
	return h.member(c, false)
}

func (h *Handler) member(c *fiber.Ctx, in bool) error {
	tenantID, ids, err := h.target(c, "id", "user")
	if err != nil {
		return err
	}
	return h.SetMember(c, tenantID, ids[0], ids[1], in, false)
}

// SetMember puts an account in a group or takes it out, records it, and writes
// the answer. manager says that a people manager of the tenant does.
func (h *Handler) SetMember(c *fiber.Ctx, tenantID, id, userID uuid.UUID, in, manager bool) error {
	var denied error
	act, action := h.store.Remove, audit.ActionGroupMemberRemoved
	if in {
		act, action = h.store.Add, audit.ActionGroupMemberAdded
		if h.mayAdd != nil {
			act = func(ctx context.Context, tenantID, id, userID uuid.UUID) (bool, error) {
				return h.store.AddIf(ctx, tenantID, id, userID, func(held *gorm.DB) error {
					denied = h.mayAdd(c, held, tenantID, id, manager)
					return denied
				})
			}
		}
	}
	changed, err := act(c.Context(), tenantID, id, userID)
	if denied != nil {
		return denied
	}
	if err != nil {
		return h.refuse(c, err)
	}
	// Saying again what is so already changes nothing, and is not recorded.
	if changed {
		h.record(c, tenantID, action, id, map[string]any{audit.DetailUserID: userID.String()})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// OfUser handles GET /api/v1/users/:id/groups.
func (h *Handler) OfUser(c *fiber.Ctx) error {
	tenantID, ids, err := h.target(c, "id")
	if err != nil {
		return err
	}
	groups, err := h.store.Of(c.Context(), tenantID, ids[0])
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(fiber.Map{"groups": groups})
}
