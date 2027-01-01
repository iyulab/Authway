package handler

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/console"
	"authway/apps/central/api/pkg/delegation"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/mfa"
	"authway/apps/central/api/pkg/middleware"
	"authway/apps/central/api/pkg/passkey"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/testaccount"
	"authway/apps/central/api/pkg/user"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
)

type AuthHandler struct {
	// tickets, automationAccounts and passkeyCount take sign-in tickets
	// (AcceptsTickets); nil tickets means the login flow takes none.
	tickets            *user.Tickets
	automationAccounts func(uuid.UUID) bool
	passkeyCount       func(uuid.UUID) (int, error)
	// testAccounts lets test accounts be chosen (OffersTestAccounts); nil
	// where the installation does not have them on.
	testAccounts *testaccount.Store
	// screenHosts says where a client's screens open (OpensScreensAt).
	screenHosts ScreenHosts

	userService     user.Service
	clientService   client.Service
	claimsService   claims.Service
	mfaService      mfa.Service
	hydraClient     *hydra.Client
	logger          *zap.Logger
	auditService    audit.Service
	mfaStore        *MFAChallengeStore
	authentications *AuthenticationStore
	signInMethods   SignInMethodSource
	flows           *signIn
	delegations     delegation.Service
	// passkeys signs a login flow in with a passkey; nil where they are not set up.
	passkeys *passkey.Ceremonies
	// offers and passkeyList let a sign-in at a login domain offer a passkey
	// for the host (OffersHostPasskeys); nil offers none.
	offers      *PasskeyOfferStore
	passkeyList func(uuid.UUID) ([]user.Passkey, error)
	// signupMode is how a tenant's people come to have an account (see
	// AnnouncesSignupMode); nil answers closed, the default of every tenant.
	signupMode func(tenantID uuid.UUID) string
	// approvesSignup says whether somebody looks at each person who signs up
	// (AnnouncesSignupApproval); nil answers no.
	approvesSignup func(tenantID uuid.UUID) bool
	// signupDomains are the email domains a person may sign up from
	// (AnnouncesSignupDomains); nil names none.
	signupDomains func(tenantID uuid.UUID) []string
	// signupContact is whom someone without an invitation asks
	// (AnnouncesSignupContact); nil names nobody.
	signupContact func(tenantID uuid.UUID) string
	// people keeps a tenant's last people manager from deleting their own
	// account (KeepsAPeopleManager).
	people *user.People
	// operators keeps the console's last operator from deleting their own
	// account (KeepsAnOperator).
	operators *console.Service
	// groupClaims are what a token says of an account's groups (TellsGroups);
	// nil says nothing.
	groupClaims func(ctx context.Context, tenantID, userID uuid.UUID) (map[string]any, error)
	// roles are what a token says of an account's roles (TellsRoles); nil says
	// nothing.
	roles RoleTeller
}

// TellsRoles puts a person's roles in the application of the client in the
// first tokens of a client granted the scope for them. Which of the two tokens
// says them is settled here, where the scopes and the audience are known; the
// token hook reads the roles again when each token is issued.
func (h *AuthHandler) TellsRoles(roles RoleTeller) { h.roles = roles }

// TellsGroups puts a person's groups in the tokens of a client granted the
// scope for them.
func (h *AuthHandler) TellsGroups(claimsOf func(ctx context.Context, tenantID, userID uuid.UUID) (map[string]any, error)) {
	h.groupClaims = claimsOf
}

// KeepsAPeopleManager has DeleteMe refuse the only active people manager of a
// tenant: they name another first.
func (h *AuthHandler) KeepsAPeopleManager(people *user.People) { h.people = people }

// KeepsAnOperator has DeleteMe refuse the only operator of the console: they
// invite another first.
func (h *AuthHandler) KeepsAnOperator(operators *console.Service) { h.operators = operators }

// AnnouncesSignupMode tells the sign-in screen how a tenant's people come to
// have an account, so that it can say who can sign in when someone cannot.
func (h *AuthHandler) AnnouncesSignupMode(of func(tenantID uuid.UUID) string) {
	h.signupMode = of
}

// AnnouncesSignupApproval tells the sign-in screen that signing up in a tenant
// ends in a request, which somebody answers.
func (h *AuthHandler) AnnouncesSignupApproval(of func(tenantID uuid.UUID) bool) {
	h.approvesSignup = of
}

// AnnouncesSignupDomains tells the sign-in screen which addresses a person may
// sign up with, where the tenant takes only some.
func (h *AuthHandler) AnnouncesSignupDomains(of func(tenantID uuid.UUID) []string) {
	h.signupDomains = of
}

// AnnouncesSignupContact tells the sign-in screens whom a person asks who
// cannot have an account without an invitation.
func (h *AuthHandler) AnnouncesSignupContact(of func(tenantID uuid.UUID) string) {
	h.signupContact = of
}

