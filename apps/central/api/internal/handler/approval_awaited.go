package handler

import (
	"net/url"
	"strings"

	"authway/apps/central/api/internal/service/social"
	"authway/apps/central/api/pkg/invitation"
	"authway/packages/mail"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

// nextApprovalAwaited tells the sign-in screen that the person asked for an
// account and somebody has to approve it.
const nextApprovalAwaited = "approval_awaited"

// msgAwaitsApproval is what the application is told of a sign-in that ended in
// a request.
const msgAwaitsApproval = "An administrator of the organization has to approve this person first. The request was passed on."

// SignupRequests makes the request of someone who proved their address in a
// tenant that approves each person (invitation.Handler).
type SignupRequests interface {
	Ask(c *fiber.Ctx, ask invitation.SignupAsk)
}

// ApprovalAwaited ends a sign-in whose person has to wait for an approval, when
// they go back to the application: it is told why nobody signed in. The request
// is made by then, so this changes nothing about it.
// POST /api/v1/login-flows/:flow/approval-awaited
func (h *AuthHandler) ApprovalAwaited(c *fiber.Ctx) error {
	resp, err := h.hydraClient.RejectLoginRequest(flowParam(c), "access_denied", msgAwaitsApproval)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": resp.RedirectTo})
}

// PassesOnRequests has a first sign-in that needs an approval make its request.
func (s *SocialHandler) PassesOnRequests(r SignupRequests) { s.requests = r }

// askForApproval makes the request of a person whose provider verified their
// address, and shows them that they have to wait.
func (s *SocialHandler) askForApproval(c *fiber.Ctx, provider, clientID, flow string, person *social.AwaitsApproval) error {
	if s.requests != nil {
		s.requests.Ask(c, invitation.SignupAsk{
			TenantID: s.tenantOfClient(clientID), Email: person.Email, Name: person.Name, ClientID: clientID,
			Locale: mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage)),
		})
	}
	s.logger.Info("Social sign-in awaits approval", zap.String("provider", provider), zap.String("client_id", clientID))
	if flow == "" {
		return s.endSignIn(c, "", "access_denied", msgAwaitsApproval)
	}
	return c.Redirect(strings.TrimRight(s.frontendURL, "/")+"/approval-awaited?"+url.Values{"flow": {flow}}.Encode(), fiber.StatusSeeOther)
}

// PassesOnRequests is SocialHandler's, for a first sign-in with a mailed link.
func (h *MagicLinkFlowHandler) PassesOnRequests(r SignupRequests) *MagicLinkFlowHandler {
	h.requests = r
	return h
}

// askForApproval makes the request of a person who proved their address with a
// link of flow.
func (h *MagicLinkFlowHandler) askForApproval(c *fiber.Ctx, ask invitation.SignupAsk, flow string) error {
	if loginReq, err := h.auth.hydraClient.GetLoginRequest(flow); err == nil {
		ask.ClientID = loginReq.Client.ClientID
	}
	ask.Locale = mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage))
	if h.requests != nil {
		h.requests.Ask(c, ask)
	}
	return c.JSON(fiber.Map{"next": nextApprovalAwaited, "flow": flow})
}
