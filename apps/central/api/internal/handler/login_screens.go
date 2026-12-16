package handler

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// ScreenHosts answers which host shows a client's login screen: the host its
// tenant registered and proved, or "" for the deployment's own
// (pkg/logindomain).
type ScreenHosts interface {
	ScreenHost(ctx context.Context, tenantID uuid.UUID, host string) string
}

// LinkGuard decides whether a mail link's token may be redeemed, and from
// which page (logindomain.LinkGuard).
type LinkGuard interface {
	Check(ctx context.Context, tenantID uuid.UUID, linkHost, origin, self string) error
}

// OpensScreensAt has flows of a client that names a login domain open their
// screens at that host while its proof holds.
func (h *AuthHandler) OpensScreensAt(hosts ScreenHosts) { h.screenHosts = hosts }

// screenHostFor is where the screen of a flow of clientID opens: a proved
// login domain, or "".
func (h *AuthHandler) screenHostFor(ctx context.Context, clientID string) string {
	if h.screenHosts == nil || clientID == "" {
		return ""
	}
	cl, err := h.clientService.GetByClientID(clientID)
	if err != nil || cl.LoginDomain == "" {
		return ""
	}
	return h.screenHosts.ScreenHost(ctx, cl.TenantID, cl.LoginDomain)
}

// LoginScreenHost is the host whose login screen a login flow opens; "" is
// the deployment's own.
func (h *AuthHandler) LoginScreenHost(c *fiber.Ctx, flow string) string {
	if h.screenHosts == nil {
		return ""
	}
	req, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil || req.Client == nil {
		return ""
	}
	return h.screenHostFor(c.Context(), req.Client.ClientID)
}

// ConsentScreenHost is the host whose consent screen a consent flow opens.
func (h *AuthHandler) ConsentScreenHost(c *fiber.Ctx, flow string) string {
	if h.screenHosts == nil {
		return ""
	}
	req, err := h.hydraClient.GetConsentRequest(flow)
	if err != nil || req.Client == nil {
		return ""
	}
	return h.screenHostFor(c.Context(), req.Client.ClientID)
}

// LogoutScreenHost is the host whose sign-out screen a logout flow opens: the
// login domain of the client that asked for the sign-out, or "" when none did
// (a sign-out that names no client).
func (h *AuthHandler) LogoutScreenHost(c *fiber.Ctx, flow string) string {
	if h.screenHosts == nil {
		return ""
	}
	req, err := h.hydraClient.GetLogoutRequest(flow)
	if err != nil || req.Client == nil {
		return ""
	}
	return h.screenHostFor(c.Context(), req.Client.ClientID)
}
