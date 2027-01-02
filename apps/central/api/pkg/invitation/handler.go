package invitation

import (
	"authway/apps/central/api/pkg/logindomain"
	"authway/apps/central/api/pkg/tenantscope"
	"context"
	"errors"
	"net/url"
	"strings"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/user"
	"authway/packages/mail"
	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Handler handles invitation HTTP requests
type Handler struct {
	service  Service
	logger   *zap.Logger
	validate *validator.Validate
	// signInWith names the providers an invitation can be accepted with, when
	// the deployment offers any (see SetSignInOffer).
	signInWith func(*Invitation) []string
	// audits records who invited, resent and revoked (RecordTo); nil records
	// nothing.
	audits audit.Service
	// links checks an invitation's token before it is read or accepted
	// (ChecksLinksWith); nil lets every request through.
	links LinkGuard
	// requests are the sign-up requests of tenants that approve each one
	// (AnswersRequests).
	requests *Requests
}

// LinkGuard decides whether a mail link's token may be redeemed, and from
// which page (logindomain.LinkGuard).
type LinkGuard interface {
	Check(ctx context.Context, tenantID uuid.UUID, linkHost, origin, self string) error
}

// ChecksLinksWith has every read and acceptance of an invitation checked
// first: the host its link opens at (Service.OpensLinksAt) must still be its
// tenant's, and the page must be there or the deployment's own.
func (h *Handler) ChecksLinksWith(g LinkGuard) { h.links = g }

func (h *Handler) checkLink(c *fiber.Ctx, inv *Invitation) error {
	if h.links == nil {
		return nil
	}
	return h.links.Check(c.Context(), inv.TenantID, inv.LinkHost, c.Get(fiber.HeaderOrigin), c.BaseURL())
}

// SetSignInOffer says which providers an invitation can be accepted with
// instead of a password; the lookup reports them so the screen can offer them.
func (h *Handler) SetSignInOffer(offer func(*Invitation) []string) { h.signInWith = offer }

// NewHandler creates a new invitation handler
func NewHandler(service Service, logger *zap.Logger) *Handler {
	return &Handler{
		service:  service,
		logger:   logger,
		validate: validator.New(),
	}
}

// RecordTo has the handler record invitations sent, sent again and revoked
// in the audit log — with who did it, which for an administration key or a
// service credential is the only trace: the invitation names at most whom the
// caller said invites.
func (h *Handler) RecordTo(a audit.Service) { h.audits = a }

func (h *Handler) record(c *fiber.Ctx, inv *Invitation, action audit.AuditAction) {
	if h.audits == nil || inv == nil {
		return
	}
	entry := audit.EntryFromFiber(c, inv.TenantID, action, "invitation", inv.ID.String())
	entry.Details["email"] = inv.Email
	if inv.InviterID != nil {
		entry.Details["inviter_id"] = inv.InviterID.String()
	}
	if inv.ConsoleRole != nil {
		entry.Details["console_role"] = *inv.ConsoleRole
		if inv.ConsoleTenantID != nil {
			entry.Details["console_tenant_id"] = inv.ConsoleTenantID.String()
		}
	}
	h.audits.LogAsync(entry)
}

// CreateInvitation creates a new organization invitation
// POST /api/v1/invitations
func (h *Handler) CreateInvitation(c *fiber.Ctx) error {
	tenantID, err := tenantscope.FromRequest(c)
	if err != nil {
		return err
	}

	by, ok := inviterOf(c)
	if !ok {
		return refuseNobody(c)
	}

	var req CreateInvitationRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid request body")
	}

	return h.invite(c, &req, func() (*Invitation, error) { return h.service.Create(tenantID, by, &req) })
}

