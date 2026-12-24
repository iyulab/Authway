package handler

import (
	"context"
	"net/url"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"authway/apps/central/api/pkg/client"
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
	cl, err := h.clientService.GetByClientID(req.Client.ClientID)
	if err != nil {
		return ""
	}
	return h.loginHostOf(c.Context(), cl, req.RequestURL)
}

// loginHostOf is the host whose login screen a flow of cl, asked for at
// requestURL, opens: cl's login domain while it is proved, "" otherwise. The
// console names no login domain. Where the operator serves it at a host the
// system tenant proves, a sign-in that returns to the console there opens
// there too: the authorization server took the redirect from the console's
// registration, which holds only the addresses the deployment is configured
// with.
func (h *AuthHandler) loginHostOf(ctx context.Context, cl *client.Client, requestURL string) string {
	if h.screenHosts == nil {
		return ""
	}
	host := cl.LoginDomain
	if cl.SystemKind == client.SystemKindConsole {
		host = redirectHost(requestURL)
	}
	if host == "" {
		return ""
	}
	return h.screenHosts.ScreenHost(ctx, cl.TenantID, host)
}

// redirectHost is the host an authorization request returns to, "" when it
// names none or one with a port, which no login domain has.
func redirectHost(requestURL string) string {
	request, err := url.Parse(requestURL)
	if err != nil {
		return ""
	}
	redirect, err := url.Parse(request.Query().Get("redirect_uri"))
	if err != nil || redirect.Scheme != "https" {
		return ""
	}
	return redirect.Host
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
