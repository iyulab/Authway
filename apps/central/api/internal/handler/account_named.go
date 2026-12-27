package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"
)

// accountNamed returns the account an administrator's request names with :id,
// within the caller's tenant scope. Without one, the error is what the handler
// returns: the refusal is written, or is the error itself.
func accountNamed(c *fiber.Ctx, users user.Service) (*user.User, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	u, err := users.GetByID(id)
	if err != nil {
		return nil, apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	if err := tenantscope.Admit(c, u.TenantID, "User not found"); err != nil {
		return nil, err
	}
	return u, nil
}