// InviteToConsole invites into the system tenant with a console role, and
// answers the request. The caller has checked that whoever asks may give it.
func (h *Handler) InviteToConsole(c *fiber.Ctx, systemTenant uuid.UUID, req *CreateInvitationRequest, role ConsoleRole) error {
	by, ok := inviterOf(c)
	if !ok {
		return refuseNobody(c)
	}
	return h.invite(c, req, func() (*Invitation, error) { return h.service.CreateForConsole(systemTenant, by, req, role) })
}

// invite checks req, has create issue the invitation, and answers.
func (h *Handler) invite(c *fiber.Ctx, req *CreateInvitationRequest, create func() (*Invitation, error)) error {
	if refused, err := h.Refused(c, req); refused {
		return err
	}
	invitation, err := create()
	if err != nil {
		h.logger.Warn("Failed to create invitation", zap.Error(err), zap.String("email", req.Email))
		return refuseInvitation(c, err)
	}

	h.record(c, invitation, audit.ActionInvitationCreated)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"invitation": invitation,
		"message":    "invitation sent successfully",
	})
}

// Refused checks what req says, settles the language of the mail, and answers
// when it is refused.
func (h *Handler) Refused(c *fiber.Ctx, req *CreateInvitationRequest) (bool, error) {
	if err := h.validate.Struct(req); err != nil {
		return true, apierror.Invalid(c, err)
	}
	locale, ok := mailLocale(c, req.Locale)
	if !ok {
		return true, refuseLocale(c)
	}
	req.Locale = locale
	return false, nil
}

// inviterOf is who invites with this request; false when nobody signed in does.
func inviterOf(c *fiber.Ctx) (Inviter, bool) {
	// A console account is the inviter, recorded and named in
	// the mail, though it is a user of the system tenant. The admin key
	// has no user behind it and invites as the system actor
	// — a NULL inviter_id, and so does a tenant's service credential (the
	// admin middleware has bound it to its own tenant). A signed-in user of
	// the tenant is its inviter.
	var by Inviter
	isAdminConsole, _ := c.Locals("is_admin_console").(bool)
	if account, ok := c.Locals("actor_id").(uuid.UUID); ok && c.Locals("actor_type") == "console_user" {
		by = Inviter{UserID: &account, Console: true}
	} else if person, ok := c.Locals("user_id").(uuid.UUID); ok {
		by = Inviter{UserID: &person}
	} else if !isAdminConsole && c.Locals("actor_type") != "service_client" {
		return Inviter{}, false
	}
	return by, true
}

func refuseNobody(c *fiber.Ctx) error {
	return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "unauthorized - user_id required")
}

// refuseInvitation answers why an invitation was not made.
func refuseInvitation(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, ErrAlreadyMember):
		return apierror.RefuseWith(c, fiber.StatusConflict, "user_already_member", err.Error(), fiber.Map{"field": "email"})
	case errors.Is(err, user.ErrAddressHeld):
		return apierror.RefuseWith(c, fiber.StatusConflict, "address_held", user.ErrAddressHeld.Error(), fiber.Map{"field": "email"})
	case errors.Is(err, ErrAlreadyInvited):
		return apierror.RefuseWith(c, fiber.StatusConflict, "invitation_already_pending", err.Error(), fiber.Map{"field": "email"})
	case errors.Is(err, ErrTenantNotFound), errors.Is(err, ErrRequestNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrRequestAnswered):
		return apierror.Refuse(c, fiber.StatusConflict, "signup_request_answered", err.Error())
	case errors.Is(err, ErrSignupNotAllowed):
		return apierror.Refuse(c, fiber.StatusConflict, "signup_not_allowed", err.Error())
	case errors.Is(err, ErrAddressNotAllowed):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "email_domain_not_allowed", err.Error(), fiber.Map{"field": "email"})
	case errors.Is(err, ErrUnknownInviter), errors.Is(err, ErrInviterIsCaller):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", err.Error(), fiber.Map{"field": "inviter_id"})
	case errors.Is(err, ErrUnknownClient):
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "unknown_client", err.Error(), fiber.Map{"field": "client_id"})
	}
	var pub *apierror.Public
	if errors.As(err, &pub) {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", pub.Error())
	}
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "failed to create invitation")
}

