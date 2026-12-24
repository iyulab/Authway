package invitation

import (
	"context"
	"errors"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/tenantscope"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// AnswersRequests serves the sign-up requests next to the invitations: whoever
// may invite answers them.
func (h *Handler) AnswersRequests(r *Requests) { h.requests = r }

// Ask makes a sign-up request of someone who proved their address on the way
// in with c, and records it, which sends signup.requested. A request that could
// not be made is logged: what the person is told does not depend on it.
func (h *Handler) Ask(c *fiber.Ctx, ask SignupAsk) {
	req, err := h.requests.Ask(c.Context(), ask)
	if err != nil {
		h.logger.Error("Failed to make a sign-up request", zap.String("tenant_id", ask.TenantID.String()), zap.Error(err))
		return
	}
	if req == nil {
		return
	}
	h.recordRequest(c, req, audit.ActionSignupRequested)
}

func (h *Handler) recordRequest(c *fiber.Ctx, req *SignupRequest, action audit.AuditAction) {
	if h.audits == nil {
		return
	}
	entry := audit.EntryFromFiber(c, req.TenantID, action, "signup_request", req.ID.String())
	entry.Details["email"] = req.Email
	h.audits.LogAsync(entry)
}

// ListRequests lists the requests that wait, the oldest first.
// GET /api/v1/signup-requests
func (h *Handler) ListRequests(c *fiber.Ctx) error {
	tenantID, err := tenantscope.FromRequest(c)
	if err != nil {
		return err
	}
	limit, offset := c.QueryInt("limit", 20), max(c.QueryInt("offset", 0), 0)
	if limit < 1 {
		limit = 20
	}
	limit = min(limit, 100)
	reqs, total, err := h.requests.List(c.Context(), tenantID, limit, offset)
	if err != nil {
		return h.requestFailed(c, "list sign-up requests", err)
	}
	return c.JSON(fiber.Map{"signup_requests": reqs, "total": total, "limit": limit, "offset": offset})
}

// GetRequest reads one request, in whatever state.
// GET /api/v1/signup-requests/:id
func (h *Handler) GetRequest(c *fiber.Ctx) error {
	return h.onRequest(c, "read a sign-up request", func(tenantID, id uuid.UUID) error {
		req, err := h.requests.Get(c.Context(), tenantID, id)
		if err != nil {
			return err
		}
		return c.JSON(fiber.Map{"signup_request": req})
	})
}

// ApproveRequest answers a request yes, with an invitation: the same as
// inviting, for the one who does it and in the audit log.
// POST /api/v1/signup-requests/:id/approve
func (h *Handler) ApproveRequest(c *fiber.Ctx) error {
	by, ok := inviterOf(c)
	if !ok {
		return refuseNobody(c)
	}
	var body ApproveSignupRequest
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&body); err != nil {
			return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid request body")
		}
		if err := h.validate.Struct(&body); err != nil {
			return apierror.Invalid(c, err)
		}
	}
	if body.Locale != "" {
		locale, ok := mailLocale(c, body.Locale)
		if !ok {
			return refuseLocale(c)
		}
		body.Locale = locale
	}
	return h.onRequest(c, "approve a sign-up request", func(tenantID, id uuid.UUID) error {
		invitation, err := h.service.Approve(tenantID, id, by, &body)
		if err != nil {
			return err
		}
		h.record(c, invitation, audit.ActionInvitationCreated)
		return c.Status(fiber.StatusCreated).JSON(fiber.Map{"invitation": invitation, "message": "invitation sent successfully"})
	})
}

// RefuseRequest answers a request no. The person is not told.
// POST /api/v1/signup-requests/:id/refuse
func (h *Handler) RefuseRequest(c *fiber.Ctx) error {
	return h.onRequest(c, "refuse a sign-up request", func(tenantID, id uuid.UUID) error {
		req, err := h.requests.Refuse(c.Context(), tenantID, id)
		if err != nil {
			return err
		}
		h.recordRequest(c, req, audit.ActionSignupRefused)
		return c.JSON(fiber.Map{"message": "sign-up request refused"})
	})
}

// onRequest runs act on the request the path names, in the tenant the caller
// may reach, and answers what it refuses.
func (h *Handler) onRequest(c *fiber.Ctx, what string, act func(tenantID, id uuid.UUID) error) error {
	tenantID, err := tenantscope.FromRequest(c)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid sign-up request ID")
	}
	if err := act(tenantID, id); err != nil {
		return h.requestFailed(c, what, err)
	}
	return nil
}

func (h *Handler) requestFailed(c *fiber.Ctx, what string, err error) error {
	var pub *apierror.Public
	if !errors.As(err, &pub) {
		h.logger.Error("Failed to "+what, zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "This could not be done. Try again shortly.")
	}
	return refuseInvitation(c, err)
}

// MaintainRequests ends requests that ran out and tells of ones that wait.
func (h *Handler) MaintainRequests(ctx context.Context) {
	if err := h.requests.ExpireAndTell(ctx); err != nil {
		h.logger.Error("Failed to look after the sign-up requests", zap.Error(err))
	}
}
