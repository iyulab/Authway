package handler

import (
	"fmt"
	"net"
	"net/url"
	"slices"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/serviceclient"
)

// What an agent does with a tenant's applications (dev-docs/agent-access.md).

// agentsOwn is the credential of an agent that reaches only the applications
// it registered, or nil for any other caller.
func agentsOwn(c *fiber.Ctx) *uuid.UUID {
	if !serviceclient.IsAgent(c) || serviceclient.AgentHas(c, serviceclient.AgentAllClients) {
		return nil
	}
	id, _ := c.Locals("service_client_id").(uuid.UUID)
	return &id
}

// agentMayTouch answers an application out of an agent's reach as one that
// does not exist. With the permission for all of them it still removes, and
// replaces the secret of, only those it registered.
func agentMayTouch(c *fiber.Ctx, cl *client.Client) error {
	if !serviceclient.IsAgent(c) {
		return nil
	}
	id, _ := c.Locals("service_client_id").(uuid.UUID)
	own := cl.RegisteredBy != nil && *cl.RegisteredBy == id
	if own && serviceclient.AgentHas(c, serviceclient.AgentClients) {
		return nil
	}
	if cl.System || !serviceclient.AgentHas(c, serviceclient.AgentAllClients) {
		return apierror.Reject(fiber.StatusNotFound, "not_found", "Client not found")
	}
	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodPut {
		return apierror.Reject(fiber.StatusForbidden, "insufficient_scope", "An agent removes, and replaces the secret of, only the applications it registered")
	}
	return nil
}

// createForAgent registers an application for an agent.
func (h *ClientHandler) createForAgent(c *fiber.Ctx) error {
	if !serviceclient.AgentHas(c, serviceclient.AgentClients) {
		return apierror.Refuse(c, fiber.StatusForbidden, "insufficient_scope", "This is outside what was approved for the agent")
	}
	var asked client.AgentCreateClientRequest
	if err := c.BodyParser(&asked); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	if err := h.validator.Struct(&asked); err != nil {
		return apierror.Invalid(c, err)
	}
	tenantID, _ := c.Locals("tenant_id").(string)
	tid, err := uuid.Parse(tenantID)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The agent's tenant could not be read")
	}
	if err := h.audienceKnown(tid, asked.Audience); err != nil {
		return err
	}
	req := asked.ToCreateClientRequest(tenantID)
	req.Audience = asked.Audience
	req.PostLogoutRedirectURIs = asked.PostLogoutRedirectURIs
	req.AccessTokenStrategy = asked.AccessTokenStrategy
	return h.createWithCredential(c, req)
}

// agentsChange reads what an agent asks to change of client id.
func (h *ClientHandler) agentsChange(c *fiber.Ctx, id uuid.UUID) (*client.UpdateClientRequest, error) {
	var asked client.AgentUpdateClientRequest
	if err := c.BodyParser(&asked); err != nil {
		return nil, apierror.Reject(fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	if err := h.validator.Struct(&asked); err != nil {
		return nil, apierror.Reject(fiber.StatusBadRequest, "invalid_request", "One of the values is not of the form its field takes")
	}
	cl, err := h.services.ClientService.GetByID(id)
	if err != nil {
		return nil, apierror.Reject(fiber.StatusNotFound, "not_found", "Client not found")
	}
	if err := h.audienceKnown(cl.TenantID, asked.Audience); err != nil {
		return nil, err
	}
	if by, _ := c.Locals("service_client_id").(uuid.UUID); cl.RegisteredBy == nil || *cl.RegisteredBy != by {
		if err := othersKept(cl, &asked); err != nil {
			return nil, err
		}
	}
	return asked.ToUpdateClientRequest(), nil
}

// othersKept refuses a change of an application the agent did not register
// that would bring people's sign-ins to anyone else than now: of its addresses
// an agent adds and removes only those on the machine the browser runs on,
// and it leaves alone how sign-ins are granted, the form of the tokens its APIs
// read, and what is called about them.
func othersKept(cl *client.Client, asked *client.AgentUpdateClientRequest) error {
	for field, change := range map[string][2][]string{
		"redirect_uris":             {cl.RedirectURIs, asked.RedirectURIs},
		"post_logout_redirect_uris": {cl.PostLogoutRedirectURIs, asked.PostLogoutRedirectURIs},
		"allowed_origins":           {cl.AllowedOrigins, asked.AllowedOrigins},
	} {
		was, wanted := change[0], change[1]
		if wanted == nil {
			continue
		}
		for _, one := range slices.Concat(was, wanted) {
			if slices.Contains(was, one) != slices.Contains(wanted, one) && !onThisMachine(one) {
				return apierror.Reject(fiber.StatusForbidden, "insufficient_scope", fmt.Sprintf("%s: of an application it did not register, an agent adds and removes only http(s) addresses on localhost; %q is not one", field, one))
			}
		}
	}
	// Each scope and API of such a client is one it gets people's tokens for
	// without asking them.
	if len(cl.ExchangesTokensFor) > 0 && (asked.Scopes != nil || asked.Audience != nil) {
		return apierror.Reject(fiber.StatusForbidden, "insufficient_scope", "Of an application that exchanges people's access tokens, only an administrator changes scopes and audience")
	}
	if asked.GrantTypes != nil || asked.AccessTokenStrategy != nil || asked.BackChannelLogoutURI != nil || asked.InitiateLoginURI != nil || asked.ClientURI != nil {
		return apierror.Reject(fiber.StatusForbidden, "insufficient_scope", "Of an application it did not register, an agent changes the name, the description, scopes, audience, and addresses on localhost")
	}
	return nil
}

// onThisMachine reports whether address is a page of the machine the browser
// runs on.
func onThisMachine(address string) bool {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}

// audienceKnown holds an agent to the APIs the tenant's applications already
// name: which API a tenant may ask tokens for is an administrator's to say.
func (h *ClientHandler) audienceKnown(tenantID uuid.UUID, audience []string) error {
	if len(audience) == 0 {
		return nil
	}
	known, err := h.services.ClientService.AudiencesOf(tenantID)
	if err != nil {
		h.logger.Error("Failed to read the audiences of a tenant", zap.Error(err))
		return apierror.Reject(fiber.StatusInternalServerError, "internal_error", "The tenant's applications could not be read")
	}
	for _, a := range audience {
		if !slices.Contains(known, a) {
			return apierror.Reject(fiber.StatusBadRequest, "audience_not_known", fmt.Sprintf("%q is not an audience of the tenant's applications; an administrator registers the first one", a))
		}
	}
	return nil
}
