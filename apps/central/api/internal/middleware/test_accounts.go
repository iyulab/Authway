package middleware

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
)

// RefuseTestAccounts refuses a request a test account makes about itself.
// Whoever reaches the login screen can sign in as one, so a second factor
// enrolled there, say, would shut everyone else out of it. It runs after
// JWTAuth; has tells a test account by its id.
func RefuseTestAccounts(has func(ctx context.Context, id uuid.UUID) (bool, error), logger *zap.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id, _ := c.Locals("user_id").(uuid.UUID)
		is, err := has(c.UserContext(), id)
		if err != nil {
			logger.Error("Failed to tell whether an account is a test account", zap.Error(err))
			return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The request could not be completed")
		}
		if is {
			return apierror.Refuse(c, fiber.StatusForbidden, "test_account_not_allowed", "A test account cannot change itself; an administrator describes it")
		}
		return c.Next()
	}
}