// withSignupContact is answer, naming whom to ask for an invitation where the
// tenant says.
func withSignupContact(answer fiber.Map, of func(tenantID uuid.UUID) string, tenantID uuid.UUID) fiber.Map {
	if of == nil {
		return answer
	}
	if contact := of(tenantID); contact != "" {
		answer["signup_contact"] = contact
	}
	return answer
}

// signupModeOf is the tenant's signup mode as the contract names it.
func (h *AuthHandler) signupModeOf(tenantID uuid.UUID) string {
	if h.signupMode == nil {
		return tenant.SignupModeClosed
	}
	return h.signupMode(tenantID)
}

// GrantsDelegations lets a consent to a client's delegation scope grant a
// delegation (see delegationFor). Without it the scope grants nothing.
func (h *AuthHandler) GrantsDelegations(s delegation.Service) {
	h.delegations = s
}

// SignInMethodSource says how a client's users can sign in on this
// deployment (see SocialHandler.SignInMethodsFor).
type SignInMethodSource interface {
	SignInMethodsFor(cl *client.Client) []string
}

func NewAuthHandler(userService user.Service, clientService client.Service, claimsService claims.Service, mfaService mfa.Service, hydraClient *hydra.Client, logger *zap.Logger, auditService audit.Service, store ephemeral.Store, signInMethods SignInMethodSource, policy SignInPolicy) *AuthHandler {
	flows := newSignIn(hydraClient, userService, logger, store, policy)
	return &AuthHandler{
		flows:           flows,
		signInMethods:   signInMethods,
		userService:     userService,
		clientService:   clientService,
		claimsService:   claimsService,
		mfaService:      mfaService,
		hydraClient:     hydraClient,
		logger:          logger,
		auditService:    auditService,
		mfaStore:        flows.pending,
		authentications: flows.authentications,
	}
}

// logUserAudit emits a success-path audit entry with the resolved user as actor.
func (h *AuthHandler) logUserAudit(c *fiber.Ctx, u *user.User, action audit.AuditAction, extra map[string]any) {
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

// RecordSignOut records that the user named by subject (the authorization
// server's subject, the user's id) signed out: the user.logout audit entry,
// from which the webhook event follows. clientID is the application that asked
// for it, "" when none did. everywhere says that every session ended, not only
// the one of the browser. Unknown subjects record nothing.
func (h *AuthHandler) RecordSignOut(c *fiber.Ctx, subject, clientID string, everywhere bool) {
	id, err := uuid.Parse(subject)
	if err != nil {
		return
	}
	if u, err := h.userService.GetByID(id); err == nil {
		details := map[string]any{"scope": "session"}
		if everywhere {
			details["scope"] = "everywhere"
		}
		if clientID != "" {
			details["client_id"] = clientID
		}
		h.logUserAudit(c, u, audit.ActionUserLogout, details)
	}
}

// logRefusedSignIn records a refused sign-in in the audit log of tenantID.
// account is the account the attempt was made against (uuid.Nil when the
// address has none): it is the entry's resource, so an administrator can ask
// for that account's refused sign-ins. The actor stays anonymous — a refused
// attempt proves no one's identity. Sync so buffer overflow cannot swallow
// security events.
func (h *AuthHandler) logRefusedSignIn(c *fiber.Ctx, tenantID, account uuid.UUID, attemptedEmail, reason string, extra map[string]any) {
	if h.auditService == nil {
		return
	}
	if err := h.auditService.Log(context.Background(), refusedSignIn(c, tenantID, account, reason, attemptedEmail, extra)); err != nil {
		h.logger.Warn("Failed to record a refused sign-in", zap.Error(err), zap.String("reason", reason))
	}
}

// refusedSignIn is the audit entry of a sign-in refused in tenantID, against
// account when the attempt led to one.
func refusedSignIn(c *fiber.Ctx, tenantID, account uuid.UUID, reason, attemptedEmail string, extra map[string]any) *audit.AuditEntry {
	details := map[string]any{
		"reason": reason,
	}
	if attemptedEmail != "" {
		details["attempted_email"] = attemptedEmail
	}
	for k, v := range extra {
		details[k] = v
	}
	entry := &audit.AuditEntry{
		TenantID:     tenantID,
		ActorType:    "anonymous",
		Action:       audit.ActionUserLoginFailed,
		Severity:     audit.SeverityWarning,
		ResourceType: "user",
		IPAddress:    c.IP(),
		UserAgent:    c.Get("User-Agent"),
		Details:      details,
		Success:      false,
		ErrorMsg:     reason,
	}
	if account != uuid.Nil {
		entry.ResourceID = account.String()
	}
	return entry
}

// PasswordLoginRequest is the body of POST /api/v1/login-flows/:flow/password.
// Remember is the user's choice to stay signed in on this browser.
type PasswordLoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

// SubmitPassword signs a user in to a login flow with email and password.
// It answers {"next":"redirect","redirect_to":…} once the flow is accepted,
// or {"next":"mfa","mfa_challenge":…} when the user has a second factor.
func (h *AuthHandler) SubmitPassword(c *fiber.Ctx) error {
	flow := flowParam(c)
	var req PasswordLoginRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
	}

	loginReq, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil {
		return respondFlowLookupError(c, err)
	}

	// The password is checked against the requesting client's tenant: the
	// same email may exist in more than one tenant (uq_users_tenant_lower_email).
	requestedClient, err := h.clientService.GetByClientID(loginReq.Client.ClientID)
	if err != nil {
		h.logger.Error("OAuth client is not registered in Authway",
			zap.String("client_id", loginReq.Client.ClientID), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadRequest, "client_not_registered", "This application is not registered with Authway.")
	}
	if !requestedClient.AllowsSignInMethod("email") {
		return respondSignInMethodNotAllowed(c)
	}

	user, err := h.userService.GetByEmailAndTenant(requestedClient.TenantID, req.Email)
	if err != nil {
		h.logRefusedSignIn(c, uuid.Nil, uuid.Nil, req.Email, "user_not_found", nil)
		middleware.IncrementRateLimitOnFailure(c)
		return respondInvalidCredentials(c)
	}

	// A flow that was signed in belongs to the user it signed in. A password for
	// anyone else's account is not checked, so the answer cannot say whether it
	// was right: it is refused as a wrong one is.
	if owner, _, signedIn := h.flows.accepted.Recall(flow); signedIn && owner != user.ID {
		h.logRefusedSignIn(c, user.TenantID, user.ID, req.Email, "flow_of_another_user", nil)
		middleware.IncrementRateLimitOnFailure(c)
		return respondInvalidCredentials(c)
	}

	if user.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)) != nil {
		h.logRefusedSignIn(c, user.TenantID, user.ID, req.Email, "invalid_password", nil)
		middleware.IncrementRateLimitOnFailure(c)
		return respondInvalidCredentials(c)
	}

	return h.firstFactorPassed(c, flow, user, byPassword, req.Remember)
}

