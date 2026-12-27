package handler

import (
	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/logindomain"
	"authway/apps/central/api/pkg/maillink"
	"authway/apps/central/api/pkg/user"
	"authway/packages/mail"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// EmailHandler handles email verification and password reset requests
// The answers to a verification or reset request do not depend on whether
// the address has an account, whether it is already verified, or whether the
// mail could be handed to the sender — any difference would tell a caller
// which addresses are registered.
const (
	verificationRequested  = "If the address has an unverified account, a verification link has been sent"
	passwordResetRequested = "If the address has an account, a password reset link has been sent"
)

type EmailHandler struct {
	emailRepo    *email.Repository
	emailSvc     email.EmailService
	userSvc      user.Service
	clientSvc    client.Service
	hydraClient  *hydra.Client
	validator    *validator.Validate
	logger       *zap.Logger
	auditService audit.Service
	// organization names a tenant in the mail ("" when it cannot): one
	// address can have accounts in several.
	organization func(tenantID uuid.UUID) string
	// signupMode is how a tenant takes people in (see AnnouncesSignupMode).
	signupMode func(tenantID uuid.UUID) string
	// signupContact is whom someone without an invitation asks (see
	// AnnouncesSignupContact).
	signupContact func(tenantID uuid.UUID) string
	// mailLimit counts the messages sent to one account (see LimitsMailPerAccount).
	mailLimit ephemeral.Store
	// frontendURL is the deployment's own login screen, where a reset link
	// opens unless the application it was asked from has a login domain.
	frontendURL string
	// screenHosts and links: see OpensScreensAt.
	screenHosts ScreenHosts
	links       LinkGuard
	// addressProofs: see ProvesAddressesFor.
	addressProofs *addressProofs
	ways          *user.AddressProofs
}

// NewEmailHandler creates a new email handler
func NewEmailHandler(
	emailRepo *email.Repository,
	emailSvc email.EmailService,
	userSvc user.Service,
	clientSvc client.Service,
	hydraClient *hydra.Client,
	validator *validator.Validate,
	logger *zap.Logger,
	auditService audit.Service,
	organization func(tenantID uuid.UUID) string,
	frontendURL string,
) *EmailHandler {
	return &EmailHandler{
		emailRepo:    emailRepo,
		emailSvc:     emailSvc,
		userSvc:      userSvc,
		clientSvc:    clientSvc,
		hydraClient:  hydraClient,
		validator:    validator,
		logger:       logger,
		auditService: auditService,
		organization: organization,
		frontendURL:  frontendURL,
	}
}

// OpensScreensAt has a reset asked from an application with a proved login
// domain send its link to that host, and has links check every reset token
// before it is redeemed: the host it was sent to must still be the
// account's tenant's, and the page must be there or the deployment's own.
// Without it every link opens at frontendURL and is redeemed from anywhere.
func (h *EmailHandler) OpensScreensAt(hosts ScreenHosts, links LinkGuard) *EmailHandler {
	h.screenHosts, h.links = hosts, links
	return h
}

// resetHost is the host a reset asked from cl opens at: cl's login domain
// while it is proved, "" (the deployment's screen) otherwise.
func (h *EmailHandler) resetHost(ctx context.Context, cl *client.Client) string {
	if cl == nil || cl.LoginDomain == "" || h.screenHosts == nil {
		return ""
	}
	return h.screenHosts.ScreenHost(ctx, cl.TenantID, cl.LoginDomain)
}

// linkBase is where a link that opens at host ("" the deployment's screen)
// points.
func (h *EmailHandler) linkBase(host string) string {
	if host == "" {
		return h.frontendURL
	}
	return "https://" + host
}

// checkReset is nil when the reset reset of an account of tenantID (uuid.Nil
// when the account is gone) may be redeemed by the request c.
func (h *EmailHandler) checkReset(c *fiber.Ctx, tenantID uuid.UUID, reset *email.PasswordReset) error {
	if h.links == nil {
		return nil
	}
	return h.links.Check(c.Context(), tenantID, reset.LinkHost, c.Get(fiber.HeaderOrigin), c.BaseURL())
}

// errUnknownClient is a client_id that names no registered client.
var errUnknownClient = errors.New("client_id names no registered client")

// resolveUserByEmail looks up the user for a self-service email flow
// (verification resend, password reset). With a client_id, the lookup is
// scoped to that client's tenant, so a same-address account in another tenant
// is never matched; a client_id that names no client is errUnknownClient.
// Without one — the caller has no OAuth context, e.g. a bookmarked link — the
// account is found only when the address has exactly one: with accounts in
// several tenants there is no telling which is meant, and none is sent mail.
func (h *EmailHandler) resolveUserByEmail(clientID, emailAddr string) (*user.User, *client.Client, error) {
	if clientID == "" {
		u, err := h.userSvc.GetSoleAccountByEmail(emailAddr)
		return u, nil, err
	}
	requestedClient, err := h.clientSvc.GetByClientID(clientID)
	if err != nil {
		return nil, nil, errUnknownClient
	}
	u, err := h.userSvc.GetByEmailAndTenant(requestedClient.TenantID, emailAddr)
	return u, requestedClient, err
}

// tenantOf is the tenant of an account loaded with err, uuid.Nil when it is
// not.
func tenantOf(u *user.User, err error) uuid.UUID {
	if err != nil || u == nil {
		return uuid.Nil
	}
	return u.TenantID
}

// refuseUnknownClient answers a request whose client_id names no client. The
// client_id is the application's public name, so saying so tells nothing about
// any account.
func refuseUnknownClient(c *fiber.Ctx) error {
	return apierror.RefuseWith(c, http.StatusBadRequest, "unknown_client", "client_id names no registered application", fiber.Map{"field": "client_id"})
}

// logUserAudit records an audit entry for a user self-service flow (anonymous
// request authenticated by a one-shot token). The resolved user is the actor.
func (h *EmailHandler) logUserAudit(c *fiber.Ctx, u *user.User, action audit.AuditAction, extra map[string]any) {
	if h.auditService == nil || u == nil {
		return
	}
	entry := audit.EntryFromFiber(c, u.TenantID, action, "user", u.ID.String())
	entry.ActorID = &u.ID
	entry.ActorEmail = u.Email
	entry.ActorType = "user"
	for k, v := range extra {
		entry.Details[k] = v
	}
	h.auditService.LogAsync(entry)
}

// SendVerificationEmail godoc
// @Summary Send email verification
// @Description Send verification email to user
// @Tags Email
// @Accept json
// @Produce json
// @Param request body email.SendVerificationRequest true "Send verification request"
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Failure 500 {object} map[string]any
// @Router /api/v1/email/send-verification [post]
func (h *EmailHandler) SendVerificationEmail(c *fiber.Ctx) error {
	var req email.SendVerificationRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, http.StatusBadRequest, "invalid_request", "Invalid request body")
	}

	if err := h.validator.Struct(req); err != nil {
		return apierror.Invalid(c, err)
	}

	// No mail for an account that is verified already or suspended, or that is
	// not a person's (its address is its administrator's word); the answer
	// is the same either way, so it says nothing about the account.
	usr, _, err := h.resolveUserByEmail(req.ClientID, req.Email)
	if errors.Is(err, errUnknownClient) {
		return refuseUnknownClient(c)
	}
	answer := h.mailAnswer(verificationRequested, req.ClientID)
	if err != nil || usr.EmailVerified || !usr.Active || !usr.IsPerson() {
		return c.JSON(answer)
	}
	if err := h.sendVerification(c, usr, req.ClientID); err != nil {
		h.logger.Error("Failed to create verification", zap.Error(err))
		return apierror.Refuse(c, http.StatusInternalServerError, apierror.CodeForStatus(http.StatusInternalServerError), "Failed to create verification")
	}
	return c.JSON(answer)
}

