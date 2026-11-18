package m2m

import (
	"errors"
	"strconv"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/tenantscope"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// ClientHandler serves a tenant's machine-to-machine clients to an
// administrator or to the tenant's service credential (scope
// admin.m2m-clients:write). The route's middleware authenticates the caller; a
// service credential acts on its own tenant only, and an administrator names
// the tenant as everywhere else (X-Tenant-ID).
type ClientHandler struct {
	issuer  Issuer
	tenants TenantFinder
	audit   audit.Service
	logger  *zap.Logger
}

// NewClientHandler returns a ClientHandler. auditService may be nil.
func NewClientHandler(issuer Issuer, tenants TenantFinder, auditService audit.Service, logger *zap.Logger) *ClientHandler {
	return &ClientHandler{issuer: issuer, tenants: tenants, audit: auditService, logger: logger}
}

func (h *ClientHandler) tenantOf(c *fiber.Ctx) (uuid.UUID, error) {
	id, err := tenantscope.FromRequest(c)
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := h.tenants.GetTenantByID(id); err != nil {
		return uuid.Nil, apierror.Reject(fiber.StatusNotFound, "not_found", "Tenant not found")
	}
	return id, nil
}

// refuse answers an error of the issuer in the API's shape; handled is false
// for one that is the server's.
func (h *ClientHandler) refuse(c *fiber.Ctx, err error, what string) error {
	var (
		invalid    *InvalidError
		notAllowed *NotAllowedError
		limit      *LimitError
	)
	switch {
	case errors.As(err, &invalid):
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", invalid.Reason)
	case errors.As(err, &notAllowed):
		return apierror.Refuse(c, fiber.StatusForbidden, "not_allowed", notAllowed.Reason)
	case errors.As(err, &limit):
		return apierror.Refuse(c, fiber.StatusConflict, "m2m_client_limit", limit.Error())
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Machine-to-machine client not found")
	}
	h.logger.Error("Failed to "+what, zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to "+what)
}

// Issue handles POST /api/v1/m2m-clients.
func (h *ClientHandler) Issue(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var req IssueRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	var issuedBy *uuid.UUID
	if id, ok := c.Locals("service_client_id").(uuid.UUID); ok {
		issuedBy = &id
	}
	row, creds, err := h.issuer.Issue(c.Context(), tenantID, issuedBy, req)
	if err != nil {
		return h.refuse(c, err, "issue the client")
	}
	h.log(c, tenantID, audit.ActionM2MClientIssued, row, map[string]any{
		"audiences": len(row.Audience), "scopes": len(row.Scopes), "metadata_keys": len(row.Metadata),
	})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"client": row.View(), "credentials": creds})
}

// List handles GET /api/v1/m2m-clients.
func (h *ClientHandler) List(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	limit, err := strconv.Atoi(c.Query("limit", "20"))
	switch {
	case err != nil || limit < 1:
		limit = 20
	case limit > 100:
		limit = 100
	}
	offset, err := strconv.Atoi(c.Query("offset", "0"))
	if err != nil || offset < 0 {
		offset = 0
	}
	rows, total, err := h.issuer.List(c.Context(), tenantID, limit, offset)
	if err != nil {
		return h.refuse(c, err, "list the clients")
	}
	views := make([]ClientView, 0, len(rows))
	for i := range rows {
		views = append(views, rows[i].View())
	}
	return c.JSON(fiber.Map{"clients": views, "total": total, "limit": limit, "offset": offset})
}

// Get handles GET /api/v1/m2m-clients/:id.
func (h *ClientHandler) Get(c *fiber.Ctx) error {
	tenantID, id, err := h.target(c)
	if err != nil {
		return err
	}
	row, err := h.issuer.Get(c.Context(), tenantID, id)
	if err != nil {
		return h.refuse(c, err, "read the client")
	}
	return c.JSON(row.View())
}

// Revoke handles DELETE /api/v1/m2m-clients/:id.
func (h *ClientHandler) Revoke(c *fiber.Ctx) error {
	tenantID, id, err := h.target(c)
	if err != nil {
		return err
	}
	row, err := h.issuer.Get(c.Context(), tenantID, id)
	if err != nil {
		return h.refuse(c, err, "revoke the client")
	}
	if err := h.issuer.Revoke(c.Context(), tenantID, id); err != nil {
		return h.refuse(c, err, "revoke the client")
	}
	h.log(c, tenantID, audit.ActionM2MClientRevoked, row, nil)
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *ClientHandler) target(c *fiber.Ctx) (uuid.UUID, uuid.UUID, error) {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, uuid.Nil, apierror.Reject(fiber.StatusBadRequest, "invalid_request", "Invalid client ID")
	}
	return tenantID, id, nil
}

// log records what happened to a client: its identity and the sizes of what it
// carries, never the secret or the metadata's values.
func (h *ClientHandler) log(c *fiber.Ctx, tenantID uuid.UUID, action audit.AuditAction, row *Client, details map[string]any) {
	if h.audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, action, "m2m_client", row.ID.String())
	entry.Details["client_id"] = row.HydraClientID
	for k, v := range details {
		entry.Details[k] = v
	}
	h.audit.LogAsync(entry)
}
