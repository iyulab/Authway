package handler

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/crypto"
	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/maillink"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/typedcode"
	"authway/apps/central/api/pkg/user"
	"authway/packages/mail"
)

const (
	// emailChangeFor is how long the code sent to a new address works, as the
	// emailed sign-in code does.
	emailChangeFor = 15 * time.Minute
	// At most emailChangesPerWindow codes go out for one account, and at most
	// as many mails to one address, in emailChangeFor.
	emailChangesPerWindow = 5
)

// EmailChangeMailer sends the mails of a change of address. It is the mail
// service.
type EmailChangeMailer interface {
	SendAddressCodeEmail(toEmail, locale, organization, code string) error
	SendAddressTakenEmail(toEmail, locale, organization string) error
	SendAddressChangedEmail(toEmail, locale, organization, undoURL string, at, until time.Time) error
	SendAddressMovedEmail(toEmail, locale, organization string, at time.Time) error
}

// AccountSessions ends an account's sessions at the authorization server.
type AccountSessions interface {
	SessionEnder
	RevokeUserSessions(subject string) error
}

// EmailChangeHandler moves the signed-in user's account to another address
// (dev-docs/changing-the-address.md): a code proves the new mailbox, and the
// old one can undo it for a while. An administrator proposes an address, and
// the person moves to it in the same way.
type EmailChangeHandler struct {
	Users     user.Service
	Clients   client.Service
	Addresses *user.Addresses
	Tenants   func(uuid.UUID) (*tenant.Tenant, error)
	Pending   ephemeral.Store
	Codes     crypto.Cipher
	Mail      EmailChangeMailer
	// Send sends a mail before it returns, for the one that is tried until it
	// has gone out.
	Send            EmailChangeMailer
	Sessions        AccountSessions
	Authentications *AuthenticationStore
	// Reset mails an account a password reset; false when it had several lately.
	Reset       func(c *fiber.Ctx, u *user.User, clientID string) (bool, error)
	FrontendURL string
	Validate    *validator.Validate
	Audit       audit.Service
	Logger      *zap.Logger
}

// StartEmailChangeRequest names the address the account should have.
type StartEmailChangeRequest struct {
	Email string `json:"email" validate:"required,email,max=255"`
}

// ConfirmEmailChangeRequest carries the code the new address got.
type ConfirmEmailChangeRequest struct {
	Code string `json:"code"`
}

// UndoEmailChangeRequest carries the token of the mail the old address got.
type UndoEmailChangeRequest struct {
	Token string `json:"token"`
}

func pendingEmailChange(account uuid.UUID) string { return "email_change:" + account.String() }

// account is accountScreenUser for a change of address.
func (h *EmailChangeHandler) account(c *fiber.Ctx, needRecent bool) *user.User {
	return accountScreenUser(c, h.Clients, h.Users, needRecent, "change your address", "Change your address on the account screen")
}

// offered reports whether the account's person may choose another address.
func (h *EmailChangeHandler) offered(u *user.User) (*tenant.Tenant, bool, error) {
	t, err := h.Tenants(u.TenantID)
	if err != nil {
		return nil, false, err
	}
	return t, u.IsPerson() && t.Settings.ChangesEmail(), nil
}

