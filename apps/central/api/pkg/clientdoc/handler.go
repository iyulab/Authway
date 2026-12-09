package clientdoc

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

// Handler serves a tenant's policy to its administrator. The route's
// middleware admits only an administrator of the tenant.
type Handler struct {
	store    *Store
	admitter *Admitter
	tenants  TenantFinder
	audit    audit.Service
	logger   *zap.Logger
}

// NewHandler returns a Handler. auditService may be nil.
func NewHandler(store *Store, admitter *Admitter, tenants TenantFinder, auditService audit.Service, logger *zap.Logger) *Handler {
	return &Handler{store: store, admitter: admitter, tenants: tenants, audit: auditService, logger: logger}
}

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

// Get handles GET /api/v1/tenants/:id/client-metadata-policy.
func (h *Handler) Get(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	p, err := h.store.Get(c.Context(), tenantID)
	if err != nil {
		h.logger.Error("Failed to read the client metadata documents a tenant trusts", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to get the policy")
	}
	return c.JSON(p)
}

// Put handles PUT /api/v1/tenants/:id/client-metadata-policy.
func (h *Handler) Put(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var req Policy
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	p, err := h.store.Replace(c.Context(), tenantID, req)
	var invalid *InvalidError
	switch {
	case errors.As(err, &invalid):
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", invalid.Reason)
	case err != nil:
		h.logger.Error("Failed to set the client metadata documents a tenant trusts", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to set the policy")
	}
	turned, changed, err := h.admitter.Apply(c.Context(), tenantID, p)
	if err != nil {
		h.logger.Error("Failed to bring a tenant's document clients in line with its policy", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The policy was set, but its clients could not all be brought in line with it; set it again")
	}
	if h.audit != nil {
		entry := audit.EntryFromFiber(c, tenantID, audit.ActionTenantClientMetadataPolicySet, "client_metadata_policy", tenantID.String())
		entry.Details["prefixes"] = p.Prefixes
		entry.Details["audience"] = len(p.Audience)
		entry.Details["clients_turned_off"] = turned
		entry.Details["clients_changed"] = changed
		h.audit.LogAsync(entry)
	}
	return c.JSON(p)
}
