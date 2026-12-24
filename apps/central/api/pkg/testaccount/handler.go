package testaccount

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"
)

// Handler serves a tenant's test accounts to an administrator. It is mounted
// only where the installation has them on.
type Handler struct {
	store   *Store
	tenants group.TenantFinder
	// remove deletes an account and ends its sessions, as for any account. It
	// answers a failure itself; nil means the account is gone.
	remove func(c *fiber.Ctx, id uuid.UUID) error
	audit  audit.Service
	logger *zap.Logger
}

// NewHandler returns a Handler. auditService may be nil.
func NewHandler(store *Store, tenants group.TenantFinder, remove func(c *fiber.Ctx, id uuid.UUID) error, auditService audit.Service, logger *zap.Logger) *Handler {
	return &Handler{store: store, tenants: tenants, remove: remove, audit: auditService, logger: logger}
}

func (h *Handler) tenantOf(c *fiber.Ctx) (*tenant.Tenant, error) {
	id, err := tenantscope.FromRequest(c)
	if err != nil {
		return nil, err
	}
	t, err := h.tenants.GetTenantByID(id)
	if err != nil {
		return nil, apierror.Reject(fiber.StatusNotFound, "not_found", "Tenant not found")
	}
	// Whoever signs in there administers the installation.
	if t.IsSystem {
		return nil, apierror.Reject(fiber.StatusForbidden, "not_allowed", "The console's tenant has no test accounts")
	}
	return t, nil
}

func (h *Handler) refuse(c *fiber.Ctx, err error) error {
	if answered, refusal := claims.Refuse(c, err); answered {
		return refusal
	}
	var invalid *InvalidError
	var badGroup *group.InvalidError
	switch {
	case errors.As(err, &invalid):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", invalid.Reason, fiber.Map{"field": invalid.Field})
	case errors.As(err, &badGroup):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", badGroup.Reason, fiber.Map{"field": "groups"})
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Test account not found")
	case errors.Is(err, ErrAddressTaken):
		return apierror.RefuseWith(c, fiber.StatusConflict, "user_exists", ErrAddressTaken.Error(), fiber.Map{"field": "email"})
	case errors.Is(err, ErrFull):
		return apierror.Refuse(c, fiber.StatusConflict, "test_accounts_full", ErrFull.Error())
	case errors.Is(err, group.ErrFull):
		return apierror.Refuse(c, fiber.StatusConflict, "groups_full", group.ErrFull.Error())
	}
	h.logger.Error("A test accounts request failed", zap.String("path", c.Route().Path), zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The request could not be completed")
}

// List handles GET /api/v1/test-accounts.
func (h *Handler) List(c *fiber.Ctx) error {
	t, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	accounts, err := h.store.List(c.Context(), t.ID)
	if err != nil {
		return h.refuse(c, err)
	}
	return c.JSON(fiber.Map{"test_accounts": accounts})
}

// Put handles PUT /api/v1/test-accounts/:key.
func (h *Handler) Put(c *fiber.Ctx) error {
	t, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var d Description
	if err := c.BodyParser(&d); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	put, changes, err := h.store.Put(c.Context(), t.ID, c.Params("key"), d, t.Settings.AllowsInviting)
	if err != nil {
		return h.refuse(c, err)
	}
	h.record(c, t.ID, put, changes)
	return c.JSON(put)
}

// record writes what a Put did, as the calls that do each part alone would.
func (h *Handler) record(c *fiber.Ctx, tenantID uuid.UUID, put *Account, changes *Changes) {
	if h.audit == nil {
		return
	}
	log := func(action audit.AuditAction, kind, id string, details map[string]any) {
		entry := audit.EntryFromFiber(c, tenantID, action, kind, id)
		for k, v := range details {
			entry.Details[k] = v
		}
		h.audit.LogAsync(entry)
	}
	if changes.Created != nil {
		log(audit.ActionUserCreated, "user", put.UserID.String(), map[string]any{"account_kind": "test"})
	}
	log(audit.ActionUserTestAccountDescribed, "user", put.UserID.String(), map[string]any{"key": put.Key})
	for _, g := range changes.GroupsMade {
		log(audit.ActionGroupCreated, "group", g.ID.String(), map[string]any{audit.DetailGroupName: g.Name, audit.DetailGroupDescription: g.Description})
	}
	member := map[string]any{audit.DetailUserID: put.UserID.String()}
	for _, id := range changes.Joined {
		log(audit.ActionGroupMemberAdded, "group", id.String(), member)
	}
	for _, id := range changes.Left {
		log(audit.ActionGroupMemberRemoved, "group", id.String(), member)
	}
}

// Delete handles DELETE /api/v1/test-accounts/:key.
func (h *Handler) Delete(c *fiber.Ctx) error {
	t, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	id, err := h.store.UserOf(c.Context(), t.ID, c.Params("key"))
	if err != nil {
		return h.refuse(c, err)
	}
	if err := h.remove(c, id); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
