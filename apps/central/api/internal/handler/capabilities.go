package handler

import (
	"github.com/gofiber/fiber/v2"

	"authway/apps/central/api/pkg/tenant"
)

// CapabilitiesHandler answers what this deployment offers, so the login UI
// and the admin console show only features that work here. Another Authway
// implementation (for example a single-tenant one) answers the same document
// with its own values.
type CapabilitiesHandler struct {
	social *SocialHandler
	// exchanges is whether a client can exchange a delegation (RFC 8693).
	exchanges bool
	// agents is whether an agent can ask for access to a tenant.
	agents bool
	// tickets is whether a sign-in ticket can be exchanged for an access token.
	tickets bool
	// accessTokens is whether a person's access token can be exchanged for one
	// of another resource server.
	accessTokens bool
	// applicationRoles is whether tokens say a person's roles, read again at
	// each refresh: that takes the token hook.
	applicationRoles bool
	// approvals is whether a client can ask a user to approve an action.
	approvals bool
	// passkeys is whether users can sign in with, and register, passkeys.
	passkeys bool
	// breachedPasswords is whether a password that is set is checked against
	// known data breaches.
	breachedPasswords bool
	// testAccounts is whether test accounts can be chosen at sign-in.
	testAccounts bool
}

// OffersTestAccounts reports test_accounts as offered.
func (h *CapabilitiesHandler) OffersTestAccounts() *CapabilitiesHandler {
	h.testAccounts = true
	return h
}

// ChecksBreachedPasswords reports breached_password_check as offered.
func (h *CapabilitiesHandler) ChecksBreachedPasswords() *CapabilitiesHandler {
	h.breachedPasswords = true
	return h
}

// OffersPasskeys reports passkeys as offered.
func (h *CapabilitiesHandler) OffersPasskeys() *CapabilitiesHandler {
	h.passkeys = true
	return h
}

// TakesApprovalRequests reports approval_requests as offered.
func (h *CapabilitiesHandler) TakesApprovalRequests() *CapabilitiesHandler {
	h.approvals = true
	return h
}

// ExchangesDelegations reports token_exchange as offered.
func (h *CapabilitiesHandler) ExchangesDelegations() *CapabilitiesHandler {
	h.exchanges = true
	return h
}

// GivesAgentsAccess reports agent_access as offered.
func (h *CapabilitiesHandler) GivesAgentsAccess() *CapabilitiesHandler {
	h.agents = true
	return h
}

// TellsApplicationRoles reports application_roles as offered.
func (h *CapabilitiesHandler) TellsApplicationRoles() *CapabilitiesHandler {
	h.applicationRoles = true
	return h
}

// ExchangesTickets reports ticket_exchange as offered.
func (h *CapabilitiesHandler) ExchangesTickets() *CapabilitiesHandler {
	h.tickets = true
	return h
}

// ExchangesAccessTokens reports access_token_exchange as offered.
func (h *CapabilitiesHandler) ExchangesAccessTokens() *CapabilitiesHandler {
	h.accessTokens = true
	return h
}

func NewCapabilitiesHandler(social *SocialHandler) *CapabilitiesHandler {
	return &CapabilitiesHandler{social: social}
}