// ListInvitations lists all invitations for the tenant
// GET /api/v1/invitations
func (h *Handler) ListInvitations(c *fiber.Ctx) error {
	tenantID, err := tenantscope.FromRequest(c)
	if err != nil {
		return err
	}

	status := InvitationStatus(c.Query("status"))
	switch status {
	case "", StatusPending, StatusAccepted, StatusExpired, StatusRevoked:
	default:
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "status must be one of pending, accepted, expired, revoked")
	}
	limit := c.QueryInt("limit", 20)
	switch {
	case limit < 1:
		limit = 20
	case limit > 100:
		// A page holds at most 100; asking for more gets the most, not the default.
		limit = 100
	}
	offset := c.QueryInt("offset", 0)
	if offset < 0 {
		offset = 0
	}

	invitations, total, err := h.service.ListByTenant(tenantID, status, limit, offset)
	if err != nil {
		h.logger.Error("Failed to list invitations", zap.Error(err), zap.String("tenant_id", tenantID.String()))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "failed to list invitations")
	}

	return c.JSON(fiber.Map{
		"invitations": invitations,
		"total":       total,
		"limit":       limit,
		"offset":      offset,
	})
}

// admit refuses, as not found, an invitation of another tenant than the
// request names. A missing invitation is left to the caller's own answer.
func (h *Handler) admit(c *fiber.Ctx, id uuid.UUID) error {
	invitation, err := h.service.GetByID(id)
	if err != nil {
		return nil
	}
	return tenantscope.Admit(c, invitation.TenantID, "invitation not found")
}

// GetInvitation gets an invitation by ID
// GET /api/v1/invitations/:id
func (h *Handler) GetInvitation(c *fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid invitation ID")
	}
	if err := h.admit(c, id); err != nil {
		return err
	}

	invitation, err := h.service.GetByID(id)
	if err != nil {
		return h.refuseByID(c, err, "failed to get invitation")
	}

	return c.JSON(fiber.Map{"invitation": invitation})
}

// GetInvitationByToken gets invitation details by token (public endpoint)
// GET /api/v1/invitations/token/:token
func (h *Handler) GetInvitationByToken(c *fiber.Ctx) error {
	// Fiber hands back path params exactly as they appear in the URL — it does
	// not percent-decode them. Invitation tokens are base64 and end in "=",
	// which any correct client encodes as %3D, so the raw param never matched
	// and every invitation opened from an email reported "not found". Decoding
	// here (rather than flipping Fiber's global UnescapePath) keeps the change
	// to the one route that carries an opaque token in its path.
	token := c.Params("token")
	if decoded, err := url.PathUnescape(token); err == nil {
		token = decoded
	}
	if token == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "token is required")
	}

	invitation, err := h.service.GetByToken(token)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "invalid_token", "invitation not found or expired")
	}
	if err := h.checkLink(c, invitation); err != nil {
		return logindomain.RefuseLink(c, err)
	}

	if !invitation.CanBeAccepted() {
		status := "invalid"
		if invitation.IsExpired() {
			status = "expired"
		} else {
			status = string(invitation.Status)
		}
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invitation_not_acceptable", "invitation cannot be accepted", fiber.Map{"invitation_status": status})
	}

	var signInWith []string
	if h.signInWith != nil {
		signInWith = h.signInWith(invitation)
	}
	return c.JSON(fiber.Map{
		"invitation": InvitationResponse{
			ID:          invitation.ID.String(),
			TenantName:  invitation.TenantName,
			InviterName: invitation.InviterName,
			Email:       invitation.Email,
			Message:     invitation.Message,
			ExpiresAt:   invitation.ExpiresAt,
			Client:      invitation.App,
			SignInWith:  signInWith,
		},
		"password_min_length": h.service.PasswordMinLength(invitation.TenantID),
	})
}

