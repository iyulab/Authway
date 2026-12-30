package handler

import (
	"authway/apps/central/api/pkg/apierror"
	"context"
	"net/url"
	"slices"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"
)

// GetLoginFlow tells the sign-in screen what to do with a login flow:
//
//   - {"next":"redirect","redirect_to":…} — no form is needed. Either the user
//     already has a session in the client's tenant and the flow was accepted,
//     or a stale session was cleared and the flow restarts.
//   - {"next":"form","flow":…,"client":{…}} — show the sign-in form.
//     client.sign_in_methods lists what to offer ("email" for the password
//     form, then social providers): what the client allows and this
//     deployment can actually run. signup_mode is the tenant's, the same for
//     every address (see SignupMode in the contract).
//   - 410 flow_expired — the flow is over: it ran out, or somebody signed in to
//     it. The authorization server still describes the latter, but would send
//     the application an answer it has already used.
func (h *AuthHandler) GetLoginFlow(c *fiber.Ctx) error {
	flow := flowParam(c)

	if _, _, over := h.flows.accepted.Recall(flow); over {
		return respondFlowLookupError(c, hydra.ErrFlowExpired)
	}

	loginReq, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil {
		h.logger.Warn("Failed to get login request from Hydra", zap.Error(err))
		return respondFlowLookupError(c, err)
	}

	requestedClient, err := h.clientService.GetByClientID(loginReq.Client.ClientID)
	if err != nil {
		h.logger.Error("OAuth client is not registered in Authway",
			zap.String("client_id", loginReq.Client.ClientID), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadRequest, "client_not_registered", "This application is not registered with Authway.")
	}
	if !h.clientService.InForce(requestedClient) {
		resp, err := h.hydraClient.RejectLoginRequest(flow, "unauthorized_client", clientTurnedOff)
		if err != nil {
			return respondFlowLookupError(c, err)
		}
		return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": resp.RedirectTo})
	}
	if refusal := targetRefusal(resourcesIn(loginReq.RequestURL), requestedClient.Audience); refusal != "" {
		resp, err := h.hydraClient.RejectLoginRequest(flow, errInvalidTarget, refusal)
		if err != nil {
			return respondFlowLookupError(c, err)
		}
		return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": resp.RedirectTo})
	}

	if step, settled, err := h.loginWithoutForm(c.Context(), flow, loginReq, requestedClient); err != nil {
		return respondFlowLookupError(c, err)
	} else if settled {
		return c.JSON(step)
	}

	methods := h.signInMethods.SignInMethodsFor(requestedClient)
	if h.offersPasskey(requestedClient) {
		methods = append(methods, "passkey")
	}
	signupMode := h.signupModeOf(requestedClient.TenantID)
	if requestedClient.SystemKind == client.SystemKindConsole {
		// Whoever may sign up in the tenant may not administer it: access to
		// the console is given.
		signupMode = tenant.SignupModeClosed
	}
	signupApproval := tenant.SignupApprovalAuto
	if h.approvesSignup != nil && signupMode != tenant.SignupModeClosed && h.approvesSignup(requestedClient.TenantID) {
		signupApproval = tenant.SignupApprovalAdmin
	}
	form := fiber.Map{
		"next":            nextForm,
		"flow":            flow,
		"client_name":     loginReq.Client.ClientName,
		"client_logo_uri": loginReq.Client.LogoURI,
		"requested_scope": loginReq.RequestedScope,
		"signup_mode":     signupMode,
		"signup_approval": signupApproval,
		"client": fiber.Map{
			"client_id":       requestedClient.ClientID,
			"sign_in_methods": methods,
		},
		"hints": requestHints(loginReq, methods),
	}
	if again := startAgain(loginReq.RequestURL); again != "" {
		form["restart_to"] = again
	}
	withSignupContact(form, h.signupContact, requestedClient.TenantID)
	if h.signupDomains != nil && signupMode == tenant.SignupModeDomains {
		if domains := h.signupDomains(requestedClient.TenantID); len(domains) > 0 {
			form["signup_domains"] = domains
		}
	}
	if h.testAccounts != nil && !requestedClient.System {
		choices, err := h.testAccounts.Choices(c.Context(), requestedClient.TenantID)
		if err != nil {
			h.logger.Error("Failed to list the test accounts of a login flow", zap.Error(err))
		} else if len(choices) > 0 {
			form["test_accounts"] = choices
		}
	}
	return c.JSON(form)
}