// sendVerification mails usr a new verification link in place of any earlier
// one, unless the account has had several lately. clientID is the application it
// was asked from, "" when none was named. A mail that could not be handed over
// is logged, not returned.
func (h *EmailHandler) sendVerification(c *fiber.Ctx, usr *user.User, clientID string) error {
	if !h.mayMail("verification", usr.ID) {
		return nil
	}

	// Delete old verifications for this user
	if err := h.emailRepo.DeleteVerificationsByUserID(usr.ID); err != nil {
		h.logger.Error("Failed to delete old verifications", zap.Error(err))
	}

	// Create new verification
	verification, err := h.emailRepo.CreateVerification(usr.ID)
	if err != nil {
		return err
	}

	// Send verification email
	link := maillink.VerifyEmail(h.frontendURL, verification.Token, clientID)
	if err := h.emailSvc.SendVerificationEmail(usr.Email, mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage)), h.organizationOf(usr.TenantID), link); err != nil {
		h.logger.Error("Failed to send verification email", zap.Error(err))
	}
	return nil
}

// VerifyEmail godoc
// @Summary Verify email
// @Description Verify user email with token
// @Tags Email
// @Accept json
// @Produce json
// @Param token query string true "Verification token"
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Failure 404 {object} map[string]any
// @Router /api/v1/email/verify [get]
func (h *EmailHandler) VerifyEmail(c *fiber.Ctx) error {
	token := c.Query("token")
	if token == "" {
		return apierror.Refuse(c, http.StatusBadRequest, "invalid_request", "Token is required")
	}

	// Get verification by token
	verification, err := h.emailRepo.GetVerificationByToken(token)
	if err != nil {
		h.logger.Error("Verification token not found", zap.Error(err))
		return apierror.Refuse(c, http.StatusNotFound, "invalid_token", "Invalid or expired verification token")
	}

	// Check if expired
	if verification.IsExpired() {
		return apierror.Refuse(c, http.StatusBadRequest, "token_expired", "Verification token has expired")
	}

	// Sent before the account was suspended, or not a person's, the
	// link changes nothing.
	account, err := h.userSvc.GetByID(verification.UserID)
	if err != nil || !account.Active || !account.IsPerson() {
		return apierror.Refuse(c, http.StatusNotFound, "invalid_token", "Invalid or expired verification token")
	}
	unfinished := func(what string, err error) error {
		h.logger.Error("Failed to verify an address", zap.String("step", what), zap.String("user_id", account.ID.String()), zap.Error(err))
		return apierror.Refuse(c, http.StatusInternalServerError, apierror.CodeForStatus(http.StatusInternalServerError), "Failed to verify email")
	}

	// The first proof of an address someone already signs in to the account
	// with: they may not be the owner of the mailbox, so the owner chooses a
	// password, and the reset that sets it proves the address and removes the
	// rest. Nothing changes until then, and the link stays usable.
	choose, err := h.ways.NeedsNewPassword(account)
	if err != nil {
		return unfinished("reading how the account signs in", err)
	}
	if choose {
		reset, err := h.emailRepo.CreatePasswordReset(account.ID, "")
		if err != nil {
			return unfinished("preparing the choice of a password", err)
		}
		return apierror.RefuseWith(c, http.StatusConflict, "password_reset_required",
			"This account was used before its address was confirmed. Choose a new password to confirm the address.",
			fiber.Map{"reset_token": reset.Token})
	}

	if !account.EmailVerified {
		if err := handOver(h.hydraClient, h.logger, account.ID, h.ways.ClaimByLink); err != nil {
			return unfinished("handing the account to its mailbox", err)
		}
		h.logUserAudit(c, account, audit.ActionUserEmailVerified, nil)
	}
	if err := h.emailRepo.MarkVerificationAsVerified(verification.ID); err != nil {
		h.logger.Error("Failed to mark verification as verified", zap.Error(err))
	}

	return c.JSON(fiber.Map{
		"message": "Email verified successfully",
	})
}

