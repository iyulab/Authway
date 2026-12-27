package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/user"
)

// accountScreenUser returns the token's user, once the call is known to be the
// account screen's: an application that holds a token for the user must not
// change how they sign in. needRecent also asks for a recent sign-in. It writes
// the refusal itself, and then returns nil. doing and where complete "Sign in
// again to …" and "…: a token another application holds for you cannot."
func accountScreenUser(c *fiber.Ctx, clients client.Service, users user.Service, needRecent bool, doing, where string) *user.User {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		_ = apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Sign in to "+doing+".")
		return nil
	}
	clientID, _ := c.Locals("client_id").(string)
	cl, err := clients.GetByClientID(clientID)
	if err != nil || !cl.IsAccountScreen() {
		_ = apierror.Refuse(c, fiber.StatusForbidden, "account_application_required", where+": a token another application holds for you cannot.")
		return nil
	}
	u, err := users.GetByID(userID)
	if err != nil || !u.Active || u.TenantID != cl.TenantID {
		_ = apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Account not found.")
		return nil
	}
	if needRecent && !signedInRecently(c) {
		_ = refuseStaleSignIn(c, "Sign in again to "+doing+".")
		return nil
	}
	return u
}

// endOtherSessions ends the user's sessions but the one of this request, after
// a change to how they sign in, which what names in the log. It returns which
// ended: "others"; "all" when the token does not say which session it came
// from; "none" when they could not be ended — the change stands either way.
func endOtherSessions(c *fiber.Ctx, users user.Service, authentications *AuthenticationStore, sessions SessionEnder, logger *zap.Logger, account uuid.UUID, what string) string {
	keep, _ := c.Locals("session_id").(string)
	ended := "others"
	if keep == "" {
		ended = "all"
	}
	// The session kept goes on with what the account has now.
	kept, _ := authentications.Lookup(keep, account.String())
	if changed, err := users.GetByID(account); err != nil {
		logger.Warn(what+", but the session may have to sign in again", zap.Error(err))
	} else if err := authentications.RecordCredentials(keep, changed, kept); err != nil {
		logger.Warn(what+", but the session may have to sign in again", zap.Error(err))
	}
	if sessions == nil {
		return ended
	}
	if err := sessions.RevokeOtherSessions(account.String(), keep); err != nil && !errors.Is(err, hydra.ErrApplicationsNotNotified) {
		logger.Error(what+", but the user's other sessions could not be ended", zap.String("user_id", account.String()), zap.Error(err))
		ended = "none"
	}
	return ended
}
