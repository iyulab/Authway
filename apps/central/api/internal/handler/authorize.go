package handler

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/clientdoc"
	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

// ClientAdmitter lets in a client whose client_id is the address of its
// metadata document (clientdoc.Admitter).
type ClientAdmitter interface {
	Admit(ctx context.Context, clientID, redirectURI, from string) error
}

// AuthorizationEndpoint is the authorization endpoint discovery advertises
// (authorization_endpoint). It stands in front of the authorization
// server's own: every request goes on there with its query unchanged, and a
// request of a client that names its metadata document is first let in —
// registered with the tenant that trusts it — or refused
// (dev-docs/client-metadata-documents.md).
//
// A refusal goes to the error screen, never to the redirect URI the request
// names: no one has checked that address yet. The one exception is a request
// object, which is not supported: OpenID Connect has the application told
// (Core 1.0 section 3.1.2.6), and it is, at an address it registered.
type AuthorizationEndpoint struct {
	engine   string
	errorURL string
	admitter ClientAdmitter
	clients  ClientReader
	logger   *zap.Logger
}

// ClientReader reads a registered client.
type ClientReader interface {
	GetByClientID(clientID string) (*client.Client, error)
}

// NewAuthorizationEndpoint returns an AuthorizationEndpoint. engineURL is the
// authorization server's public address, the one browsers reach; errorURL is
// the error screen.
func NewAuthorizationEndpoint(engineURL, errorURL string, admitter ClientAdmitter, clients ClientReader, logger *zap.Logger) *AuthorizationEndpoint {
	return &AuthorizationEndpoint{
		engine:   strings.TrimRight(engineURL, "/") + "/oauth2/auth",
		errorURL: errorURL,
		admitter: admitter,
		clients:  clients,
		logger:   logger,
	}
}

// Authorize serves GET and POST /oauth2/authorize. Its own path, apart from
// the authorization server's /oauth2/auth: where both answer at one address
// (the on-premises bundle) a redirect to the other must not come back here.
func (h *AuthorizationEndpoint) Authorize(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	query, values, err := authorizationRequest(c)
	if err != nil {
		return h.refuse(c, "invalid_request", "The authorization request could not be read.")
	}
	// The authorization server takes a request object only from a client whose
	// keys it has, and leaves everyone else at the error screen.
	if values.Get("request") != "" {
		return h.refuseToClient(c, values, "request_not_supported", "Request objects are not supported: send the parameters themselves.")
	}
	if values.Get("request_uri") != "" {
		return h.refuseToClient(c, values, "request_uri_not_supported", "Request objects are not supported: send the parameters themselves.")
	}
	if clientID := values.Get("client_id"); h.admitter != nil && clientdoc.IsClientIDURL(clientID) {
		if err := h.admitter.Admit(c.UserContext(), clientID, values.Get("redirect_uri"), c.IP()); err != nil {
			var refusal *clientdoc.RefusedError
			if errors.As(err, &refusal) {
				h.logger.Info("A client named by its metadata document was refused",
					zap.String("client_id", clientID), zap.String("reason", refusal.Reason))
				if refusal.Transient {
					return h.refuse(c, "temporarily_unavailable", refusal.Reason)
				}
				return h.refuse(c, "invalid_client", refusal.Reason)
			}
			h.logger.Error("Letting in a client named by its metadata document failed", zap.String("client_id", clientID), zap.Error(err))
			return h.refuse(c, "temporarily_unavailable", "The client could not be registered just now; try again.")
		}
	}
	target := h.engine
	if query != "" {
		target += "?" + query
	}
	return c.Redirect(target, fiber.StatusSeeOther)
}

func (h *AuthorizationEndpoint) refuse(c *fiber.Ctx, code, description string) error {
	q := url.Values{"error": {code}, "error_description": {description}}
	return c.Redirect(h.errorURL+"?"+q.Encode(), fiber.StatusSeeOther)
}

// refuseToClient answers the application with an error at the redirect URI the
// request names beside its request object, when that is exactly one the client
// registered; without one the error screen says it.
func (h *AuthorizationEndpoint) refuseToClient(c *fiber.Ctx, values url.Values, code, description string) error {
	redirectURI, mode := values.Get("redirect_uri"), values.Get("response_mode")
	if redirectURI == "" || (mode != "" && mode != "query" && mode != "fragment") {
		return h.refuse(c, code, description)
	}
	registered, err := h.clients.GetByClientID(values.Get("client_id"))
	if err != nil || !registered.Active || !slices.Contains(registered.RedirectURIs, redirectURI) {
		return h.refuse(c, code, description)
	}
	target, err := url.Parse(redirectURI)
	if err != nil {
		return h.refuse(c, code, description)
	}
	answer := url.Values{"error": {code}, "error_description": {description}}
	if state := values.Get("state"); state != "" {
		answer.Set("state", state)
	}
	if mode == "fragment" {
		return c.Redirect(redirectURI+"#"+answer.Encode(), fiber.StatusSeeOther)
	}
	if target.RawQuery != "" {
		target.RawQuery += "&"
	}
	target.RawQuery += answer.Encode()
	return c.Redirect(target.String(), fiber.StatusSeeOther)
}

// authorizationRequest is the request's parameters, from its query or, posted,
// its form body: the same request either way (RFC 6749 section 3.1 lets the
// authorization endpoint take both).
func authorizationRequest(c *fiber.Ctx) (string, url.Values, error) {
	query := string(c.Request().URI().QueryString())
	if c.Method() == fiber.MethodPost {
		form, err := url.ParseQuery(string(c.Body()))
		if err != nil {
			return "", nil, err
		}
		query = form.Encode()
	}
	values, err := url.ParseQuery(query)
	return query, values, err
}

// OnlyForDocumentClients applies limit to the authorization requests that
// name a client by the address of its metadata document; every other request
// passes untouched.
func OnlyForDocumentClients(limit fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if _, values, err := authorizationRequest(c); err == nil && clientdoc.IsClientIDURL(values.Get("client_id")) {
			return limit(c)
		}
		return c.Next()
	}
}