// clientTurnedOff is what an application is told when a sign-in to it is
// ended because an administrator turned it off. The authorization server
// refuses a new request for it by itself (it is registered with no grants);
// a flow already under way is ended here, at the login or the consent step.
const clientTurnedOff = "This application is turned off."

const signInAgain = "Sign in again."

// endOutdated ends a session that rests on credentials its user no longer has,
// and answers where its browser goes: the same request started again as one
// that asks for a sign-in, or what reject answers where that cannot be.
func (h *AuthHandler) endOutdated(sessionID string, u *user.User, requestURL string, reject func() (*hydra.LoginResponse, error)) (string, error) {
	h.logger.Warn("Ending a session opened with credentials its user no longer has", zap.String("user_id", u.ID.String()))
	if err := h.hydraClient.EndSession(sessionID); err != nil {
		return "", err
	}
	if !asksForNoPrompt(requestURL) {
		if restart, ok := askingForSignIn(requestURL); ok {
			return restart, nil
		}
	}
	resp, err := reject()
	if err != nil {
		return "", err
	}
	return resp.RedirectTo, nil
}

// consentOutdated ends a consent flow whose user is suspended, or replaced the
// credentials they signed in to it with, since.
func (h *AuthHandler) consentOutdated(challenge string, consentReq *hydra.ConsentRequest) (redirectTo string, ended bool, err error) {
	id, err := uuid.Parse(consentReq.Subject)
	if err != nil {
		return "", false, nil // the steps that follow answer it
	}
	u, err := h.userService.GetByID(id)
	if err != nil {
		return "", false, nil
	}
	stale, err := h.authentications.Outdated(consentReq.LoginSessionID, u)
	if err != nil {
		return "", false, err
	}
	if !stale && u.Active {
		return "", false, nil
	}
	redirectTo, err = h.endOutdated(consentReq.LoginSessionID, u, consentReq.RequestURL, func() (*hydra.LoginResponse, error) {
		return h.hydraClient.RejectConsentRequest(challenge, "login_required", signInAgain)
	})
	return redirectTo, err == nil, err
}

// consentRefused ends a consent flow that is not to be granted, answering the
// address the browser goes to: its user must sign in again (consentOutdated),
// its client is turned off, or the request names a resource server the client
// may not have. The login step refuses both
// already; a flow that reached consent without the screen asking it is
// refused here. ended=false when the consent may go on.
func (h *AuthHandler) consentRefused(challenge string, consentReq *hydra.ConsentRequest) (redirectTo string, ended bool, err error) {
	if redirectTo, ended, err := h.consentOutdated(challenge, consentReq); err != nil || ended {
		return redirectTo, ended, err
	}
	if consentReq.Client == nil {
		return "", false, nil
	}
	client, err := h.clientService.GetByClientID(consentReq.Client.ClientID)
	if err != nil {
		return "", false, nil
	}
	code, description := "", ""
	if !h.clientService.InForce(client) {
		code, description = "unauthorized_client", clientTurnedOff
	} else if refusal := targetRefusal(resourcesIn(consentReq.RequestURL), client.Audience); refusal != "" {
		code, description = errInvalidTarget, refusal
	} else {
		return "", false, nil
	}
	resp, err := h.hydraClient.RejectConsentRequest(challenge, code, description)
	if err != nil {
		return "", false, err
	}
	return resp.RedirectTo, true, nil
}