// AcceptInvitation accepts an invitation
// POST /api/v1/invitations/accept
func (h *Handler) AcceptInvitation(c *fiber.Ctx) error {
	var req AcceptInvitationRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid request body")
	}

	if req.Token == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "token is required")
	}

	// The link's host must still be the tenant's and the page one it may
	// come from. A token that matches nothing is left to Accept to refuse.
	if h.links != nil {
		if inv, err := h.service.GetByToken(req.Token); err == nil {
			if err := h.checkLink(c, inv); err != nil {
				return logindomain.RefuseLink(c, err)
			}
		}
	}

	// Check if user is already logged in
	var userID *uuid.UUID
	if userIDStr := c.Locals("user_id"); userIDStr != nil {
		if id, err := uuid.Parse(userIDStr.(string)); err == nil {
			userID = &id
		}
	}

	accepted, err := h.service.Accept(req.Token, userID, req.Name, req.Password)
	if err != nil {
		h.logger.Warn("Failed to accept invitation", zap.Error(err), zap.Int("token_length", len(req.Token)))
		var refusedPassword *user.PasswordError
		if errors.As(err, &refusedPassword) {
			return apierror.RefuseWith(c, fiber.StatusBadRequest, refusedPassword.Code(), refusedPassword.Error(), fiber.Map{"min_length": refusedPassword.MinLength})
		}
		if errors.Is(err, ErrAddressNotAllowed) {
			return apierror.Refuse(c, fiber.StatusBadRequest, "email_domain_not_allowed", err.Error())
		}
		return apierror.Refuse(c, fiber.StatusBadRequest, "invitation_not_accepted", apierror.Message(err, "failed to accept invitation"))
	}

	h.logger.Info("Invitation accepted", zap.String("user_id", accepted.ID.String()), zap.String("email", accepted.Email))
	return c.JSON(fiber.Map{
		"message": "invitation accepted successfully",
		"user": fiber.Map{
			"id":    accepted.ID.String(),
			"email": accepted.Email,
		},
	})
}

// RevokeInvitation revokes a pending invitation
// DELETE /api/v1/invitations/:id
func (h *Handler) RevokeInvitation(c *fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid invitation ID")
	}
	if err := h.admit(c, id); err != nil {
		return err
	}
	return h.revoke(c, id)
}

// ListConsoleInvitations handles GET /api/v1/console/invitations, for the
// platform: an operator's account reaches the system tenant's own invitations
// only through support access.
func (h *Handler) ListConsoleInvitations(c *fiber.Ctx) error {
	invitations, err := h.service.ListForConsole()
	if err != nil {
		return h.refuseByID(c, err, "failed to list invitations")
	}
	return c.JSON(fiber.Map{"invitations": invitations})
}

// RevokeConsoleInvitation handles DELETE /api/v1/console/invitations/:id, for
// the platform. An invitation that gives no console role is not found here.
func (h *Handler) RevokeConsoleInvitation(c *fiber.Ctx) error {
	return h.ofConsole(c, h.revoke)
}

// ResendConsoleInvitation handles POST /api/v1/console/invitations/:id/resend,
// for the platform. Only an open invitation is sent again: one accepted or
// taken back since somebody looked is not made anew.
func (h *Handler) ResendConsoleInvitation(c *fiber.Ctx) error { return h.ofConsole(c, h.resend) }

// ofConsole does what do does to the invitation the path names, if it gives a
// console role.
func (h *Handler) ofConsole(c *fiber.Ctx, do func(*fiber.Ctx, uuid.UUID) error) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid invitation ID")
	}
	inv, err := h.service.GetByID(id)
	if err == nil && inv.ConsoleRole == nil {
		err = ErrNotFound
	}
	if err != nil {
		return h.refuseByID(c, err, "failed to get invitation")
	}
	return do(c, id)
}