// ForgotPassword godoc
// @Summary Request password reset
// @Description Send password reset link to email
// @Tags Email
// @Accept json
// @Produce json
// @Param request body email.ForgotPasswordRequest true "Forgot password request"
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Router /api/v1/email/forgot-password [post]
func (h *EmailHandler) ForgotPassword(c *fiber.Ctx) error {
	var req email.ForgotPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, http.StatusBadRequest, "invalid_request", "Invalid request body")
	}

	if err := h.validator.Struct(req); err != nil {
		return apierror.Invalid(c, err)
	}

	// A suspended account is sent nothing — it could not sign in with the new
	// password — and gets the same answer as an address with no account.
	usr, requestedClient, err := h.resolveUserByEmail(req.ClientID, req.Email)
	if errors.Is(err, errUnknownClient) {
		return refuseUnknownClient(c)
	}
	answer := h.mailAnswer(passwordResetRequested, req.ClientID)
	if err != nil || !usr.Active {
		return c.JSON(answer)
	}
	if err := h.sendReset(c, usr, requestedClient); err != nil {
		h.logger.Error("Failed to create password reset", zap.Error(err))
		return apierror.Refuse(c, http.StatusInternalServerError, apierror.CodeForStatus(http.StatusInternalServerError), "Failed to create password reset")
	}
	return c.JSON(answer)
}