// firstFactorPassed answers the sign-in screen for a user who has just proved
// who they are by first: the second factor step when they have one, signed in
// otherwise. The step names its flow, which a screen that came in by an
// emailed link does not otherwise know.
func (h *AuthHandler) firstFactorPassed(c *fiber.Ctx, flow string, u *user.User, first signInMethod, keepSignedIn bool) error {
	step, err := h.flows.afterFirstFactor(flow, u, first, keepSignedIn)
	if errors.Is(err, errNotThisWay) {
		h.logRefusedSignIn(c, u.TenantID, u.ID, u.Email, "not_this_way", map[string]any{"method": first.audit})
		middleware.IncrementRateLimitOnFailure(c)
		return respondInvalidCredentials(c)
	}
	if errors.Is(err, errAccountSuspended) {
		h.logRefusedSignIn(c, u.TenantID, u.ID, u.Email, "account_suspended", nil)
		return respondFlowLookupError(c, err)
	}
	if errors.Is(err, errSecondFactorNotStarted) || errors.Is(err, errTermsStep) || errors.Is(err, errStandingUnknown) {
		h.logger.Error("Failed to start the next sign-in step", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to continue the sign-in")
	}
	if err != nil {
		h.logger.Error("Failed to accept login request", zap.Error(err))
		return respondFlowLookupError(c, err)
	}
	if step.TermsChallenge != "" {
		return c.JSON(termsStep(flow, step))
	}
	if step.MFAChallenge != "" {
		h.logger.Info("First factor verified, second factor required",
			zap.String("user_id", u.ID.String()), zap.String("method", first.audit))
		return c.JSON(fiber.Map{
			"next":          nextMFA,
			"mfa_challenge": step.MFAChallenge,
			"flow":          flow,
		})
	}
	return h.signedIn(c, flow, u, first, keepSignedIn, step.RedirectTo, step.Replayed, step.Standing)
}

// signedIn records a completed sign-in and sends the screen on. A sign-in
// that was already completed for the flow (replayed) is answered again but not
// recorded again: it is the same sign-in.
func (h *AuthHandler) signedIn(c *fiber.Ctx, flow string, u *user.User, method signInMethod, keepSignedIn bool, redirectTo string, replayed bool, standing string) error {
	middleware.ResetRateLimitOnSuccess(c)
	if !replayed {
		h.logUserAudit(c, u, audit.ActionUserLogin, method.details(keepSignedIn))
		if offer := h.hostPasskeyOffer(c, flow, u, method, redirectTo, standing); offer != "" {
			return c.JSON(fiber.Map{
				"next":          nextPasskeyOffer,
				"flow":          flow,
				"passkey_offer": offer,
				"redirect_to":   redirectTo,
			})
		}
	}

	return c.JSON(fiber.Map{
		"next":        nextRedirect,
		"redirect_to": redirectTo,
	})
}

// VerifyMFALoginRequest is the body of the two login-time second-factor
// endpoints. Code holds a 6-digit TOTP code or a recovery code depending on
// the endpoint.
type VerifyMFALoginRequest struct {
	MFAChallenge string `json:"mfa_challenge"`
	Code         string `json:"code"`
}

// VerifyMFALogin completes a login parked pending TOTP after its first factor.
// POST /api/v1/login-flows/:flow/mfa — the mfa_challenge is the bearer
// credential for this one-shot exchange and must belong to the flow.
func (h *AuthHandler) VerifyMFALogin(c *fiber.Ctx) error {
	return h.verifySecondFactor(c, "totp", h.mfaService.Verify, "invalid verification code")
}

// VerifyMFARecoveryLogin is VerifyMFALogin's recovery-code counterpart.
// POST /api/v1/login-flows/:flow/mfa/recovery
func (h *AuthHandler) VerifyMFARecoveryLogin(c *fiber.Ctx) error {
	return h.verifySecondFactor(c, "recovery_code", h.mfaService.VerifyRecoveryCode, "invalid recovery code")
}

func (h *AuthHandler) verifySecondFactor(c *fiber.Ctx, phase string, verify func(uuid.UUID, string) (bool, error), invalidMessage string) error {
	flow := flowParam(c)
	var req VerifyMFALoginRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, 400, "invalid_request", "Invalid request body")
	}

	pending, ok := h.mfaStore.Get(req.MFAChallenge)
	if !ok || pending.HydraChallenge != flow {
		return respondInvalidMFAChallenge(c)
	}

	u, err := h.userService.GetByID(pending.UserID)
	if err != nil || u == nil {
		return respondInvalidMFAChallenge(c)
	}
	// Nor is there anything to ask once the second factor was turned off.
	ended, err := h.authentications.lapsed(pending.Standing, "", u)
	if err != nil {
		h.logger.Error("Failed to read whether a waiting sign-in may go on", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to continue the sign-in")
	}
	if ended || !u.TOTPEnabled {
		h.mfaStore.Delete(req.MFAChallenge)
		return respondInvalidMFAChallenge(c)
	}

	valid, err := verify(pending.UserID, req.Code)
	if err != nil || !valid {
		h.logMFALoginFailure(c, u, phase)
		middleware.IncrementRateLimitOnFailure(c)
		if locked := h.mfaStore.RecordFailure(req.MFAChallenge); locked {
			return apierror.Refuse(c, 401, "mfa_locked", "too many failed attempts — please sign in again")
		}
		return apierror.Refuse(c, 401, "invalid_code", invalidMessage)
	}

	h.mfaStore.Delete(req.MFAChallenge)
	method := firstFactor(pending.First, pending.Provider).withTOTP()
	if phase == "recovery_code" {
		method = firstFactor(pending.First, pending.Provider).withRecoveryCode()
	}
	step, err := h.flows.proved(pending.HydraChallenge, u, method, pending.KeepSignedIn, pending.Standing)
	if errors.Is(err, errTermsStep) || errors.Is(err, errStandingUnknown) {
		h.logger.Error("Failed to finish a sign-in after its second factor", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to continue the sign-in")
	}
	if err != nil {
		h.logger.Error("Failed to accept login request", zap.Error(err))
		return respondFlowLookupError(c, err)
	}
	if step.TermsChallenge != "" {
		return c.JSON(termsStep(pending.HydraChallenge, step))
	}
	return h.signedIn(c, pending.HydraChallenge, u, method, pending.KeepSignedIn, step.RedirectTo, step.Replayed, step.Standing)
}

func respondInvalidMFAChallenge(c *fiber.Ctx) error {
	return apierror.Refuse(c, 400, "invalid_mfa_challenge", "invalid or expired mfa challenge")
}

// logMFALoginFailure emits a sync audit entry for a failed login-time MFA
// attempt — mirrors MFAHandler.logMFAFailure (internal/handler/mfa.go) for
// the self-service MFA API, kept separate because AuthHandler has no
// tenantForUser lookup helper and already has the user record in hand here.
func (h *AuthHandler) logMFALoginFailure(c *fiber.Ctx, u *user.User, phase string) {
	if h.auditService == nil {
		return
	}
	entry := audit.EntryFromFiber(c, u.TenantID, audit.ActionUserMFAFailed, "user", u.ID.String())
	entry.Severity = audit.SeverityWarning
	entry.Success = false
	entry.ErrorMsg = "invalid code"
	entry.Details["phase"] = phase
	if err := h.auditService.Log(c.UserContext(), entry); err != nil {
		h.logger.Error("Failed to write MFA login-failure audit log", zap.Error(err), zap.String("user_id", u.ID.String()))
	}
}

// issuedFor is what Authway asserts about u in the tokens it issues; those
// claims go on top of any stored ones, on every consent path.
func issuedFor(u *user.User) claims.Issued {
	return claims.Issued{
		TenantID:      u.TenantID,
		Email:         u.Email,
		Name:          u.Name,
		EmailVerified: u.EmailVerified,
		Automation:    u.IsAutomation(),
		PeopleManager: u.PeopleManager,
	}
}

// grantedAudience is the audience of the access token a consent grants: the
// resource servers the client is registered for. A request that names some of
// them — with audience, with resource indicators (RFC 8707), or both — gets
// those only. The authorization server takes whatever audience the consent
// grants, so nothing the client is not registered for is granted here; a
// resource indicator it is not registered for was refused at the login step.
func grantedAudience(consentReq *hydra.ConsentRequest) []string {
	if consentReq.Client == nil {
		return nil
	}
	registered := consentReq.Client.Audience
	requested := append(slices.Clone(consentReq.RequestedAudience), resourcesIn(consentReq.RequestURL)...)
	if len(requested) == 0 {
		return registered
	}
	var granted []string
	for _, r := range requested {
		if slices.Contains(registered, r) && !slices.Contains(granted, r) {
			granted = append(granted, r)
		}
	}
	return granted
}

// grantedOf is what a consent grants: the scopes the user approved that the
// client asked for. The screen sends the approved ones; a scope it sends that
// was not asked for is not granted.
func grantedOf(approved, requested []string) []string {
	granted := make([]string, 0, len(approved))
	for _, s := range approved {
		if slices.Contains(requested, s) && !slices.Contains(granted, s) {
			granted = append(granted, s)
		}
	}
	return granted
}

// asksForDelegation reports whether a consent request includes the
// delegation scope.
func asksForDelegation(consentReq *hydra.ConsentRequest) bool {
	return slices.Contains(consentReq.RequestedScope, client.DelegationScope)
}

// delegationFor grants the delegation a consent includes, and returns its
// handle for the ID token (claim delegation_grant) and the scopes the consent
// grants. A consent that does not grant the delegation scope grants none; a
// client that may not act for users (no token exchange, turned off, another
// tenant's) is not granted the scope at all. The delegation's ceiling is the
// rest of what the user granted.
func (h *AuthHandler) delegationFor(c *fiber.Ctx, consentReq *hydra.ConsentRequest, u *user.User, granted []string) (string, []string, error) {
	if !slices.Contains(granted, client.DelegationScope) {
		return "", granted, nil
	}
	without := slices.DeleteFunc(slices.Clone(granted), func(s string) bool { return s == client.DelegationScope })
	if h.delegations == nil || consentReq.Client == nil {
		return "", without, nil
	}
	cl, err := h.clientService.GetByClientID(consentReq.Client.ClientID)
	if err != nil {
		return "", nil, fmt.Errorf("read the client of a delegation: %w", err)
	}
	if !cl.MayActForUsers() || cl.TenantID != u.TenantID {
		return "", without, nil
	}
	handle, g, err := h.delegations.Grant(c.UserContext(), u.TenantID, u.ID, cl.ID, without)
	if err != nil {
		return "", nil, fmt.Errorf("grant a delegation: %w", err)
	}
	h.logUserAudit(c, u, audit.ActionDelegationGranted, map[string]any{
		"delegation_id": g.ID.String(),
		"client_id":     cl.ClientID,
		"scopes":        without,
	})
	return handle, granted, nil
}

// idTokenWith adds a delegation's handle to the ID token claims.
func idTokenWith(idToken map[string]any, handle string) map[string]any {
	if handle != "" {
		idToken["delegation_grant"] = handle
	}
	return idToken
}

// storedClaims returns the claims stored for u, for the tokens about to be
// issued. A failure to read them does not fail the consent: the tokens then
// carry the issuer's claims only.
func (h *AuthHandler) storedClaims(c *fiber.Ctx, u *user.User) claims.ClaimMap {
	stored, err := h.claimsService.List(c.Context(), u.ID, u.TenantID)
	if err != nil {
		h.logger.Warn("Failed to get stored claims for consent", zap.String("user_id", u.ID.String()), zap.Error(err))
		return claims.ClaimMap{}
	}
	return stored
}

// consentSession is what the tokens of a consent say about u: the stored
// claims, the issuer's on top, and u's groups and roles when their scopes are
// granted. When the groups cannot be read the tokens do not mention them, which
// an application can tell from a person who is in none. When the roles cannot,
// there is no consent and the person tries again: a token that keeps silent
// about them would be taken for one that was not asked to say them.
func (h *AuthHandler) consentSession(c *fiber.Ctx, consentReq *hydra.ConsentRequest, u *user.User, granted []string, handle string) (*hydra.ConsentSession, error) {
	stored, issued := h.storedClaims(c, u), issuedFor(u)
	access, id := issued.AccessToken(stored), issued.IDToken(stored, granted)
	if h.groupClaims != nil && slices.Contains(granted, group.Scope) {
		groups, err := h.groupClaims(c.Context(), u.TenantID, u.ID)
		if err != nil {
			h.logger.Error("Failed to read a user's groups for consent", zap.String("user_id", u.ID.String()), zap.Error(err))
		}
		maps.Copy(access, groups)
		maps.Copy(id, groups)
	}
	if h.roles != nil && consentReq.Client != nil && slices.Contains(granted, approle.Scope) {
		told, err := h.roles.Tell(c.UserContext(), u.TenantID, u.ID, consentReq.Client.ClientID, grantedAudience(consentReq))
		if err != nil {
			return nil, fmt.Errorf("read a user's roles for consent: %w", err)
		}
		access = withRoles(access, told.Roles, told.InAccessToken)
		id = withRoles(id, told.Roles, true)
	}
	return &hydra.ConsentSession{
		AccessToken: withSession(access, h.authentications, consentReq.LoginSessionID, consentReq.Subject),
		IDToken:     idTokenWith(id, handle),
	}, nil
}

// GetConsentFlow tells the consent screen what to do with a consent flow:
// {"next":"redirect","redirect_to":…} when no question needs asking (the
// client skips consent, a silent or single-sign-on login),
// otherwise {"next":"form",…} with what to ask.
// GET /api/v1/consent-flows/:flow
func (h *AuthHandler) GetConsentFlow(c *fiber.Ctx) error {
	challenge := flowParam(c)

	// Get consent request from Hydra
	consentReq, err := h.hydraClient.GetConsentRequest(challenge)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	if redirectTo, ended, err := h.consentRefused(challenge, consentReq); err != nil {
		return respondFlowLookupError(c, err)
	} else if ended {
		return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": redirectTo})
	}

	// Get user information first
	userID, err := uuid.Parse(consentReq.Subject)
	if err != nil {
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "Invalid user ID")
	}
	user, err := h.userService.GetByID(userID)
	if err != nil {
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "User not found")
	}

	if redirectTo, settled, err := h.consentWithoutQuestion(c, challenge, consentReq, user); err != nil {
		h.logger.Error("Failed to auto-accept consent", zap.Error(err))
		return respondFlowLookupError(c, err)
	} else if settled {
		return c.JSON(fiber.Map{
			"next":        nextRedirect,
			"redirect_to": redirectTo,
		})
	}

	h.logger.Info("Showing consent page",
		zap.String("client_id", consentReq.Client.ClientID),
		zap.Bool("skip", consentReq.Skip))

	form := fiber.Map{
		"next":            nextForm,
		"flow":            challenge,
		"client_name":     consentReq.Client.ClientName,
		"client_logo_uri": consentReq.Client.LogoURI,
		"requested_scope": consentReq.RequestedScope,
		"user": fiber.Map{
			"email": user.Email,
			"name":  user.Name,
		},
	}
	if again := startAgain(consentReq.RequestURL); again != "" {
		form["restart_to"] = again
	}
	return c.JSON(form)
}

