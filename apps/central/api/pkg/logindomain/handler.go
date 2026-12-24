package logindomain

import (
	"context"
	"errors"
	"time"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// TenantFinder finds the tenant a request names.
type TenantFinder interface {
	GetTenantByID(id uuid.UUID) (*tenant.Tenant, error)
}

// Handler serves a tenant's login domains to its administrator. The route's
// middleware admits only an administrator of the tenant.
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

func (h *Handler) tenantOf(c *fiber.Ctx) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, apierror.Reject(fiber.StatusBadRequest, "invalid_request", "Invalid tenant ID")
	}
	t, err := h.tenants.GetTenantByID(id)
	if err != nil {
		return uuid.Nil, apierror.Reject(fiber.StatusNotFound, "not_found", "Tenant not found")
	}
	// Operators sign in with accounts of the system tenant, and whoever holds a
	// login domain's DNS can show them a password screen there. So the hosts of
	// that tenant are the platform's to name, whatever role a caller holds in it.
	if t.IsSystem {
		if s, _ := tenantscope.ScopeOf(c); !s.IsPlatform() {
			return uuid.Nil, apierror.Reject(fiber.StatusForbidden, "insufficient_scope", "Only an operator manages the login domains of the console accounts' tenant")
		}
	}
	return id, nil
}

func (h *Handler) record(c *fiber.Ctx, tenantID uuid.UUID, action audit.AuditAction, host string) {
	if h.audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, action, "login_domain", host)
	h.audit.LogAsync(entry)
}

// List handles GET /api/v1/tenants/:id/login-domains.
func (h *Handler) List(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	domains, err := h.store.List(c.Context(), tenantID)
	if err != nil {
		h.logger.Error("Failed to list login domains", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to list login domains")
	}
	return c.JSON(fiber.Map{"login_domains": h.views(c.Context(), domains)})
}

// siteWait is how long a request waits for the login screen's hosting; what it
// leaves undone the next Reconcile does.
const siteWait = 10 * time.Second

// views describes domains to their administrator, with how the deployment's
// hosting stands for each.
func (h *Handler) views(ctx context.Context, domains []Domain) []View {
	ctx, cancel := context.WithTimeout(ctx, siteWait)
	defer cancel()
	hosting := h.store.hosting.Views(ctx, domains)
	out := make([]View, 0, len(domains))
	for i := range domains {
		v := ViewOf(&domains[i])
		if stands, ok := hosting[v.Host]; ok {
			v.Hosting = &stands
		}
		out = append(out, v)
	}
	return out
}

// settle has the hosting follow a proof that has just come or gone.
func (h *Handler) settle(ctx context.Context, host string) {
	ctx, cancel := context.WithTimeout(ctx, siteWait)
	defer cancel()
	h.store.hosting.Settle(ctx, host)
}

func refuseFull(c *fiber.Ctx) error {
	return apierror.Refuse(c, fiber.StatusConflict, "login_domains_full", "No more login domains can be served: remove one that is not used, or ask the deployment's operator")
}

// AddRequest is the body of POST /api/v1/tenants/:id/login-domains.
type AddRequest struct {
	Host string `json:"host"`
}

// Add handles POST /api/v1/tenants/:id/login-domains.
func (h *Handler) Add(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	var req AddRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	d, err := h.store.Register(c.Context(), tenantID, req.Host)
	var invalid *InvalidError
	switch {
	case errors.As(err, &invalid):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_host", invalid.Reason, fiber.Map{"field": "host"})
	case errors.Is(err, ErrTaken):
		return apierror.Refuse(c, fiber.StatusConflict, "host_taken", "Another tenant proved it controls the host")
	case errors.Is(err, ErrFull):
		return refuseFull(c)
	case err != nil:
		h.logger.Error("Failed to register a login domain", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to register the host")
	}
	h.record(c, tenantID, audit.ActionTenantLoginDomainAdded, d.Host)
	return c.Status(fiber.StatusCreated).JSON(h.views(c.Context(), []Domain{*d})[0])
}

// Verify handles POST /api/v1/tenants/:id/login-domains/:host/verify.
func (h *Handler) Verify(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	d, err := h.store.Verify(c.Context(), tenantID, c.Params("host"))
	switch {
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "The tenant has no such login domain")
	case errors.Is(err, ErrTaken):
		return apierror.Refuse(c, fiber.StatusConflict, "host_taken", "Another tenant proved it controls the host")
	case errors.Is(err, ErrFull):
		return refuseFull(c)
	case errors.Is(err, ErrNotProved):
		h.settle(c.Context(), d.Host)
		return apierror.Refuse(c, fiber.StatusConflict, "not_proved",
			"No TXT record at "+ChallengePrefix+d.Host+" holds the challenge; publish it and verify again")
	case err != nil:
		h.logger.Warn("Failed to read a login domain's proof", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadGateway, "lookup_failed", "The host's DNS could not be read; try again")
	}
	h.record(c, tenantID, audit.ActionTenantLoginDomainProved, d.Host)
	h.settle(c.Context(), d.Host)
	return c.JSON(h.views(c.Context(), []Domain{*d})[0])
}

// Remove handles DELETE /api/v1/tenants/:id/login-domains/:host.
func (h *Handler) Remove(c *fiber.Ctx) error {
	tenantID, err := h.tenantOf(c)
	if err != nil {
		return err
	}
	host := c.Params("host")
	if normal, err := NormalizeHost(host); err == nil {
		host = normal
	}
	switch err := h.store.Remove(c.Context(), tenantID, host); {
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "The tenant has no such login domain")
	case err != nil:
		h.logger.Error("Failed to remove a login domain", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to remove the host")
	}
	h.record(c, tenantID, audit.ActionTenantLoginDomainRemoved, host)
	h.settle(c.Context(), host)
	return c.SendStatus(fiber.StatusNoContent)
}

// RefuseLink answers a request whose mail-link token may not be redeemed
// (LinkGuard.Check): 403 link_lapsed when the host the link opens at is no
// longer the tenant's, 403 origin_not_allowed for a page on another host.
func RefuseLink(c *fiber.Ctx, err error) error {
	if errors.Is(err, ErrLinkLapsed) {
		return apierror.Refuse(c, fiber.StatusForbidden, "link_lapsed", "the address this link opens at is no longer the application's: ask for a new link")
	}
	return apierror.Refuse(c, fiber.StatusForbidden, "origin_not_allowed", "this page may not use the link: open it from the mail")
}