func (h *EmailChangeHandler) failed(c *fiber.Ctx, what string, u *user.User, err error) error {
	h.Logger.Error("A change of address failed", zap.String("step", what), zap.String("user_id", u.ID.String()), zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The address could not be changed. Try again shortly.")
}

// Get handles GET /api/v1/users/email-change: whether the user may change
// their address, the one an administrator proposes, and the change that waits
// for its code, if one does.
func (h *EmailChangeHandler) Get(c *fiber.Ctx) error {
	u := h.account(c, false)
	if u == nil {
		return nil
	}
	_, offered, err := h.offered(u)
	if err != nil {
		return h.failed(c, "reading the tenant's settings", u, err)
	}
	proposed, err := h.Addresses.Proposed(u)
	if err != nil {
		return h.failed(c, "reading the proposed address", u, err)
	}
	answer := fiber.Map{"email": u.Email, "allowed": offered, "proposed": proposedView(proposed), "pending": nil}
	waiting, err := h.Pending.Fields(c.Context(), pendingEmailChange(u.ID))
	if err != nil {
		return h.failed(c, "reading the change that waits", u, err)
	}
	if h.waits(c, u, waiting) && (offered || isProposed(proposed, waiting["to"])) {
		answer["pending"] = pendingView(waiting)
	}
	return c.JSON(answer)
}

// waits reports whether waiting is a change this session began at the address
// the account still has.
func (h *EmailChangeHandler) waits(c *fiber.Ctx, u *user.User, waiting map[string]string) bool {
	session, _ := c.Locals("session_id").(string)
	return waiting["to"] != "" && waiting["from"] == u.Email && waiting["session"] == session
}

func pendingView(waiting map[string]string) fiber.Map {
	until, _ := strconv.ParseInt(waiting["until"], 10, 64)
	return fiber.Map{"email": waiting["to"], "expires_at": time.Unix(until, 0).UTC()}
}

func proposedView(p *user.ProposedAddress) any {
	if p == nil {
		return nil
	}
	return fiber.Map{"email": p.Email, "expires_at": p.ExpiresAt.UTC()}
}

func isProposed(p *user.ProposedAddress, address string) bool { return p != nil && p.Email == address }

// newAddress reads the address the request names, in the form addresses are
// kept. It writes the refusal itself, and then returns "".
func (h *EmailChangeHandler) newAddress(c *fiber.Ctx) string {
	var req StartEmailChangeRequest
	if err := c.BodyParser(&req); err != nil {
		_ = apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
		return ""
	}
	req.Email = strings.TrimSpace(req.Email)
	if err := h.Validate.Struct(req); err != nil {
		_ = apierror.Invalid(c, err)
		return ""
	}
	return emailaddr.Normalize(req.Email)
}

// refuseAddress refuses the address the request names.
func refuseAddress(c *fiber.Ctx, status int, code, detail string) error {
	return apierror.RefuseWith(c, status, code, detail, fiber.Map{"field": "email"})
}

// fits reports whether u may move to the address, as far as its tenant and the
// address it has go. It writes the refusal itself.
func fits(c *fiber.Ctx, t *tenant.Tenant, u *user.User, to string) bool {
	switch {
	case to == u.Email:
		_ = refuseAddress(c, fiber.StatusBadRequest, "address_unchanged", "The account has this address already.")
	case !t.Settings.AllowsSignup(to) && !t.Settings.AllowsInviting(to):
		_ = refuseAddress(c, fiber.StatusBadRequest, "address_not_allowed", "The organization does not allow accounts with this address.")
	default:
		return true
	}
	return false
}

// Start handles POST /api/v1/users/email-change: a code goes to the new
// address. The answer is the same whether or not that address is free; the mail
// tells its owner when it is not.
func (h *EmailChangeHandler) Start(c *fiber.Ctx) error {
	u := h.account(c, true)
	if u == nil {
		return nil
	}
	t, offered, err := h.offered(u)
	if err != nil {
		return h.failed(c, "reading the tenant's settings", u, err)
	}
	proposed, err := h.Addresses.Proposed(u)
	if err != nil {
		return h.failed(c, "reading the proposed address", u, err)
	}
	off := func() error {
		return apierror.Refuse(c, fiber.StatusForbidden, "email_change_off", "The organization does not let people change their address themselves. Ask an administrator.")
	}
	if !offered && proposed == nil {
		return off()
	}
	if !u.EmailVerified {
		// The mailbox it names may be someone else's, who can still claim the
		// account by proving it.
		return apierror.Refuse(c, fiber.StatusConflict, "address_unproved", "Confirm the address the account has first: sign in once with a link sent to it.")
	}
	to := h.newAddress(c)
	if to == "" {
		return nil
	}
	if !offered && !isProposed(proposed, to) {
		return off()
	}
	if !fits(c, t, u, to) {
		return nil
	}
	holder, err := h.Addresses.Holder(u.TenantID, to)
	if err != nil {
		return h.failed(c, "looking for a held address", u, err)
	}
	if holder == u.ID {
		// The mail this address got undoes the change; moving back here would
		// leave the address in between able to undo that.
		return refuseAddress(c, fiber.StatusConflict, "address_held", "The account moved away from this address lately. Use the link in the mail that address got to go back to it.")
	}
	if n, err := h.Pending.Hit(c.Context(), "ratelimit:email_change:"+u.ID.String(), emailChangeFor); err != nil {
		return h.failed(c, "counting the codes sent", u, err)
	} else if n > emailChangesPerWindow {
		return apierror.RefuseWith(c, fiber.StatusTooManyRequests, "too_many_requests", "Too many attempts. Try again later.", fiber.Map{"retry_after": int(emailChangeFor.Seconds())})
	}

	code, err := typedcode.Generate()
	if err != nil {
		return h.failed(c, "making a code", u, err)
	}
	sealed, err := h.Codes.Encrypt(code)
	if err != nil {
		return h.failed(c, "sealing a code", u, err)
	}
	session, _ := c.Locals("session_id").(string)
	waiting := map[string]string{
		"to": to, "from": u.Email, "session": session, "code": sealed,
		"until": strconv.FormatInt(time.Now().Add(emailChangeFor).Unix(), 10),
	}
	if err := h.Pending.Put(c.Context(), pendingEmailChange(u.ID), waiting, emailChangeFor); err != nil {
		return h.failed(c, "keeping the change", u, err)
	}
	taken := holder != uuid.Nil
	if !taken {
		switch _, err := h.Users.GetByEmailAndTenant(u.TenantID, to); {
		case err == nil:
			taken = true
		case !errors.Is(err, user.ErrUserNotFound):
			return h.failed(c, "looking for the address", u, err)
		}
	}
	h.mailNewAddress(c, t, to, code, taken)
	h.record(c, u, audit.ActionUserEmailChangeStarted, u.Email, to, nil)
	return c.JSON(pendingView(waiting))
}

// mailNewAddress sends the new address its code, or word that it is not free,
// unless it was sent several lately. What went is not told to the caller.
func (h *EmailChangeHandler) mailNewAddress(c *fiber.Ctx, t *tenant.Tenant, to, code string, taken bool) {
	n, err := h.Pending.Hit(context.Background(), "ratelimit:email_change_to:"+t.ID.String()+":"+to, emailChangeFor)
	if err == nil && n > emailChangesPerWindow {
		h.Logger.Warn("Not sending another code to an address that has had several lately", zap.String("tenant_id", t.ID.String()))
		return
	}
	locale := mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage))
	if taken {
		err = h.Mail.SendAddressTakenEmail(to, locale, t.Name)
	} else {
		err = h.Mail.SendAddressCodeEmail(to, locale, t.Name, typedcode.Display(code))
	}
	if err != nil {
		h.Logger.Error("Failed to mail a new address", zap.Error(err))
	}
}