// ConsentWithoutScreen settles a consent flow at the moment the authorization
// server sends the browser over, when there is no question to put to the user
// (FlowSettler). Anything unexpected leaves it to the screen, which reports it.
func (h *AuthHandler) ConsentWithoutScreen(c *fiber.Ctx, flow string) (string, bool) {
	consentReq, err := h.hydraClient.GetConsentRequest(flow)
	if err != nil {
		return "", false
	}
	if redirectTo, ended, err := h.consentRefused(flow, consentReq); err != nil || ended {
		return redirectTo, ended
	}
	userID, err := uuid.Parse(consentReq.Subject)
	if err != nil {
		return "", false
	}
	user, err := h.userService.GetByID(userID)
	if err != nil {
		return "", false
	}
	redirectTo, settled, err := h.consentWithoutQuestion(c, flow, consentReq, user)
	if err != nil {
		h.logger.Error("Failed to auto-accept consent", zap.Error(err))
		return "", false
	}
	return redirectTo, settled
}

// consentWithoutQuestion accepts a consent flow whose user is not to be
// asked, and reports settled=false when they are.
//
// The user is not asked when their earlier answer is remembered, or when the
// client is registered to skip the question (its own application of the
// tenant). Nothing else decides this: not what is stored about the user, and
// not that they arrived on an existing session — a session says who the user
// is, not what they allowed this client.
//
// The authorization server reports the client's registration only as
// client.skip_consent; `skip` is true for a remembered consent alone.
func (h *AuthHandler) consentWithoutQuestion(c *fiber.Ctx, challenge string, consentReq *hydra.ConsentRequest, user *user.User) (string, bool, error) {
	skipsQuestion := consentReq.Client != nil && consentReq.Client.SkipConsent
	if !consentReq.Skip && !skipsQuestion {
		return "", false, nil
	}
	// Letting a client act for the user while they are away is the user's to
	// grant: a client registered to skip the question still asks it, unless
	// the user's earlier answer to it is remembered.
	if !consentReq.Skip && asksForDelegation(consentReq) {
		return "", false, nil
	}
	h.logger.Info("Consent continues without a question",
		zap.String("client_id", consentReq.Client.ClientID),
		zap.Bool("remembered", consentReq.Skip),
		zap.Bool("client_skips_consent", skipsQuestion),
		zap.String("challenge", challenge[:min(50, len(challenge))]+"..."))

	handle, granted, err := h.delegationFor(c, consentReq, user, consentReq.RequestedScope)
	if err != nil {
		return "", false, err
	}
	// It has to outlast the session, also one that goes on while it is used.
	rememberFor := autoConsentRememberedFor
	if session, ok := h.authentications.Lookup(consentReq.LoginSessionID, consentReq.Subject); ok && session.Slides > 0 {
		rememberFor = longestSlidingSession
	}
	session, err := h.consentSession(c, consentReq, user, granted, handle)
	if err != nil {
		return "", false, err
	}
	resp, err := h.hydraClient.AcceptConsentRequest(challenge, &hydra.AcceptConsentRequest{
		GrantScope:               granted,
		GrantAccessTokenAudience: grantedAudience(consentReq),
		Remember:                 true,
		RememberFor:              int(rememberFor.Seconds()),
		Session:                  session,
	})
	if err != nil {
		return "", false, err
	}
	return resp.RedirectTo, true, nil
}

