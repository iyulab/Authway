package handler

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/console"
	"authway/apps/central/api/pkg/user"
)

// recentAuthentication is how long ago a user may have signed in and still
// delete their own account. A longer-lived or stolen session must sign in
// again first.
const recentAuthentication = 10 * time.Minute

// removeAccount ends everything the authorization server holds for the user —
// sign-in sessions, consents and the tokens issued under them — and then
// deletes the account with remove. The order matters: an account that still exists after
// a failure can be removed again, while tokens outliving a deleted account
// could not be revoked by anyone looking for that account.
func removeAccount(hc *hydra.Client, id uuid.UUID, remove func(uuid.UUID) error) error {
	if hc != nil {
		// Sessions that ended without every application being told are still
		// ended; the removal goes on.
		if err := hc.RevokeUserSessions(id.String()); err != nil && !errors.Is(err, hydra.ErrApplicationsNotNotified) {
			return fmt.Errorf("revoke the user's sessions: %w", err)
		}
	}
	return remove(id)
}

// signedInRecently reports whether the token's user signed in within
// recentAuthentication.
func signedInRecently(c *fiber.Ctx) bool {
	authTime, _ := c.Locals("auth_time").(time.Time)
	return !authTime.IsZero() && time.Since(authTime) <= recentAuthentication
}

// refuseStaleSignIn is the step-up challenge of RFC 9470: 401 with
// WWW-Authenticate naming insufficient_user_authentication and the max_age to
// request, so the application sends the user through sign-in again and
// retries with the new token.
func refuseStaleSignIn(c *fiber.Ctx, detail string) error {
	maxAge := strconv.Itoa(int(recentAuthentication.Seconds()))
	c.Set(fiber.HeaderWWWAuthenticate,
		`Bearer error="insufficient_user_authentication", error_description="A more recent sign-in is required", max_age="`+maxAge+`"`)
	return apierror.RefuseWith(c, fiber.StatusUnauthorized, "insufficient_user_authentication", detail, fiber.Map{"max_age": int(recentAuthentication.Seconds())})
}

// refuseLastOperator is the answer to what would leave the console without an
// operator whose account is in force.
func refuseLastOperator() error {
	return apierror.Reject(fiber.StatusConflict, "last_operator", "This is the only operator of the console. Invite another first.")
}

// DeleteMe deletes the signed-in user's own account.
// DELETE /api/v1/profile/me
//
// The access token must come from a session whose user signed in within
// recentAuthentication; otherwise the answer is refuseStaleSignIn. The only
// active people manager of a tenant is refused: they name another first. So is
// the only operator of the console.
func (h *AuthHandler) DeleteMe(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Sign in to delete your account.")
	}
	if !signedInRecently(c) {
		return refuseStaleSignIn(c, "Sign in again to delete your account.")
	}

	u, err := h.userService.GetByID(userID)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Account not found.")
	}
	remove := func() error {
		if u.PeopleManager && h.people != nil {
			return removePerson(h.hydraClient, h.people, u)
		}
		return removeAccount(h.hydraClient, u.ID, h.userService.Delete)
	}
	if h.operators != nil {
		err = h.operators.EndingAccount(c.Context(), u.ID, remove)
	} else {
		err = remove()
	}
	if errors.Is(err, console.ErrLastOperator) {
		return refuseLastOperator()
	}
	if errors.Is(err, user.ErrLastPeopleManager) {
		return refuseLastPeopleManager(c)
	}
	if err != nil {
		h.logger.Error("Failed to delete an account at its owner's request", zap.String("user_id", u.ID.String()), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadGateway, "authorization_server_unavailable", "The account could not be deleted. Try again shortly.")
	}
	h.logUserAudit(c, u, audit.ActionUserDeleted, map[string]any{"self": true})
	return c.JSON(fiber.Map{"message": "Account deleted"})
}