// sendReset mails usr a password reset link asked from requestedClient (nil
// when none was named), unless the account has had several lately. A mail that
// could not be handed over is logged, not returned.
func (h *EmailHandler) sendReset(c *fiber.Ctx, usr *user.User, requestedClient *client.Client) error {
	// The link opens where the application's sign-in does: the account was
	// found in that application's tenant, so its login domain is one the
	// account already signs in at.
	clientID := ""
	if requestedClient != nil {
		clientID = requestedClient.ClientID
	}
	_, err := h.mailReset(c, usr, h.resetHost(c.Context(), requestedClient), clientID)
	return err
}

// MailReset mails usr a password reset link at the request of someone signed in
// through clientID, and reports false when the account has had several lately.
// The link opens at the deployment's screen.
func (h *EmailHandler) MailReset(c *fiber.Ctx, usr *user.User, clientID string) (bool, error) {
	return h.mailReset(c, usr, "", clientID)
}

// mailReset mails a link that opens at host ("" the deployment's screen), which
// the reset remembers, and names clientID (see maillink.ResetPassword).
func (h *EmailHandler) mailReset(c *fiber.Ctx, usr *user.User, host, clientID string) (bool, error) {
	if !h.mayMail("reset", usr.ID) {
		return false, nil
	}

	reset, err := h.emailRepo.CreatePasswordReset(usr.ID, host)
	if err != nil {
		return false, err
	}

	// The account may have gone back to another address since it was found, and
	// this one is no longer its mailbox.
	if now, err := h.userSvc.GetByID(usr.ID); err != nil {
		return false, err
	} else if now.Email != usr.Email {
		return false, nil
	}

	link := maillink.ResetPassword(h.linkBase(host), reset.Token, clientID)
	if err := h.emailSvc.SendPasswordResetEmail(usr.Email, mail.Negotiate(c.Get(fiber.HeaderAcceptLanguage)), h.organizationOf(usr.TenantID), link); err != nil {
		h.logger.Error("Failed to send reset email", zap.Error(err))
	}
	return true, nil
}

// mailAnswer is what a request for an emailed link (a password reset, a new
// verification link) is answered with, whichever way it went. Where the
// request names an application it also says how that application's tenant
// takes people in, so the screen can tell someone who gets no mail that the
// service is for invited people — a fact about the tenant that every holder of
// its application id may read, and that is the same for every address.
func (h *EmailHandler) mailAnswer(message, clientID string) fiber.Map {
	answer := fiber.Map{"message": message}
	if clientID == "" || h.signupMode == nil {
		return answer
	}
	if requestedClient, err := h.clientSvc.GetByClientID(clientID); err == nil {
		answer["signup_mode"] = h.signupMode(requestedClient.TenantID)
		withSignupContact(answer, h.signupContact, requestedClient.TenantID)
	}
	return answer
}

// AnnouncesSignupContact makes the same answers say whom to ask for an
// invitation, where the tenant names someone.
func (h *EmailHandler) AnnouncesSignupContact(of func(tenantID uuid.UUID) string) *EmailHandler {
	h.signupContact = of
	return h
}