// AcceptConsentRequest is the body of POST /api/v1/consent-flows/:flow/accept.
// Remember is the user's choice not to be asked again by this client; the
// answer is then kept until the user's consents are revoked.
type AcceptConsentRequest struct {
	GrantScope []string `json:"grant_scope"`
	Remember   bool     `json:"remember"`
}

// AcceptConsent grants the scopes the user approved on the consent screen.
// POST /api/v1/consent-flows/:flow/accept
func (h *AuthHandler) AcceptConsent(c *fiber.Ctx) error {
	challenge := flowParam(c)
	var req AcceptConsentRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.Refuse(c, 400, "invalid_request", "Invalid request body")
	}

	consentReq, err := h.hydraClient.GetConsentRequest(challenge)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	if redirectTo, ended, err := h.consentRefused(challenge, consentReq); err != nil {
		return respondFlowLookupError(c, err)
	} else if ended {
		return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": redirectTo})
	}

	// Get user information for session
	userID, err := uuid.Parse(consentReq.Subject)
	if err != nil {
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "Invalid user ID")
	}
	user, err := h.userService.GetByID(userID)
	if err != nil {
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "Failed to get user information")
	}

	handle, granted, err := h.delegationFor(c, consentReq, user, grantedOf(req.GrantScope, consentReq.RequestedScope))
	if err != nil {
		h.logger.Error("Failed to grant a delegation", zap.Error(err))
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "Failed to record the consent")
	}

	session, err := h.consentSession(c, consentReq, user, granted, handle)
	if err != nil {
		h.logger.Error("Failed to say what the tokens of a consent hold", zap.Error(err))
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "Failed to record the consent")
	}

	// Accept consent request
	audience := grantedAudience(consentReq)
	acceptBody := &hydra.AcceptConsentRequest{
		GrantScope:               granted,
		GrantAccessTokenAudience: audience,
		Remember:                 req.Remember,
		RememberFor:              0, // until revoked
		Session:                  session,
	}

	// Log detailed consent request data
	h.logger.Info("Sending consent accept to Hydra",
		zap.String("challenge", challenge),
		zap.Strings("grant_scope", granted),
		zap.Strings("grant_access_token_audience", audience),
		zap.Bool("remember", req.Remember),
		zap.String("user_id", user.ID.String()),
		zap.String("tenant_id", user.TenantID.String()))

	resp, err := h.hydraClient.AcceptConsentRequest(challenge, acceptBody)
	if err != nil {
		h.logger.Error("Failed to accept consent request",
			zap.Error(err),
			zap.String("challenge", challenge))
		return respondFlowLookupError(c, err)
	}

	h.logger.Info("Consent accepted, redirecting",
		zap.String("redirect_to", resp.RedirectTo),
		zap.String("user_id", user.ID.String()))

	h.logUserAudit(c, user, audit.ActionConsentGranted, map[string]any{
		"grant_scope": req.GrantScope,
		"audience":    audience,
		"client_id":   consentReq.Client.ClientID,
		"remember":    req.Remember,
	})

	return c.JSON(fiber.Map{
		"next":        nextRedirect,
		"redirect_to": resp.RedirectTo,
	})
}