// requestHints is what the application's authorization request asked of the
// sign-in screen: which way of signing in to start with, whose address to
// expect, which language to speak. The screen only ever sees a flow id, so
// the request's own parameters reach it through here or not at all.
//
// They are hints. The way of signing in is passed on only when it is one the
// screen is offering anyway (methods); the others are the application's word
// about the user, for the screen's convenience, and decide nothing.
func requestHints(loginReq *hydra.LoginRequest, methods []string) fiber.Map {
	hints := fiber.Map{}
	// "connection" is not an OpenID Connect parameter; the authorization
	// server keeps it only as part of the request's address.
	if request, err := url.Parse(loginReq.RequestURL); err == nil {
		if connection := request.Query().Get("connection"); connection != "" && slices.Contains(methods, connection) {
			hints["sign_in_method"] = connection
		}
	}
	if oidc := loginReq.OIDCContext; oidc != nil {
		if oidc.LoginHint != "" {
			hints["login_hint"] = oidc.LoginHint
		}
		if len(oidc.UILocales) > 0 {
			hints["ui_locales"] = oidc.UILocales
		}
	}
	return hints
}

// LoginWithoutScreen settles a login flow at the moment the authorization
// server sends the browser over, when the browser's session already answers
// it (FlowSettler). The screen would be told the same thing if it were opened
// — it is not opened, so a reused session costs no page load.
func (h *AuthHandler) LoginWithoutScreen(c *fiber.Ctx, flow string) (string, bool) {
	loginReq, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil || loginReq.Client == nil {
		return "", false
	}
	requestedClient, err := h.clientService.GetByClientID(loginReq.Client.ClientID)
	if err != nil {
		return "", false
	}
	if !h.clientService.InForce(requestedClient) {
		resp, err := h.hydraClient.RejectLoginRequest(flow, "unauthorized_client", clientTurnedOff)
		if err != nil {
			return "", false
		}
		return resp.RedirectTo, true
	}
	// A resource server the application may not name is refused before
	// anyone is asked to sign in (RFC 8707 section 2).
	if refusal := targetRefusal(resourcesIn(loginReq.RequestURL), requestedClient.Audience); refusal != "" {
		resp, err := h.hydraClient.RejectLoginRequest(flow, errInvalidTarget, refusal)
		if err != nil {
			return "", false
		}
		return resp.RedirectTo, true
	}
	step, settled, err := h.loginWithoutForm(c.Context(), flow, loginReq, requestedClient)
	if err != nil || !settled {
		return "", false
	}
	redirectTo, _ := step["redirect_to"].(string)
	return redirectTo, redirectTo != ""
}

// loginWithoutForm settles a login flow that needs no form: the browser has a
// session this client can use, or the application asked for an answer without
// a prompt and there is no such session. A browser whose session is of no use
// to this client is sent back to the authorization server with the request
// asking for a sign-in (see askingForSignIn): the form is shown on that one.
// It reports settled=false when the user has to sign in on this flow.
func (h *AuthHandler) loginWithoutForm(ctx context.Context, flow string, loginReq *hydra.LoginRequest, requestedClient *client.Client) (fiber.Map, bool, error) {
	if !loginReq.Skip || loginReq.Subject == "" {
		return nil, false, nil
	}
	if step, settled, err := h.skipLoginForm(ctx, flow, loginReq, requestedClient); err != nil || settled {
		return step, settled, err
	}
	if !asksForNoPrompt(loginReq.RequestURL) {
		restart, ok := askingForSignIn(loginReq.RequestURL)
		if !ok {
			return nil, false, nil
		}
		return fiber.Map{"next": nextRedirect, "redirect_to": restart}, true, nil
	}
	// The application asked for an answer without the user being shown
	// anything, and the browser's session is not one this client can use.
	// The answer is "sign-in required", not a form.
	resp, err := h.hydraClient.RejectLoginRequest(flow, "login_required", "The browser has no session for this application.")
	if err != nil {
		return nil, false, err
	}
	return fiber.Map{"next": nextRedirect, "redirect_to": resp.RedirectTo}, true, nil
}

