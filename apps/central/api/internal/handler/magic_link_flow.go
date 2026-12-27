package handler

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/logindomain"
	"authway/apps/central/api/pkg/middleware"
	"authway/apps/central/api/pkg/passwordless"
	"authway/apps/central/api/pkg/user"
	"authway/packages/mail"
)

// nextEmailSent tells the sign-in screen a link is on its way.
const nextEmailSent = "email_sent"

// MagicLinkFlowHandler signs users in to a login flow with an emailed link.
// The link must be opened in the browser that started the sign-in: the
// authorization server ties the flow to that browser.
type MagicLinkFlowHandler struct {
	auth  *AuthHandler
	links passwordless.Service
	guard LinkGuard
	// requests takes the request of a person who has to be approved first.
	requests SignupRequests
}

// ChecksLinksWith has a link redeemed only while its tenant proves the host
// it opens at, and only by a page there or on the deployment's own origins.
func (h *MagicLinkFlowHandler) ChecksLinksWith(g LinkGuard) *MagicLinkFlowHandler {
	h.guard = g
	return h
}

func (h *MagicLinkFlowHandler) checkLink(c *fiber.Ctx, link *passwordless.MagicLink) error {
	if h.guard == nil {
		return nil
	}
	return h.guard.Check(c.Context(), link.TenantID, link.LinkHost, c.Get(fiber.HeaderOrigin), c.BaseURL())
}

func NewMagicLinkFlowHandler(auth *AuthHandler, links passwordless.Service) *MagicLinkFlowHandler {
	return &MagicLinkFlowHandler{auth: auth, links: links}
}

type sendMagicLinkRequest struct {
	Email string `json:"email"`
}

// Send emails a sign-in link for the flow. The tenant comes from the flow's
// client; the caller cannot choose it. An address that may not sign in gets
// the same answer as one that may, and no link.
// POST /api/v1/login-flows/:flow/magic-link
func (h *MagicLinkFlowHandler) Send(c *fiber.Ctx) error {
	flow := flowParam(c)
	var req sendMagicLinkRequest
	if err := c.BodyParser(&req); err != nil || !strings.Contains(req.Email, "@") {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "A valid email address is required.")
	}

	loginReq, err := h.auth.hydraClient.GetLoginRequest(flow)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	cl, err := h.auth.clientService.GetByClientID(loginReq.Client.ClientID)
	if err != nil {
		h.auth.logger.Error("OAuth client is not registered in Authway", zap.String("client_id", loginReq.Client.ClientID), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadRequest, "client_not_registered", "This application is not registered with Authway.")
	}
	if !cl.AllowsSignInMethod("magic_link") {
		return respondSignInMethodNotAllowed(c)
	}

	// From here a request may send an email, so each one counts against the
	// limit — whether or not the address gets one, or the answer would tell.
	// A request refused above sends nothing.
	middleware.IncrementRateLimitOnFailure(c)

	if _, err := h.links.SendMagicLink(cl.TenantID, strings.TrimSpace(req.Email), flow, c.IP(), c.Get("User-Agent"), mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage)), h.auth.loginHostOf(c.Context(), cl, loginReq.RequestURL)); err != nil {
		h.auth.logger.Error("Failed to issue magic link", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The sign-in link could not be issued. Try again shortly.")
	}
	answer := fiber.Map{"next": nextEmailSent, "signup_mode": h.auth.signupModeOf(cl.TenantID)}
	return c.JSON(withSignupContact(answer, h.auth.signupContact, cl.TenantID))
}

type magicLinkTokenRequest struct {
	Token string `json:"token"`
}

// Inspect reports whether a link can still be redeemed, without redeeming it
// — the landing page asks before the user confirms, so a mail scanner that
// opens the page does not use the link up.
// POST /api/v1/magic-links/inspect
func (h *MagicLinkFlowHandler) Inspect(c *fiber.Ctx) error {
	var req magicLinkTokenRequest
	if err := c.BodyParser(&req); err != nil || req.Token == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "token is required")
	}
	link, err := h.links.InspectMagicLink(req.Token)
	if err != nil || link.LoginFlow == "" {
		return c.JSON(fiber.Map{"valid": false, "detail": apierror.Message(err, "This sign-in link is not valid.")})
	}
	if err := h.checkLink(c, link); err != nil {
		return logindomain.RefuseLink(c, err)
	}
	// The flow lets the page tell whether it is the browser that started the
	// sign-in — only that one can finish it with the link; another one shows
	// the code to type there instead.
	return c.JSON(fiber.Map{"valid": true, "email": link.Email, "expires_at": link.ExpiresAt, "flow": link.LoginFlow})
}

// Redeem uses the link up and continues its login flow: signed in, or — for
// a user with a second factor — on to that step.
// POST /api/v1/magic-links/redeem
func (h *MagicLinkFlowHandler) Redeem(c *fiber.Ctx) error {
	var req magicLinkTokenRequest
	if err := c.BodyParser(&req); err != nil || req.Token == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "token is required")
	}
	// Checked before the link is used up: a page that may not redeem it does
	// not spend it either.
	if found, err := h.links.InspectMagicLink(req.Token); err == nil {
		if err := h.checkLink(c, found); err != nil {
			return logindomain.RefuseLink(c, err)
		}
	}
	link, u, err := h.links.VerifyMagicLink(req.Token)
	if errors.Is(err, passwordless.ErrAwaitsApproval) && link.LoginFlow != "" {
		return h.askForApproval(c, invitation.SignupAsk{TenantID: link.TenantID, Email: link.Email}, link.LoginFlow)
	}
	if err != nil {
		h.auth.logger.Warn("Magic link not redeemed", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_link", apierror.Message(err, "This sign-in link is not valid."))
	}
	if link.LoginFlow == "" {
		// Issued before links were tied to a login flow; there is nothing to sign in to.
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_link", "This sign-in link is no longer valid. Start again from the application.")
	}
	h.recordProof(c, link, u)
	return h.auth.firstFactorPassed(c, link.LoginFlow, u, byEmailedLink, false)
}

// recordProof records a sign-in that was also the first proof of the account's
// address and removed ways in added before it; the owner is told from there.
func (h *MagicLinkFlowHandler) recordProof(c *fiber.Ctx, link *passwordless.MagicLink, u *user.User) {
	if link.RemovedEarlierWays {
		h.auth.logUserAudit(c, u, audit.ActionUserEmailVerified, map[string]any{audit.DetailEarlierWaysRemoved: true})
	}
}

type magicLinkCodeRequest struct {
	Code string `json:"code"`
}

// RedeemCode does what Redeem does, for the code the email carries — typed
// into the screen that started the sign-in, when the email was read on
// another device than that screen.
// POST /api/v1/login-flows/:flow/magic-link/code
func (h *MagicLinkFlowHandler) RedeemCode(c *fiber.Ctx) error {
	flow := flowParam(c)
	var req magicLinkCodeRequest
	if err := c.BodyParser(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "code is required")
	}
	link, u, err := h.links.VerifyMagicLinkCode(flow, req.Code)
	if errors.Is(err, passwordless.ErrAwaitsApproval) {
		return h.askForApproval(c, invitation.SignupAsk{TenantID: link.TenantID, Email: link.Email}, flow)
	}
	if err != nil {
		middleware.IncrementRateLimitOnFailure(c)
		h.auth.logger.Warn("Sign-in code not redeemed", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_code", apierror.Message(err, "This code is not valid."))
	}
	h.recordProof(c, link, u)
	return h.auth.firstFactorPassed(c, link.LoginFlow, u, byEmailedLink, false)
}