// RejectConsent records that the user declined; the application receives
// access_denied. POST /api/v1/consent-flows/:flow/reject
func (h *AuthHandler) RejectConsent(c *fiber.Ctx) error {
	challenge := flowParam(c)

	// Resolve subject for audit actor before rejecting — best effort, ignore errors.
	var rejectingUser *user.User
	if consentReq, err := h.hydraClient.GetConsentRequest(challenge); err == nil && consentReq != nil && consentReq.Subject != "" {
		if uid, parseErr := uuid.Parse(consentReq.Subject); parseErr == nil {
			rejectingUser, _ = h.userService.GetByID(uid)
		}
	}

	resp, err := h.hydraClient.RejectConsentRequest(challenge, "access_denied", "User denied consent")
	if err != nil {
		h.logger.Error("Failed to reject consent request", zap.Error(err))
		return respondFlowLookupError(c, err)
	}

	if rejectingUser != nil {
		h.logUserAudit(c, rejectingUser, audit.ActionConsentRevoked, map[string]any{
			"reason": "user_denied",
		})
	}

	return c.JSON(fiber.Map{
		"next":        nextRedirect,
		"redirect_to": resp.RedirectTo,
	})
}

// LogoutResponse for logout API response. Where the application goes next is
// its own to decide: an address taken from the request and answered back
// unchecked would be one a caller could point anywhere.
type LogoutResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// Logout revokes all OAuth2 sessions for the AUTHENTICATED user (direct
// kill-switch via Hydra Admin API).
//
// SECURITY: the subject is derived solely from the validated bearer token
// (jwtAuth middleware → Hydra introspection), never from the request body. A
// caller can therefore revoke only their own sessions. The previous version
// trusted a body `subject`/`id_token` (the latter parsed WITHOUT signature
// verification), which let anyone force-logout any user by subject UUID.
func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	// Authenticated subject, established by jwtAuth.
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return apierror.RefuseWith(c, fiber.StatusUnauthorized, apierror.CodeForStatus(fiber.StatusUnauthorized), "Unauthorized", fiber.Map{"hint": "Send a valid 'Authorization: Bearer <access_token>' header."})
	}
	subject := userID.String()

	// Direct session revocation via Hydra Admin API — revokes every OAuth2
	// session for the authenticated subject only.
	err := h.hydraClient.RevokeUserSessions(subject)
	if errors.Is(err, hydra.ErrApplicationsNotNotified) {
		h.logger.Warn("Sessions revoked, but not every application was notified", zap.String("subject", subject), zap.Error(err))
		err = nil
	}
	if err != nil {
		h.logger.Error("Failed to revoke user sessions",
			zap.String("subject", subject),
			zap.Error(err))
		return apierror.RefuseWith(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to revoke sessions", fiber.Map{"hint": "The authorization server may be briefly unreachable. Try again, or sign out through the OpenID Connect logout flow."})
	}

	h.logger.Info("User sessions revoked successfully",
		zap.String("subject", subject))

	clientID, _ := c.Locals("client_id").(string)
	h.RecordSignOut(c, userID.String(), clientID, true)

	return c.JSON(LogoutResponse{
		Success: true,
		Message: "Logout successful - all sessions revoked",
	})
}