// skipLoginForm handles a flow Hydra marks as skippable (the browser already
// has a session for loginReq.Subject). It reports handled=false when the form
// must be shown anyway — the session is over, or belongs to a different tenant
// than the client, so single sign-on does not apply.
func (h *AuthHandler) skipLoginForm(ctx context.Context, flow string, loginReq *hydra.LoginRequest, requestedClient *client.Client) (fiber.Map, bool, error) {
	clearSession := func(reason string) (fiber.Map, bool, error) {
		h.logger.Warn("Clearing a session that no longer maps to a user",
			zap.String("subject", loginReq.Subject), zap.String("reason", reason))
		logBestEffortRevocation(h.logger, "Clearing a session with no user", loginReq.Subject, h.hydraClient.RevokeUserSessions(loginReq.Subject))
		// The session is gone, so the same request starts again as one that
		// asks for a sign-in. Rejecting it would send the browser back to the
		// application with an error. An application that asked for no prompt
		// is owed that answer.
		if !asksForNoPrompt(loginReq.RequestURL) {
			if restart, ok := askingForSignIn(loginReq.RequestURL); ok {
				return fiber.Map{"next": nextRedirect, "redirect_to": restart, "session_cleared": true}, true, nil
			}
		}
		resp, err := h.hydraClient.RejectLoginRequest(flow, "login_required", "Please login again")
		if err != nil {
			return nil, false, err
		}
		return fiber.Map{"next": nextRedirect, "redirect_to": resp.RedirectTo, "session_cleared": true}, true, nil
	}

	userID, err := uuid.Parse(loginReq.Subject)
	if err != nil {
		return clearSession("subject is not a user id")
	}
	sessionUser, err := h.userService.GetByID(userID)
	if err != nil {
		return clearSession("user not found")
	}
	// An account a program operates signs in by ticket, once per client; it
	// is given no session, and one it has anyway is not reused.
	if sessionUser.IsAutomation() {
		return clearSession("an automation account has no session")
	}
	if sessionUser.IsTest() {
		if h.testAccounts == nil {
			return clearSession("test accounts are off")
		}
		if requestedClient.System {
			return nil, false, nil
		}
	}
	if stale, err := h.authentications.Outdated(loginReq.SessionID, sessionUser); err != nil {
		return nil, false, err
	} else if stale {
		redirectTo, err := h.endOutdated(loginReq.SessionID, sessionUser, loginReq.RequestURL, func() (*hydra.LoginResponse, error) {
			return h.hydraClient.RejectLoginRequest(flow, "login_required", signInAgain)
		})
		if err != nil {
			return nil, false, err
		}
		return fiber.Map{"next": nextRedirect, "redirect_to": redirectTo, "session_cleared": true}, true, nil
	}
	if sessionUser.TenantID != requestedClient.TenantID {
		h.logger.Info("Session belongs to another tenant — showing the sign-in form",
			zap.String("user_tenant_id", sessionUser.TenantID.String()),
			zap.String("client_tenant_id", requestedClient.TenantID.String()))
		return nil, false, nil
	}

	// A reused session was authenticated earlier: its tokens say how it was
	// then, not that anything was proved now.
	earlier, _ := h.authentications.Lookup(loginReq.SessionID, sessionUser.ID.String())
	if earlier.over(time.Now()) {
		h.logger.Info("Session is over — asking for a sign-in", zap.String("user_id", sessionUser.ID.String()))
		return nil, false, nil
	}
	amr := earlier.Methods

	h.logger.Info("SSO login", zap.String("user_id", sessionUser.ID.String()))

	// The session answers who the user is, not that they have accepted what
	// their tenant asks of them now: a document may have been revised since.
	due, err := h.flows.owed(sessionUser)
	if err != nil {
		return nil, false, err
	}
	if len(due) > 0 {
		return h.sessionOwesTerms(flow, loginReq, sessionUser, amr, due)
	}

	redirectTo, err := h.flows.reuse(flow, loginReq.SessionID, sessionUser, amr)
	if err != nil {
		return nil, false, err
	}
	return fiber.Map{"next": nextRedirect, "redirect_to": redirectTo, "sso": true}, true, nil
}
