package serviceclient

import (
	"slices"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"authway/apps/central/api/pkg/apierror"
)

// AgentLocal holds the permissions an agent's request was let in by.
const AgentLocal = "agent_permissions"

// ScopesLocal holds the scopes of the service credential a request was let in
// by.
const ScopesLocal = "service_client_scopes"

// HasScope reports whether the request is a service credential's that has the
// scope, beside the one its route asks for.
func HasScope(c *fiber.Ctx, scope string) bool {
	scopes, _ := c.Locals(ScopesLocal).([]string)
	return slices.Contains(scopes, scope)
}

// ApplicationLocal holds the application the service credential a request was
// let in by is held to.
const ApplicationLocal = "service_client_application"

// OnlyApplication is the one application whose roles the request's service
// credential reaches. ok is false for a credential of no one application, and
// for a request that is no service credential's.
func OnlyApplication(c *fiber.Ctx) (id uuid.UUID, ok bool) {
	id, ok = c.Locals(ApplicationLocal).(uuid.UUID)
	return id, ok
}

// IsAgent reports whether the request is an agent's.
func IsAgent(c *fiber.Ctx) bool {
	_, ok := c.Locals(AgentLocal).([]string)
	return ok
}

// AgentHas reports whether the request is an agent's, let in by permission.
func AgentHas(c *fiber.Ctx, permission string) bool {
	has, _ := c.Locals(AgentLocal).([]string)
	return slices.Contains(has, permission)
}

// AgentsReachOnly holds an agent to accounts a program operates: the account a
// request names in param is answered as one that does not exist when it is
// anyone else's. automation says whether the account is one. A request that is
// not an agent's passes.
func AgentsReachOnly(param string, automation func(uuid.UUID) bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !IsAgent(c) {
			return c.Next()
		}
		id, err := uuid.Parse(c.Params(param))
		if err != nil || !automation(id) {
			return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
		}
		return c.Next()
	}
}