// Cancel handles DELETE /api/v1/users/email-change: the change that waits is
// withdrawn. None waiting is no error.
func (h *EmailChangeHandler) Cancel(c *fiber.Ctx) error {
	u := h.account(c, false)
	if u == nil {
		return nil
	}
	if err := h.Pending.Remove(c.Context(), pendingEmailChange(u.ID)); err != nil {
		return h.failed(c, "withdrawing", u, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// Confirm handles POST /api/v1/users/email-change/confirm: the code the new
// address got. The account has the address from here on, and the user's other
// sessions end.
func (h *EmailChangeHandler) Confirm(c *fiber.Ctx) error {
	u := h.account(c, false)
	if u == nil {
		return nil
	}
	var req ConfirmEmailChangeRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	_, offered, err := h.offered(u)
	if err != nil {
		return h.failed(c, "reading the tenant's settings", u, err)
	}
	wrong := func() error {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_code", "This code is not valid. Check it, or start again.")
	}
	key := pendingEmailChange(u.ID)
	waiting, err := h.Pending.Fields(c.Context(), key)
	if err != nil {
		return h.failed(c, "reading the change that waits", u, err)
	}
	proposed, err := h.Addresses.Proposed(u)
	if err != nil {
		return h.failed(c, "reading the proposed address", u, err)
	}
	if !h.waits(c, u, waiting) || !offered && !isProposed(proposed, waiting["to"]) {
		return apierror.Refuse(c, fiber.StatusConflict, "no_email_change", "No change of address is waiting for a code. Start again.")
	}
	typed := typedcode.Normalize(req.Code)
	if !h.isCode(waiting, typed) {
		if _, _, err := h.Pending.CountFailure(c.Context(), key, "attempts", typedcode.MaxAttempts); err != nil {
			return h.failed(c, "counting a wrong code", u, err)
		}
		return wrong()
	}
	// Taken in one step, and looked at again: another request may have
	// finished it or begun a different one since.
	if waiting, err = h.Pending.Take(c.Context(), key); err != nil {
		return h.failed(c, "finishing", u, err)
	}
	if !h.waits(c, u, waiting) || !h.isCode(waiting, typed) {
		return wrong()
	}

	moved, err := h.Addresses.Move(u, waiting["to"], mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage)), offered)
	switch {
	case errors.Is(err, user.ErrAddressTaken):
		return apierror.Refuse(c, fiber.StatusConflict, "address_taken", "Another account has taken this address in the meantime.")
	case errors.Is(err, user.ErrAddressMoved):
		return apierror.Refuse(c, fiber.StatusConflict, "no_email_change", "No change of address is waiting for a code. Start again.")
	case err != nil:
		// Nothing moved: the code can be entered again.
		until, _ := strconv.ParseInt(waiting["until"], 10, 64)
		if left := time.Until(time.Unix(until, 0)); left > 0 {
			if err := h.Pending.Put(context.Background(), key, waiting, left); err != nil {
				h.Logger.Warn("A change of address has to be started again", zap.String("user_id", u.ID.String()), zap.Error(err))
			}
		}
		return h.failed(c, "moving the account", u, err)
	}
	ended := endOtherSessions(c, h.Users, h.Authentications, h.Sessions, h.Logger, u.ID, "Address changed")
	h.record(c, u, audit.ActionUserEmailChanged, moved.From, waiting["to"], map[string]any{"sessions_ended": ended, "undoable": moved.UndoToken != ""})
	go h.TellOldAddresses()
	return c.JSON(fiber.Map{"email": waiting["to"], "sessions_ended": ended})
}

// TellOldAddresses mails the old addresses that have yet to hear that their
// account moved away, with the link that undoes it when there is one. One that cannot be sent is
// tried again by a later call: the undo depends on it.
func (h *EmailChangeHandler) TellOldAddresses() {
	for {
		old, err := h.Addresses.NextToTell()
		if err != nil {
			h.Logger.Error("Failed to look for an address whose account moved away", zap.Error(err))
			return
		}
		if old == nil {
			return
		}
		failed := func(err error) {
			h.Logger.Error("Failed to tell an address that its account moved away; trying again later", zap.String("tenant_id", old.TenantID.String()), zap.Error(err))
		}
		t, err := h.Tenants(old.TenantID)
		if err != nil {
			failed(err)
			continue
		}
		if old.UndoToken == "" {
			err = h.Send.SendAddressMovedEmail(old.Address, old.Locale, t.Name, old.At)
		} else {
			err = h.Send.SendAddressChangedEmail(old.Address, old.Locale, t.Name, maillink.UndoEmailChange(h.FrontendURL, old.UndoToken), old.At, old.Until)
		}
		if err != nil {
			failed(err)
			continue
		}
		if err := h.Addresses.HasBeenTold(old.ID); err != nil {
			h.Logger.Error("An address was told that its account moved away, and may be told again", zap.Error(err))
		}
	}
}

func (h *EmailChangeHandler) isCode(waiting map[string]string, typed string) bool {
	code, err := h.Codes.Decrypt(waiting["code"])
	return err == nil && code != "" && typedcode.Matches(code, typed)
}

// Undo handles POST /api/v1/email-changes/undo: the old address's mailbox
// takes the account back. Nobody is signed in; the token of the mail is the
// proof. Every session ends, and the account's password goes with whatever was
// added since: a reset is mailed to the address.
func (h *EmailChangeHandler) Undo(c *fiber.Ctx) error {
	var req UndoEmailChangeRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}
	gone := func() error {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_token", "This link does not work any more: the change was undone already or made more than a week ago, or the account is gone.")
	}
	failed := func(what string, err error) error {
		h.Logger.Error("Failed to undo a change of address", zap.String("step", what), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The change could not be undone. Try again shortly.")
	}
	account, err := h.Addresses.UndoneBy(req.Token)
	if errors.Is(err, user.ErrNoSuchChange) {
		return gone()
	}
	if err != nil {
		return failed("looking for the change", err)
	}
	// Before, so that nobody adds a way in while the change is undone; after,
	// for a session opened meanwhile by a way in that is now gone.
	end := func() error {
		err := h.Sessions.RevokeUserSessions(account.String())
		if errors.Is(err, hydra.ErrApplicationsNotNotified) {
			h.Logger.Warn("Ended an account's sessions, but not every application was told", zap.String("user_id", account.String()), zap.Error(err))
			return nil
		}
		return err
	}
	if err := end(); err != nil {
		return failed("ending the sessions", err)
	}
	u, left, err := h.Addresses.Undo(req.Token)
	if errors.Is(err, user.ErrNoSuchChange) {
		return gone()
	}
	if err != nil {
		return failed("moving the account back", err)
	}
	ended := "all"
	if err := end(); err != nil {
		ended = "none"
		h.Logger.Error("A change of address was undone, but sessions opened meanwhile may go on", zap.String("user_id", account.String()), zap.Error(err))
	}
	if err := h.Pending.Remove(c.Context(), pendingEmailChange(account)); err != nil {
		h.Logger.Warn("A change of address that waited was not withdrawn", zap.String("user_id", account.String()), zap.Error(err))
	}
	h.record(c, u, audit.ActionUserEmailChangeUndone, left, u.Email, map[string]any{"sessions_ended": ended})
	mailed := false
	if u.Active {
		if mailed, err = h.Reset(c, u, ""); err != nil {
			h.Logger.Error("Failed to mail a password reset after undoing a change of address", zap.String("user_id", account.String()), zap.Error(err))
		}
	}
	return c.JSON(fiber.Map{"email": u.Email, "reset_mailed": mailed, "sessions_ended": ended})
}

func (h *EmailChangeHandler) record(c *fiber.Ctx, u *user.User, action audit.AuditAction, from, to string, extra map[string]any) {
	if h.Audit == nil {
		return
	}
	entry := audit.EntryFromFiber(c, u.TenantID, action, "user", u.ID.String())
	entry.ActorID, entry.ActorEmail, entry.ActorType = &u.ID, from, "user"
	entry.Details["from"], entry.Details["to"] = from, to
	for k, v := range extra {
		entry.Details[k] = v
	}
	h.Audit.LogAsync(entry)
}
