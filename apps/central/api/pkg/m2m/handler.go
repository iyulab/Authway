package m2m

import (
	"errors"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/tenant"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// TenantFinder finds the tenant a request names.
type TenantFinder interface {
	GetTenantByID(id uuid.UUID) (*tenant.Tenant, error)
}

// Handler serves what a tenant allows to an administrator. The route's
// middleware authenticates the caller and admits only an administrator of the
// tenant: a service credential issues within what is registered here and never
// changes it.
type Handler struct {
	service Service
	tenants TenantFinder
	audit   audit.Service
	logger  *zap.Logger
}

// NewHandler returns a Handler. auditService may be nil.
func NewHandler(service Service, tenants TenantFinder, auditService audit.Service, logger *zap.Logger) *Handler {
	return &Handler{service: service, tenants: tenants, audit: auditService, logger: logger}
}

// tenantOf resolves the tenant the path names. The route's own middleware
// (RequireOwnerOf) has admitted the caller for it already, as for the other
// routes that name a tenant in their path.
func (h *Handler) tenantOf(c *fiber.Ctx) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, apierror.Reject(fiber.StatusBadRequest, "invalid_request", "Invalid tenant ID")
	}
	if _, err := h.tenants.GetTenantByID(id); err != nil {
		return uuid.Nil, apierror.Reject(fiber.StatusNotFound, "not_found", "Tenant not found")
	}
	return id, nil
}

// Get handles GET /api/v1/tenants/:id/m2m-policy.
func (h *Handler) Get(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	doc, err := h.service.Get(c.Context(), tenantID)
	if err != nil {
		h.logger.Error("Failed to read what a tenant allows for machine-to-machine clients", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to get the policy")
	}
	return c.JSON(doc)
}

// Put handles PUT /api/v1/tenants/:id/m2m-policy.
func (h *Handler) Put(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var req Document
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	doc, err := h.service.Replace(c.Context(), tenantID, req)
	var invalid *InvalidError
	switch {
	case errors.As(err, &invalid):
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", invalid.Reason)
	case err != nil:
		h.logger.Error("Failed to set what a tenant allows for machine-to-machine clients", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to set the policy")
	}
	h.log(c, tenantID, doc)
	return c.JSON(doc)
}

// log records the change: how many APIs are registered and the limits, not
// their names — the document itself is what GET shows.
func (h *Handler) log(c *fiber.Ctx, tenantID uuid.UUID, doc Document) {
	if h.audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, audit.ActionTenantM2MPolicySet, "m2m_policy", tenantID.String())
	entry.Details["resources"] = len(doc.Resources)
	entry.Details["max_clients"] = doc.MaxClients
	entry.Details["max_lifetime_seconds"] = doc.MaxLifetimeSeconds
	h.audit.LogAsync(entry)
}
