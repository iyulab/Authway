package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"
)

// accountNamed returns the account the administrator's request names. It writes
// the refusal itself, and then returns nil.
func (h *EmailChangeHandler) accountNamed(c *fiber.Ctx) (*user.User, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	u, err := h.Users.GetByID(id)
	if err != nil {
		return nil, apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	return u, tenantscope.Admit(c, u.TenantID, "User not found")
}

// addressOf answers what there is to know about the account's address.
func (h *EmailChangeHandler) addressOf(c *fiber.Ctx, u *user.User) error {
	proposed, err := h.Addresses.Proposed(u)
	if err != nil {
		return h.failed(c, "reading the proposed address", u, err)
	}
	kept, err := h.Addresses.HeldFor(u.ID)
	if err != nil {
		return h.failed(c, "reading the held addresses", u, err)
	}
	held := make([]fiber.Map, 0, len(kept))
	for _, a := range kept {
		held = append(held, fiber.Map{"id": a.ID, "email": a.Email, "held_until": a.HeldUntil.UTC(), "undoable": a.Undoable()})
	}
	return c.JSON(fiber.Map{"email": u.Email, "email_verified": u.EmailVerified, "proposed": proposedView(proposed), "held": held})
}

// GetForAccount handles GET /api/v1/users/:id/email-change: the account's
// address, the one proposed for it, and those held for it.
func (h *EmailChangeHandler) GetForAccount(c *fiber.Ctx) error {
	u, err := h.accountNamed(c)
	if u == nil || err != nil {
		return err
	}
	return h.addressOf(c, u)
}

// StartForAccount handles POST /api/v1/users/:id/email-change. A person's
// account is only proposed the address: they finish the change on the account
// screen, with the code that address gets. An administrator who could finish it
// alone could move any account to a mailbox of their own. An account a program
// operates has nobody to ask and has the address at once.
func (h *EmailChangeHandler) StartForAccount(c *fiber.Ctx) error {
	u, err := h.accountNamed(c)
	if u == nil || err != nil {
		return err
	}
	if u.IsTest() {
		return apierror.Refuse(c, fiber.StatusForbidden, "not_allowed", "The address of a test account is part of its description")
	}
	if u.IsPerson() && !u.EmailVerified {
		return apierror.Refuse(c, fiber.StatusConflict, "address_unproved", "Nobody has proved the address the account has, so its mailbox may still claim the account. Delete the account and invite the person at the new address.")
	}
	t, err := h.Tenants(u.TenantID)
	if err != nil {
		return h.failed(c, "reading the tenant's settings", u, err)
	}
	to := h.newAddress(c)
	if to == "" || !fits(c, t, u, to) {
		return nil
	}
	taken := func() error {
		return refuseAddress(c, fiber.StatusConflict, "address_taken", "Another account of the tenant has this address.")
	}
	if holder, err := h.Addresses.Holder(u.TenantID, to); err != nil {
		return h.failed(c, "looking for a held address", u, err)
	} else if holder != uuid.Nil {
		return refuseAddress(c, fiber.StatusConflict, "address_held", user.ErrAddressHeld.Error())
	}
	if _, err := h.Users.GetByEmailAndTenant(u.TenantID, to); err == nil {
		return taken()
	} else if !errors.Is(err, user.ErrUserNotFound) {
		return h.failed(c, "looking for the address", u, err)
	}

	if u.IsPerson() {
		if _, err := h.Addresses.Propose(u.ID, u.Email, to); errors.Is(err, user.ErrAddressMoved) {
			return apierror.Refuse(c, fiber.StatusConflict, "conflict", "The account's address changed in the meantime. Look at it again.")
		} else if err != nil {
			return h.failed(c, "proposing an address", u, err)
		}
		h.recordFor(c, u, audit.ActionUserEmailChangeStarted, fiber.Map{"from": u.Email, "to": to})
		return h.addressOf(c, u)
	}

	from, err := h.Addresses.Set(u.ID, to)
	if errors.Is(err, user.ErrAddressTaken) {
		return taken()
	}
	if err != nil {
		return h.failed(c, "setting the address", u, err)
	}
	// So that the applications have the address with the next sign-in.
	ended := "all"
	if err := h.Sessions.RevokeUserSessions(u.ID.String()); err != nil && !errors.Is(err, hydra.ErrApplicationsNotNotified) {
		ended = "none"
		h.Logger.Error("An account's address was set, but its sessions could not be ended", zap.String("user_id", u.ID.String()), zap.Error(err))
	}
	h.recordFor(c, u, audit.ActionUserEmailChanged, fiber.Map{"from": from, "to": to, "sessions_ended": ended, "undoable": false})
	if u, err = h.Users.GetByID(u.ID); err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "User not found")
	}
	return h.addressOf(c, u)
}

// WithdrawForAccount handles DELETE /api/v1/users/:id/email-change: the address
// proposed for the account is withdrawn. None proposed is no error.
func (h *EmailChangeHandler) WithdrawForAccount(c *fiber.Ctx) error {
	u, err := h.accountNamed(c)
	if u == nil || err != nil {
		return err
	}
	proposed, err := h.Addresses.Proposed(u)
	if err != nil {
		return h.failed(c, "reading the proposed address", u, err)
	}
	withdrawn, err := h.Addresses.WithdrawProposed(u.ID)
	if err != nil {
		return h.failed(c, "withdrawing the proposed address", u, err)
	}
	if withdrawn && proposed != nil {
		h.recordFor(c, u, audit.ActionUserEmailChangeWithdrawn, fiber.Map{"from": u.Email, "to": proposed.Email})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// ReleaseForAccount handles DELETE /api/v1/users/:id/held-addresses/:held: an
// address the account moved away from is free before its week is over, when its
// mailbox has no undo to lose.
func (h *EmailChangeHandler) ReleaseForAccount(c *fiber.Ctx) error {
	u, err := h.accountNamed(c)
	if u == nil || err != nil {
		return err
	}
	id, err := uuid.Parse(c.Params("held"))
	if err != nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "This address is not held for the account")
	}
	address, err := h.Addresses.Release(u.ID, id)
	switch {
	case errors.Is(err, user.ErrNoSuchChange):
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "This address is not held for the account")
	case errors.Is(err, user.ErrHeldWithUndo):
		return apierror.Refuse(c, fiber.StatusConflict, "address_undoable", "The person made this change themselves, and the mailbox of this address can undo it until its week is over.")
	case err != nil:
		return h.failed(c, "freeing a held address", u, err)
	}
	h.recordFor(c, u, audit.ActionUserAddressReleased, fiber.Map{"address": address})
	return c.SendStatus(fiber.StatusNoContent)
}

// recordFor records what an administrator did about the account's address.
func (h *EmailChangeHandler) recordFor(c *fiber.Ctx, u *user.User, action audit.AuditAction, details fiber.Map) {
	if h.Audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, u.TenantID, action, "user", u.ID.String())
	for k, v := range details {
		entry.Details[k] = v
	}
	h.Audit.LogAsync(entry)
}
