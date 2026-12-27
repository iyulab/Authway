package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/user"
)

// AccountSessionsHandler ends the sessions of an account for an administrator,
// who otherwise had to suspend it.
type AccountSessionsHandler struct {
	Users    user.Service
	Sessions sessionRevoker
	Audit    audit.Service
	Logger   *zap.Logger
}

// End handles DELETE /api/v1/users/:id/sessions.
func (h *AccountSessionsHandler) End(c *fiber.Ctx) error {
	u, err := accountNamed(c, h.Users)
	if u == nil {
		return err
	}
	return endSessionsOf(c, u, h.Sessions, h.Audit, h.Logger)
}

// EndSessions handles DELETE /api/v1/people/:id/sessions.
func (h *PeopleHandler) EndSessions(c *fiber.Ctx) error {
	id, ok := h.named(c)
	if !ok {
		return h.notFound(c)
	}
	u, err := h.people.Get(managerOf(c).TenantID, id)
	if err != nil {
		return h.refused(c, "read a person", err)
	}
	return endSessionsOf(c, u, h.hydra, h.audits, h.logger)
}

// endSessionsOf ends every session of the account and answers the request. The
// account itself, and every way in it has, stay as they are.
func endSessionsOf(c *fiber.Ctx, u *user.User, sessions sessionRevoker, audits audit.Service, logger *zap.Logger) error {
	err := sessions.RevokeUserSessions(u.ID.String())
	if errors.Is(err, hydra.ErrApplicationsNotNotified) {
		// They are ended all the same.
		logger.Warn("Ended an account's sessions, but not every application was told", zap.String("user_id", u.ID.String()), zap.Error(err))
	} else if err != nil {
		logger.Error("Could not end an account's sessions", zap.String("user_id", u.ID.String()), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadGateway, "upstream_unavailable", "The account's sessions could not be ended. Try again shortly.")
	}
	if audits != nil {
		entry := audit.EntryFromFiber(c, u.TenantID, audit.ActionUserSessionsEnded, "user", u.ID.String())
		entry.Severity = audit.SeverityWarning
		audits.LogAsync(entry)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
