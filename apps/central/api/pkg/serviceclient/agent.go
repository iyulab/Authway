package serviceclient

import (
	"slices"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"authway/apps/central/api/pkg/apierror"
)

// AgentLocal holds the permissions an agent's request was let in by.
const AgentLocal = "agent_permissions"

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