// Get serves GET /api/v1/capabilities.
//
//   - multi_tenant: tenants are a dimension of the admin API
//   - providers: social providers this deployment has credentials for (a
//     client may add its own credentials for some of them)
//   - magic_link: emailed sign-in links (opened in the browser that started
//     the sign-in) complete a login flow
//   - mfa: second factors a user can enrol
//   - signup_modes: the values a tenant's signup_mode accepts
//   - signup_approvals: the values a tenant's signup_approval accepts
//   - account_deletion: a signed-in user can delete their own account
//     (DELETE /api/v1/profile/me)
//   - custom_claims: claims stored for a user by an administrator or a
//     tenant's service credential go into the user's tokens
//     (GET/PATCH /api/v1/users/{id}/claims)
//   - backchannel_logout: a client that registers backchannel_logout_uri is
//     told there when a user's session ends (OpenID Connect Back-Channel
//     Logout 1.0)
//   - token_introspection: a confidential client can ask whether a token of
//     its tenant is still good (POST /api/v1/oauth2/introspect, RFC 7662)
//   - device_authorization: a device without a usable browser or keyboard
//     signs in with a code the user types elsewhere (RFC 8628, discovery's
//     device_authorization_endpoint; clients register the device_code grant)
//   - terms_acceptance: a tenant names documents its users accept at
//     sign-in; a login flow owes the terms step until they have accepted the
//     current versions (/api/v1/tenants/{id}/terms)
//   - m2m_clients: a tenant's service credential issues machine-to-machine
//     clients for the tenant's own APIs within what an administrator
//     registered (/api/v1/m2m-clients, /api/v1/tenants/{id}/m2m-policy)
//   - administrator_created_accounts: an administrator creates an account
//     without mail, of a person or a program, and asks for single-use
//     sign-in tickets it signs in with (POST /api/v1/users,
//     /api/v1/users/{id}/sign-in-tickets, /api/v1/login-flows/{flow}/ticket)
//   - test_accounts: an installation that is not production lets anyone at its
//     login screen sign in as an account made for trying applications
//     (/api/v1/test-accounts, /api/v1/login-flows/{flow}/test-account)
//   - login_domains: a tenant registers and proves hosts for its login
//     screen; a client that names one has its sign-in and consent screens
//     open there (/api/v1/tenants/{id}/login-domains)
//   - client_metadata_documents: a client may use the address of its
//     metadata document as its client_id; a tenant that trusts the address
//     lets it in (/api/v1/tenants/{id}/client-metadata-policy)
//   - token_exchange: a client a user granted a delegation exchanges it at
//     the token endpoint for an access token whose subject is the user and
//     whose actor (act) is the client (RFC 8693)
//   - agent_access: a program asks for access to a tenant and an owner
//     approves it once on the console, for a time
//     (/api/v1/agent-access-requests)
//   - ticket_exchange: a sign-in ticket of an account a program operates is
//     exchanged at the token endpoint for an access token, without a browser
//     (RFC 8693)
//   - access_token_exchange: a client an administrator let do so exchanges the
//     access token of a person who is using it for one of another resource
//     server (RFC 8693)
//   - approval_requests: a client acting for a user asks them to approve one
//     action while they are away (POST /oauth2/approval-requests); the user
//     answers on the approval screen, and the client polls the token endpoint
//     for a token bound to the approval
//   - passkeys: a user registers passkeys on the account screen and signs in
//     with them (WebAuthn; /api/v1/users/passkeys, /login-flows/{flow}/passkey)
//   - breached_password_check: a password that is being set is refused
//     (400 password_breached) when it is in a known data breach; only the
//     first five characters of its hash are sent out, and when the check
//     cannot be made the password is accepted
//   - client_provider_apps: an application carries the credentials of its own
//     social-provider apps (google_oauth_enabled, google_client_id, ...)
//   - webhooks: an administrator registers webhooks that are told of the
//     events of the tenant (/api/v1/webhooks, Standard Webhooks)
//   - email_change: where the tenant's setting email_change is on, a person
//     moves their account to another address with a code sent to it, and the
//     old address can undo that for a week (/api/v1/users/email-change)
//   - signed_in_devices: a person sees on the account screen which browsers
//     they are signed in on and since when (/api/v1/users/signed-in-devices)
//   - groups: a tenant names groups of its people; an application asks for the
//     scope groups to have a person's in the tokens (/api/v1/groups)
//   - application_roles: an application declares its roles, administrators give
//     them to people and groups, and it asks for the scope roles to have a
//     person's in the tokens (/api/v1/applications)
//   - access_evaluation: an application asks whether a person may do something
//     (POST /access/v1/evaluation, OpenID AuthZEN Authorization API 1.0)
//   - ciba: decoupled approval in the shape of OpenID CIBA (with an ID token)
//     — not offered
func (h *CapabilitiesHandler) Get(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"multi_tenant":                   true,
		"providers":                      h.social.ConfiguredProviders(),
		"magic_link":                     true,
		"mfa":                            []string{"totp"},
		"signup_modes":                   []string{tenant.SignupModeClosed, tenant.SignupModeDomains, tenant.SignupModeOpen},
		"signup_approvals":               []string{tenant.SignupApprovalAuto, tenant.SignupApprovalAdmin},
		"account_deletion":               true,
		"custom_claims":                  true,
		"backchannel_logout":             true,
		"token_introspection":            true,
		"device_authorization":           true,
		"terms_acceptance":               true,
		"m2m_clients":                    true,
		"client_metadata_documents":      true,
		"administrator_created_accounts": true,
		"login_domains":                  true,
		"test_accounts":                  h.testAccounts,
		"token_exchange":                 h.exchanges,
		"agent_access":                   h.agents,
		"ticket_exchange":                h.tickets,
		"access_token_exchange":          h.accessTokens,
		"approval_requests":              h.approvals,
		"passkeys":                       h.passkeys,
		"breached_password_check":        h.breachedPasswords,
		"webhooks":                       true,
		"email_change":                   true,
		"signed_in_devices":              true,
		"groups":                         true,
		"application_roles":              h.applicationRoles,
		"access_evaluation":              true,
		"client_provider_apps":           true,
		"ciba":                           false,
	})
}
