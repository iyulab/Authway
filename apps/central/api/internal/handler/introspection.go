package handler

import (
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/client"
)

// IntrospectionHandler answers whether a token is still good (RFC 7662), for
// a resource server that must know at once when a user has signed out. A
// resource server that can live with a token until it expires validates the
// JWT itself and never calls this.
type IntrospectionHandler struct {
	clients  client.Service
	hydra    *hydra.Client
	logger   *zap.Logger
	callers  *ClientCallers
	machines MachineClients
	roles    RoleTeller
}

// TellsRoles has an answer say the user's roles in the application of the
// client that asks, as they are now, when the token was granted the scope for
// them. What the token was issued with speaks of the application it was issued
// to, which the caller must not take for its own.
func (h *IntrospectionHandler) TellsRoles(roles RoleTeller) *IntrospectionHandler {
	h.roles = roles
	return h
}

func NewIntrospectionHandler(clients client.Service, hydraClient *hydra.Client, logger *zap.Logger) *IntrospectionHandler {
	return &IntrospectionHandler{clients: clients, hydra: hydraClient, logger: logger, callers: NewClientCallers(clients)}
}

// contractClaims are the claims of the token contract; they are answered at
// the top level, as they are in a JWT access token. act names the client that
// acts for the user in a token exchanged for a delegation (RFC 8693 section
// 4.1).
var contractClaims = []string{"tenant_id", "email", "name", "auth_time", "amr", "act"}

// Introspect serves POST /api/v1/oauth2/introspect.
//
// The caller authenticates as a confidential client, with its id and secret
// in the Authorization header (Basic) or in the form. It learns about tokens
// issued to the clients of its own tenant only: any other token — unknown,
// expired, revoked, or another tenant's — is answered {"active": false},
// which does not tell them apart.
func (h *IntrospectionHandler) Introspect(c *fiber.Ctx) error {
	// An answer about a token is not to be kept by a cache on the way (the
	// same reason RFC 6749 section 5.1 gives for token responses): the
	// caller decides how long it trusts one.
	c.Set(fiber.HeaderCacheControl, "no-store")
	// Only the form body is read (RFC 7662 section 2.1): a token in the query
	// string would sit in every log the request passes.
	var form IntrospectionRequest
	_ = c.BodyParser(&form)
	id, secret, ok := clientCredentials(c, form)
	if !ok {
		return refuseIntrospection(c)
	}
	caller, err := h.callers.check(id, secret)
	if err != nil {
		return notCaller(c, err, func() error { return refuseIntrospection(c) })
	}

	tenantID := caller.TenantID
	token := form.Token
	if token == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":             "invalid_request",
			"error_description": "token is required (form-encoded)",
		})
	}

	found, err := h.hydra.IntrospectToken(token)
	if err != nil {
		h.logger.Error("Token introspection failed at the authorization server", zap.Error(err))
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error":             "temporarily_unavailable",
			"error_description": "the token could not be checked; try again",
		})
	}
	inactive := fiber.Map{"active": false}
	if !found.Active || found.ClientID == "" {
		return c.JSON(inactive)
	}
	// A token of a client turned off is not answered for, whatever the
	// engine still holds.
	issuedTo, err := h.clients.GetByClientID(found.ClientID)
	if err == nil {
		if issuedTo.TenantID != tenantID || !h.clients.InForce(issuedTo) {
			return c.JSON(inactive)
		}
	} else if !h.machineToken(c, found.ClientID, tenantID) {
		// Not an application's client; a tenant's machine-to-machine client
		// is answered for while it is in force and its tenant still allows
		// what it was issued for, and no other token is.
		return c.JSON(inactive)
	}

	answer := fiber.Map{"active": true, "client_id": found.ClientID}
	put := func(name string, value any, present bool) {
		if present {
			answer[name] = value
		}
	}
	put("sub", found.Subject, found.Subject != "")
	put("scope", found.Scope, found.Scope != "")
	put("token_type", found.TokenType, found.TokenType != "")
	put("token_use", found.TokenUse, found.TokenUse != "")
	put("iss", found.Issuer, found.Issuer != "")
	put("aud", found.Audience, len(found.Audience) > 0)
	put("exp", found.Exp, found.Exp != 0)
	put("iat", found.Iat, found.Iat != 0)
	put("nbf", found.Nbf, found.Nbf != 0)
	rest := map[string]any{}
	for name, value := range found.Ext {
		rest[name] = value
	}
	for _, name := range contractClaims {
		if value, has := rest[name]; has {
			answer[name] = value
			delete(rest, name)
		}
	}
	delete(rest, "roles")
	if roles := h.rolesFor(c, tenantID, id, found, answer["act"] != nil); roles != nil {
		answer["roles"] = roles
	}
	put("ext", rest, len(rest) > 0)
	return c.JSON(answer)
}

// rolesFor reads the user's roles in the application of the client that asks;
// nil when there is nothing to tell, or they cannot be read.
func (h *IntrospectionHandler) rolesFor(c *fiber.Ctx, tenantID uuid.UUID, caller string, token *hydra.IntrospectResponse, acts bool) []string {
	userID, err := uuid.Parse(token.Subject)
	if h.roles == nil || acts || err != nil || token.Subject == token.ClientID || !slices.Contains(strings.Fields(token.Scope), approle.Scope) {
		return nil
	}
	told, err := h.roles.Tell(c.UserContext(), tenantID, userID, caller, nil)
	if err != nil {
		h.logger.Error("Token introspection could not read a user's roles", zap.String("client_id", caller), zap.Error(err))
		return nil
	}
	return told.Roles
}

func refuseIntrospection(c *fiber.Ctx) error {
	return refuseCaller(c, "introspection", "authenticate as a confidential client: its id and secret, as HTTP Basic or in the form")
}

// IntrospectionRequest is the form an introspection request carries. The
// caller's id and secret are in it when it does not send them as HTTP Basic;
// token_type_hint is accepted and not relied on.
type IntrospectionRequest struct {
	Token         string `form:"token"`
	TokenTypeHint string `form:"token_type_hint"`
	ClientID      string `form:"client_id"`
	ClientSecret  string `form:"client_secret"`
}

// WithMachineClients lets the handler answer for the tokens of the tenant's
// machine-to-machine clients too. Without it only an application's clients are
// answered for.
func (h *IntrospectionHandler) WithMachineClients(machines MachineClients) *IntrospectionHandler {
	h.machines = machines
	return h
}

// machineToken reports whether clientID is a machine-to-machine client of the
// caller's tenant that may still be given tokens: not revoked, not past its
// end, and covered by what the tenant allows. A token issued before it was
// revoked or the registration narrowed is answered as inactive from then on.
func (h *IntrospectionHandler) machineToken(c *fiber.Ctx, clientID string, tenantID uuid.UUID) bool {
	if h.machines == nil {
		return false
	}
	mc, err := h.machines.ByHydraClientID(clientID)
	if err != nil || mc.TenantID != tenantID || !mc.Usable(time.Now()) {
		return false
	}
	allowed, err := h.machines.StillAllowed(c.UserContext(), mc)
	if err != nil {
		h.logger.Error("Token introspection could not read what the tenant allows", zap.String("client_id", clientID), zap.Error(err))
		return false
	}
	return allowed
}