// NOTE: The public self-registration endpoint (RegisterRequest + Register) was
// removed — onboarding is invitation-only. Users are created via the invitation
// accept flow (pkg/invitation) or by an admin. See decision D-a/B.

// ProfileMe - Get current authenticated user's profile
// Requires JWT middleware to be applied
func (h *AuthHandler) ProfileMe(c *fiber.Ctx) error {
	// Get user ID from JWT context (set by JWT middleware)
	userIDValue := c.Locals("user_id")
	if userIDValue == nil {
		h.logger.Error("user_id not found in context - JWT middleware not applied?")
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "User ID not found in context")
	}

	userID, ok := userIDValue.(uuid.UUID)
	if !ok {
		h.logger.Error("user_id in context is not a UUID")
		return apierror.Refuse(c, 500, apierror.CodeForStatus(500), "Invalid user ID format in context")
	}

	// Get user from database
	user, err := h.userService.GetByID(userID)
	if err != nil {
		h.logger.Error("Failed to get user by ID",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		return apierror.Refuse(c, 404, apierror.CodeForStatus(404), "User not found")
	}

	// What the token may say about the user is what its scopes name, as at
	// userinfo: the address (and whether it is verified) with email, the name
	// with profile. An application that asked for openid alone learns who
	// signed in, not their address.
	scopes, _ := c.Locals("token_scopes").([]string)
	granted := func(scope string) bool { return slices.Contains(scopes, scope) }
	profile := fiber.Map{
		"id": user.ID,
		// Whether the account has a password — the account screen offers to
		// change it, or to set one.
		"has_password": user.PasswordHash != "",
		"created_at":   user.CreatedAt,
		"updated_at":   user.UpdatedAt,
	}
	if granted("email") {
		profile["email"] = user.Email
		profile["email_verified"] = user.EmailVerified
	}
	if granted("profile") {
		profile["name"] = user.Name
	}
	return c.JSON(profile)
}

// respondInvalidCredentials answers a failed password check without ending
// the login flow. Rejecting the Hydra login request here would send the user
// back to the application with an OAuth error after a single typo; the
// challenge stays valid, so the login screen can show the error and let them
// retry (attempts are bounded by the login rate limit). Unknown email and
// wrong password produce the same answer so the response does not reveal
// which accounts exist.
func respondInvalidCredentials(c *fiber.Ctx) error {
	return apierror.Refuse(c, fiber.StatusUnauthorized, "invalid_credentials", "Invalid email or password")
}

// respondSignInMethodNotAllowed answers a sign-in attempt with a method the
// client has not enabled. The screen hides such methods; this is the server's
// own check.
func respondSignInMethodNotAllowed(c *fiber.Ctx) error {
	return apierror.Refuse(c, fiber.StatusForbidden, "sign_in_method_not_allowed", "This sign-in method is not available for this application.")
}