// AnnouncesSignupMode makes a password reset answer say how the tenant of the
// application it names takes people in (see mailAnswer).
func (h *EmailHandler) AnnouncesSignupMode(of func(tenantID uuid.UUID) string) *EmailHandler {
	h.signupMode = of
	return h
}

// VerifyResetToken godoc
// @Summary Verify reset token
// @Description Verify if password reset token is valid
// @Tags Email
// @Accept json
// @Produce json
// @Param token query string true "Reset token"
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Router /api/v1/email/verify-reset-token [get]
func (h *EmailHandler) VerifyResetToken(c *fiber.Ctx) error {
	token := c.Query("token")
	if token == "" {
		return apierror.Refuse(c, http.StatusBadRequest, "invalid_request", "Token is required")
	}

	// Get reset by token
	reset, err := h.emailRepo.GetPasswordResetByToken(token)
	if err != nil {
		return apierror.RefuseWith(c, http.StatusBadRequest, "invalid_token", "Invalid or expired reset token", nil)
	}

	// Check if valid (not used and not expired)
	if !reset.IsValid() {
		return apierror.RefuseWith(c, http.StatusBadRequest, "token_expired", "Reset token is invalid or has expired", nil)
	}

	// The length the new password has to have is the tenant's of the account
	// being reset. An account that is gone leaves the reset to fail when it
	// is submitted; the screen is told what every tenant asks.
	least := user.MinPasswordLength
	account, accountErr := h.userSvc.GetByID(reset.UserID)
	if err := h.checkReset(c, tenantOf(account, accountErr), reset); err != nil {
		return logindomain.RefuseLink(c, err)
	}
	if accountErr == nil {
		if !account.Active {
			return refuseSuspendedReset(c)
		}
		least = h.userSvc.LeastPasswordLength(account.TenantID)
	}

	return c.JSON(fiber.Map{
		"valid":               true,
		"message":             "Reset token is valid",
		"password_min_length": least,
	})
}

// ResetPassword godoc
// @Summary Reset password
// @Description Reset password with valid token
// @Tags Email
// @Accept json
// @Produce json
// @Param request body email.ResetPasswordRequest true "Reset password request"
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Router /api/v1/email/reset-password [post]
func (h *EmailHandler) ResetPassword(c *fiber.Ctx) error {
	var req email.ResetPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, http.StatusBadRequest, "invalid_request", "Invalid request body")
	}

	if err := h.validator.Struct(req); err != nil {
		return apierror.Invalid(c, err)
	}

	// Get reset by token
	reset, err := h.emailRepo.GetPasswordResetByToken(req.Token)
	if err != nil {
		return apierror.Refuse(c, http.StatusBadRequest, "invalid_token", "Invalid or expired reset token")
	}

	// Check if valid
	if !reset.IsValid() {
		return apierror.Refuse(c, http.StatusBadRequest, "token_expired", "Reset token is invalid or has expired")
	}

	resetUser, resetUserErr := h.userSvc.GetByID(reset.UserID)
	if resetUserErr != nil {
		h.logger.Warn("Failed to load user for password_reset audit", zap.Error(resetUserErr))
	}
	if err := h.checkReset(c, tenantOf(resetUser, resetUserErr), reset); err != nil {
		return logindomain.RefuseLink(c, err)
	}
	if resetUser != nil && !resetUser.Active {
		return refuseSuspendedReset(c)
	}

	// Update user password
	if err := h.userSvc.ResetPassword(reset.UserID, reset.ID, req.NewPassword); err != nil {
		if errors.Is(err, user.ErrResetOver) {
			return apierror.Refuse(c, http.StatusBadRequest, "invalid_token", "Invalid or expired reset token")
		}
		var refused *user.PasswordError
		if errors.As(err, &refused) {
			return apierror.RefuseWith(c, http.StatusBadRequest, refused.Code(), refused.Error(), fiber.Map{"min_length": refused.MinLength})
		}
		h.logger.Error("Failed to update password", zap.Error(err))
		return apierror.Refuse(c, http.StatusInternalServerError, apierror.CodeForStatus(http.StatusInternalServerError), "Failed to update password")
	}

	h.logUserAudit(c, resetUser, audit.ActionUserPasswordReset, nil)

	// The reset link reached the account's address: using it proves the
	// address as a verification mail would.
	// It is also the first proof: what was added to the account before may be
	// someone else's, so sessions end and the other ways in go. If that fails
	// the link stays unused and the person can repeat the reset.
	// An account that is not a person's is not the mailbox's to take: the password signs no
	// one in to it, and its tickets stay.
	if resetUser != nil && !resetUser.EmailVerified && resetUser.IsPerson() {
		if err := handOver(h.hydraClient, h.logger, reset.UserID, h.ways.ClaimByReset); err != nil {
			h.logger.Error("Failed to hand the account to its mailbox after a password reset", zap.String("user_id", reset.UserID.String()), zap.Error(err))
			return apierror.Refuse(c, http.StatusInternalServerError, apierror.CodeForStatus(http.StatusInternalServerError), "The reset could not be finished. Open the link again.")
		}
	}

	// Mark reset as used
	if err := h.emailRepo.MarkPasswordResetAsUsed(reset.ID); err != nil {
		h.logger.Error("Failed to mark reset as used", zap.Error(err))
	}

	// End the account's sessions: whoever held them may not know the new
	// password. The password is reset either way.
	logBestEffortRevocation(h.logger, "Resetting a password", reset.UserID.String(), h.hydraClient.RevokeUserSessions(reset.UserID.String()))

	return c.JSON(fiber.Map{
		"message": "Password reset successfully",
	})
}

