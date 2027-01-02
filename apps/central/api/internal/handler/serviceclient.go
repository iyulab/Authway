package handler

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/serviceclient"
)

type ServiceClientHandler struct {
	service   serviceclient.Service
	logger    *zap.Logger
	validator *validator.Validate
	audit     audit.Service
}

func NewServiceClientHandler(service serviceclient.Service, logger *zap.Logger, auditService audit.Service) *ServiceClientHandler {
	return &ServiceClientHandler{service: service, logger: logger, validator: validator.New(), audit: auditService}
}

// Create provisions a new service_client credential for the tenant in the
// :id URL parameter. Admin-only: this endpoint mints new machine-to-machine
// credentials, so it stays behind the same admin authentication as tenant
// management, never the scoped authentication those credentials themselves
// use.
func (h *ServiceClientHandler) Create(c *fiber.Ctx) error {
	tenantID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid tenant ID")
	}

	var req serviceclient.CreateServiceClientRequest
	// JSON only: another kind of body would lose what the credential is held to.
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	if err := h.validator.Struct(&req); err != nil {
		return apierror.Invalid(c, err)
	}

	sc, creds, err := h.service.Create(tenantID, &req)
	switch {
	case errors.Is(err, serviceclient.ErrScopeNotAllowed):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_scope", err.Error(), fiber.Map{"field": "scopes"})
	case errors.Is(err, serviceclient.ErrUnknownApplication), errors.Is(err, serviceclient.ErrNotHeldToOne):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", err.Error(), fiber.Map{"field": "application_id"})
	case errors.Is(err, serviceclient.ErrTenantNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Tenant not found or inactive")
	case err != nil:
		h.logger.Error("Failed to create service client", zap.Error(err), zap.String("tenant_id", tenantID.String()))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The service client could not be created. Try again shortly.")
	}

	if h.audit != nil {
		entry := audit.EntryFromFiber(c, tenantID, audit.ActionServiceClientCreated, "service_client", sc.ID.String())
		entry.Details["hydra_client_id"] = creds.ClientID
		entry.Details["name"] = sc.Name
		entry.Details["scopes"] = []string(sc.GrantedScopes)
		if sc.ApplicationID != nil {
			entry.Details["application_id"] = sc.ApplicationID.String()
		}
		h.audit.LogAsync(entry)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message":        "Service client created successfully",
		"service_client": sc,
		"credentials":    creds,
	})
}

// List returns the tenant's service_client credentials, paginated. Never
// includes a secret — ServiceClient carries none; Create is the only place
// the raw secret is ever exposed, exactly once.
// Admin-only, for the same reason as Create.
func (h *ServiceClientHandler) List(c *fiber.Ctx) error {
	tenantID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid tenant ID")
	}

	limit, err := strconv.Atoi(c.Query("limit", "20"))
	switch {
	case err != nil || limit < 1:
		limit = 20
	case limit > 100:
		// A page holds at most 100; asking for more gets the most, not the default.
		limit = 100
	}
	offset, err := strconv.Atoi(c.Query("offset", "0"))
	if err != nil || offset < 0 {
		offset = 0
	}

	scs, total, err := h.service.ListByTenant(tenantID, limit, offset)
	if err != nil {
		h.logger.Error("Failed to list service clients", zap.Error(err), zap.String("tenant_id", tenantID.String()))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to retrieve service clients")
	}

	return c.JSON(fiber.Map{
		"service_clients": scs,
		"total":           total,
		"limit":           limit,
		"offset":          offset,
	})
}

// Revoke revokes the service_client identified by :service_client_id, scoped
// to the tenant in :id — a service_client belonging to a different tenant is
// reported not-found rather than revoked.
// Admin-only, for the same reason as Create.
func (h *ServiceClientHandler) Revoke(c *fiber.Ctx) error {
	tenantID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid tenant ID")
	}

	id, err := uuid.Parse(c.Params("service_client_id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid service client ID")
	}

	if err := h.service.Revoke(tenantID, id); err != nil {
		if errors.Is(err, serviceclient.ErrNotFound) {
			return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Service client not found")
		}
		h.logger.Error("Failed to revoke service client", zap.Error(err), zap.String("id", id.String()), zap.String("tenant_id", tenantID.String()))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The service client could not be revoked. Try again shortly.")
	}

	if h.audit != nil {
		h.audit.LogAsync(audit.EntryFromFiber(c, tenantID, audit.ActionServiceClientRevoked, "service_client", id.String()))
	}

	return c.JSON(fiber.Map{"message": "Service client revoked successfully"})
}