func (h *Handler) revoke(c *fiber.Ctx, id uuid.UUID) error {
	if err := h.service.Revoke(id); err != nil {
		h.logger.Warn("Failed to revoke invitation", zap.Error(err), zap.String("invitation_id", id.String()))
		return h.refuseByID(c, err, "failed to revoke invitation")
	}
	if inv, err := h.service.GetByID(id); err == nil {
		h.record(c, inv, audit.ActionInvitationRevoked)
	}

	return c.JSON(fiber.Map{"message": "invitation revoked"})
}

// ResendInvitation resends an invitation email
// POST /api/v1/invitations/:id/resend
func (h *Handler) ResendInvitation(c *fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid invitation ID")
	}
	if err := h.admit(c, id); err != nil {
		return err
	}

	return h.resend(c, id)
}

func (h *Handler) resend(c *fiber.Ctx, id uuid.UUID) error {
	// The body is optional: a resend without one is written in the language
	// the request asks for.
	var req ResendInvitationRequest
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "invalid request body")
		}
		if err := h.validate.Struct(&req); err != nil {
			return apierror.Invalid(c, err)
		}
	}
	locale, ok := mailLocale(c, req.Locale)
	if !ok {
		return refuseLocale(c)
	}

	if err := h.service.Resend(id, locale); err != nil {
		h.logger.Warn("Failed to resend invitation", zap.Error(err), zap.String("invitation_id", id.String()))
		return h.refuseByID(c, err, "failed to resend invitation")
	}
	if inv, err := h.service.GetByID(id); err == nil {
		h.record(c, inv, audit.ActionInvitationResent)
	}

	return c.JSON(fiber.Map{"message": "invitation resent"})
}

// mailLocale is the language an invitation email is written in: the one the
// call names, else the one its Accept-Language asks for, else English. The
// second answer is false when the call names a language there is nothing
// written in.
func mailLocale(c *fiber.Ctx, named string) (string, bool) {
	if strings.TrimSpace(named) == "" {
		return mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage)), true
	}
	return mail.Pick(named)
}

// refuseLocale answers a call that named a language there is no email in.
func refuseLocale(c *fiber.Ctx) error {
	return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request",
		"locale must be one of: "+strings.Join(mail.Locales(), ", "), fiber.Map{"field": "locale"})
}

// refuseByID answers a failed lookup or state change of one invitation.
func (h *Handler) refuseByID(c *fiber.Ctx, err error, fallback string) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrNotPending):
		return apierror.Refuse(c, fiber.StatusConflict, "invitation_not_pending", err.Error())
	}
	h.logger.Error(fallback, zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", fallback)
}

// RegisterRoutes registers invitation routes
// adminMiddleware checks the admin credential and settles the tenant.
// acceptLimit bounds how often one address may redeem an invitation.
// sendLimit bounds the invitation mail sent (creating and resending).
func (h *Handler) RegisterRoutes(app fiber.Router, acceptLimit, adminMiddleware, sendLimit fiber.Handler) {
	// Public endpoints (no auth required)
	public := app.Group("/invitations")
	public.Get("/token/:token", h.GetInvitationByToken)
	public.Post("/accept", acceptLimit, h.AcceptInvitation)

	protected := app.Group("/invitations", adminMiddleware)
	protected.Post("/", sendLimit, h.CreateInvitation)
	protected.Get("/", h.ListInvitations)
	protected.Get("/:id", h.GetInvitation)
	protected.Delete("/:id", h.RevokeInvitation)
	protected.Post("/:id/resend", sendLimit, h.ResendInvitation)

	// Who may invite answers those who ask.
	requests := app.Group("/signup-requests", adminMiddleware)
	requests.Get("/", h.ListRequests)
	requests.Get("/:id", h.GetRequest)
	requests.Post("/:id/approve", sendLimit, h.ApproveRequest)
	requests.Post("/:id/refuse", h.RefuseRequest)
}