// mailsPerAccount is how many messages of one kind the endpoints send to one
// account in mailWindow, however many sources ask.
const (
	mailsPerAccount = 3
	mailWindow      = 15 * time.Minute
)

// LimitsMailPerAccount has the endpoints that send a message to an address
// the caller names stop sending to one account after a few in a short while.
// Anyone can ask for anyone's address, and a limit per source alone does not
// stop a mailbox from being filled by many; the answer is the same whether a
// message was sent or not, so it says nothing about the account.
func (h *EmailHandler) LimitsMailPerAccount(store ephemeral.Store) *EmailHandler {
	h.mailLimit = store
	return h
}

// mayMail counts a message of the kind to the account and says whether it may be sent.
func (h *EmailHandler) mayMail(kind string, account uuid.UUID) bool {
	if h.mailLimit == nil {
		return true
	}
	sent, err := h.mailLimit.Hit(context.Background(), "ratelimit:mailaccount:"+kind+":"+account.String(), mailWindow)
	if err != nil {
		// A store that cannot count does not stop a person from getting their own mail.
		return true
	}
	if sent > mailsPerAccount {
		h.logger.Warn("Not sending another message to an account that has had several lately", zap.String("kind", kind), zap.String("user_id", account.String()))
		return false
	}
	return true
}

// RegisterRoutes registers email routes. redeemLimit bounds how often one
// address may redeem a reset link, mailLimit how often it may ask for a message to be sent.
func (h *EmailHandler) RegisterRoutes(router fiber.Router, redeemLimit, mailLimit fiber.Handler) {
	email := router.Group("/email")
	{
		email.Post("/send-verification", mailLimit, h.SendVerificationEmail)
		email.Get("/verify", h.VerifyEmail)
		email.Post("/forgot-password", mailLimit, h.ForgotPassword)
		email.Get("/verify-reset-token", redeemLimit, h.VerifyResetToken)
		email.Post("/reset-password", redeemLimit, h.ResetPassword)
	}
}

// refuseSuspendedReset answers a reset link for an account an administrator
// has suspended — one sent before the suspension. Holding the link proves the
// address, so the refusal says why, as signing in does; the link stays unused.
func refuseSuspendedReset(c *fiber.Ctx) error {
	return apierror.Refuse(c, http.StatusForbidden, "account_suspended", "This account is suspended")
}

// organizationOf is the tenant's name for a mail, or "" without one.
func (h *EmailHandler) organizationOf(tenantID uuid.UUID) string {
	if h.organization == nil {
		return ""
	}
	return h.organization(tenantID)
}
