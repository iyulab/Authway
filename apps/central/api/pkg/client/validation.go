package client

import (
	"authway/apps/central/api/pkg/apierror"
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"authway/apps/central/api/internal/hydra"

	"github.com/google/uuid"
)

// validateClientConfig checks the combination of public/grant_types/secret/origins
// for internally inconsistent setups. Returns the first error found.
//
// This catches the ASP.NET-on-PKCE foot-gun (issue
// `aspnet-confidential-guidance-gap`): a server-side web app registered as a
// `public` client appears to work through the consent screen, then fails at
// `/signin-oidc` with Hydra `invalid_client` because ASP.NET sends
// `client_secret_post` while the registered method is `none`. Catching the
// mismatch at registration is much cheaper than debugging the runtime symptom.
//
// fromDocument says the client is registered from its metadata document
// (pkg/clientdoc), not set up by an administrator: the browser origins an
// administrator is reminded of are not asked of it.
func validateClientConfig(public bool, clientSecret string, grantTypes []string, redirectURIs []string, allowedOrigins []string, fromDocument bool) *apierror.Refusal {
	gt := normalizeGrantTypes(grantTypes)

	if cerr := validateGrantTypes(gt); cerr != nil {
		return cerr
	}
	if cerr := validateRedirectURIForm(redirectURIs); cerr != nil {
		return cerr
	}

	if public {
		// Public clients (SPA, native, mobile) must NOT carry a client_secret —
		// it's a leaked credential by definition (RFC 6749 §2.1).
		if strings.TrimSpace(clientSecret) != "" {
			return &apierror.Refusal{
				Code:    "public_client_with_secret",
				Field:   "client_secret",
				Message: "Public clients must not be assigned a client_secret",
				Hint:    "Either set public=false (confidential, recommended for ASP.NET / Next.js / Blazor Server / any backend), or omit client_secret and use PKCE (recommended for SPA / native / mobile).",
			}
		}

		// Public clients use PKCE — the client_credentials grant requires a
		// confidential client.
		if containsAny(gt, "client_credentials") {
			return &apierror.Refusal{
				Code:    "public_client_with_client_credentials",
				Field:   "grant_types",
				Message: "Public clients cannot use the client_credentials grant",
				Hint:    "Machine-to-machine (M2M) clients must be confidential — set public=false.",
			}
		}

		// authorization_code in a browser context needs CORS allow-list. A
		// native app has no origin to list.
		if !fromDocument && containsAny(gt, "authorization_code") && usesBrowserRedirect(redirectURIs) && len(allowedOrigins) == 0 {
			return &apierror.Refusal{
				Code:    "public_client_missing_allowed_origins",
				Field:   "allowed_origins",
				Message: "Public clients with authorization_code need allowed_origins for browser CORS",
				Hint:    "Add the SPA origin (e.g. https://app.example.com) so the reverse proxy can validate cross-origin token requests.",
			}
		}
		return validateRedirectURIRequirement(gt, redirectURIs)
	}

	// Confidential clients (server-side web apps, M2M, backend services).
	return validateRedirectURIRequirement(gt, redirectURIs)
}

// supportedGrantTypes are the grants the authorization server serves to a
// registered client. Others are refused rather than stored: implicit cannot
// be used (a client is registered for the code response type only), the
// resource owner password grant is not offered (RFC 9700 §2.4 says it MUST
// NOT be used), and an unknown name would be kept as configuration that
// does nothing.
var supportedGrantTypes = []string{"authorization_code", "refresh_token", "client_credentials", deviceCodeGrant, TokenExchangeGrant}

func validateGrantTypes(normalizedGrants []string) *apierror.Refusal {
	for _, g := range normalizedGrants {
		if !containsAny(supportedGrantTypes, g) {
			return &apierror.Refusal{
				Code:    "unsupported_grant_type",
				Field:   "grant_types",
				Message: fmt.Sprintf("%q is not a grant this provider offers", g),
				Hint:    "Use authorization_code (with refresh_token for renewals), client_credentials for machine-to-machine, " + deviceCodeGrant + " for devices without a browser, or " + TokenExchangeGrant + " to act for a user who delegated to the client.",
			}
		}
	}
	return nil
}

// validateAccessTokenStrategy accepts "" (inherit the deployment-wide strategy)
// alongside the two real formats.
//
// This cannot be a `validate:"omitempty,oneof=jwt opaque"` struct tag. On the
// update request the field is a *string, and `omitempty` does NOT short-circuit
// for a non-nil pointer to "" — the validator dereferences it and `oneof` then
// rejects the empty value. That would make the un-pin signal (`""`, the console's
// "Default (inherit)" option) un-submittable, so a client pinned to jwt could
// never be returned to inheriting. Empirically confirmed; see
// TestUpdateClientRequest_AccessTokenStrategyValidation.
func validateAccessTokenStrategy(strategy string) *apierror.Refusal {
	switch strategy {
	case "", "jwt", "opaque":
		return nil
	}
	return &apierror.Refusal{
		Code:    "invalid_access_token_strategy",
		Field:   "access_token_strategy",
		Message: "access_token_strategy must be \"jwt\", \"opaque\", or empty",
		Hint:    "Use \"jwt\" for offline validation by a resource server, \"opaque\" to pin the revocable format, or omit the field (empty) to inherit the deployment-wide setting.",
	}
}

// validateRedirectURIRequirement enforces redirect_uris only for grants that
// actually redirect the user-agent back to the client (RFC 6749 §3.1.2, §4.1.1).
//
// Requiring it unconditionally forces machine-to-machine registrations
// (`client_credentials`, which never redirects) to invent a dummy URI. That dummy
// then propagates into post_logout_redirect_uris and becomes
// permanent configuration pollution for a URI that is never used.
//
// Runs last so that client-type violations (secret-on-public, wrong grant) are
// reported first — those describe *what the client is*, this one only describes
// what it is missing.
func validateRedirectURIRequirement(normalizedGrants []string, redirectURIs []string) *apierror.Refusal {
	if !containsAny(normalizedGrants, "authorization_code") {
		return nil
	}
	if len(redirectURIs) > 0 {
		return nil
	}
	return &apierror.Refusal{
		Code:    "redirect_grant_without_redirect_uris",
		Field:   "redirect_uris",
		Message: "Clients using authorization_code must declare at least one redirect_uri",
		Hint:    "Add the callback URL the authorization server redirects to (e.g. https://app.example.com/signin-oidc). Machine-to-machine clients using only client_credentials do not need one.",
	}
}

// validateRedirectURIForm requires each redirect URI to be absolute and to
// carry no fragment (RFC 6749 §3.1.2). Any scheme is allowed: a native app
// may be called back on a private-use scheme such as
// `com.example.app:/oauth2redirect` (RFC 8252 §7.1), which has no host.
func validateRedirectURIForm(redirectURIs []string) *apierror.Refusal {
	for _, raw := range redirectURIs {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || (u.Host == "" && u.Path == "" && u.Opaque == "") || u.Fragment != "" || strings.Contains(raw, "#") {
			return &apierror.Refusal{
				Code:    "invalid_redirect_uri",
				Field:   "redirect_uris",
				Message: fmt.Sprintf("%q is not a usable redirect URI", raw),
				Hint:    "Use an absolute URI without a fragment: https://app.example.com/callback for a web app, http://127.0.0.1/callback or com.example.app:/callback for a native app.",
			}
		}
	}
	return nil
}

// usesBrowserRedirect reports whether any redirect URI returns the user to a
// web page — an https URL, or http to a named host. A native app is called
// back on a loopback IP literal (RFC 8252 §7.3) or a private-use URI scheme
// (§7.1); it makes no cross-origin browser request, so it has no origin to
// allow. `localhost` counts as a web page: it is where a browser app runs
// during development, and RFC 8252 §8.3 tells native apps to use the IP
// literal instead.
func usesBrowserRedirect(redirectURIs []string) bool {
	for _, raw := range redirectURIs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			return true
		}
		switch strings.ToLower(u.Scheme) {
		case "https":
			return true
		case "http":
			if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
				return true
			}
		}
	}
	return false
}

// OnDevice reports whether the client is an application installed on a person's
// device — a command-line tool, a desktop or mobile app: a public client whose
// every redirect URI stays on the device, or that needs none because it shows a
// code (deviceCodeGrant). It borrows a browser to sign in and keeps its tokens
// itself. `localhost` counts here, unlike in usesBrowserRedirect: such tools use
// it, and a page there is one under development.
func (c *Client) OnDevice() bool {
	if !c.Public {
		return false
	}
	for _, raw := range c.RedirectURIs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || strings.EqualFold(u.Scheme, "https") {
			return false
		}
		if ip := net.ParseIP(u.Hostname()); strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
			return false
		}
	}
	return len(c.RedirectURIs) > 0 || slices.Contains(c.GrantTypes, deviceCodeGrant)
}

// deviceCodeGrant is the device authorization grant (RFC 8628): a device
// without a usable browser or keyboard shows a code, the user approves it on
// another screen, and the device polls for its tokens. It needs no redirect
// URI, and a public client may use it — it is meant for exactly those.
const deviceCodeGrant = "urn:ietf:params:oauth:grant-type:device_code"

// TokenExchangeGrant (RFC 8693) is how a client acts for a user who is not
// there: it exchanges the delegation the user granted it for a short-lived
// access token whose subject is the user and whose actor is the client.
// Authway answers it at its token endpoint; the authorization server does not
// know it by this name, so it is not part of the client's registration there.
const TokenExchangeGrant = "urn:ietf:params:oauth:grant-type:token-exchange"

// DelegationScope is the scope a client asks for to be granted a delegation:
// a user who consents to it lets the client act for them, with the other
// scopes they consented to, until they revoke it. Only a client that may
// exchange a delegation (TokenExchangeGrant) may ask for it.
const DelegationScope = "delegation"

// validateDelegation checks the two halves of acting for a user: the scope a
// client asks for to be granted a delegation, and the grant it exchanges one
// with. The client authenticates when it exchanges, so it is confidential.
func validateDelegation(public bool, grantTypes, scopes []string) *apierror.Refusal {
	exchanges := containsAny(normalizeGrantTypes(grantTypes), TokenExchangeGrant)
	if exchanges && public {
		return &apierror.Refusal{
			Code:    "public_client_with_token_exchange",
			Field:   "grant_types",
			Message: "Public clients cannot use token exchange",
			Hint:    "A client that acts for a user exchanges the delegation with its own credentials — set public=false.",
		}
	}
	if containsAny(scopes, DelegationScope) && !exchanges {
		return &apierror.Refusal{
			Code:    "delegation_without_token_exchange",
			Field:   "scopes",
			Message: "The delegation scope needs the token exchange grant",
			Hint:    "Add " + TokenExchangeGrant + " to grant_types, or remove delegation from scopes.",
		}
	}
	return nil
}

// validateTokenExchange checks who may exchange the access tokens of
// people who are using it. They are not asked, so an administrator says so, of
// a client nobody else holds the registration of: whoever registered one
// replaces its secret too.
func validateTokenExchange(resourceServers []string, public bool, grantTypes []string, registeredByAnother bool) *apierror.Refusal {
	if refused := validateAudience(resourceServers); refused != nil {
		refused.Field = "exchanges_tokens_for"
		return refused
	}
	switch {
	case len(resourceServers) == 0:
		return nil
	case public || !containsAny(normalizeGrantTypes(grantTypes), TokenExchangeGrant):
		return &apierror.Refusal{
			Code:    "exchanges_tokens_for_without_grant",
			Field:   "exchanges_tokens_for",
			Message: "Exchanging people's access tokens needs the token exchange grant",
			Hint:    "Add " + TokenExchangeGrant + " to grant_types of a confidential client, or leave exchanges_tokens_for empty.",
		}
	case registeredByAnother:
		return &apierror.Refusal{
			Code:    "exchanges_tokens_for_not_allowed",
			Field:   "exchanges_tokens_for",
			Message: "Only a client an administrator registered can exchange people's access tokens",
			Hint:    "Register the client as an administrator, not with a service credential, an agent's access or a metadata document.",
		}
	}
	return nil
}

func normalizeGrantTypes(grantTypes []string) []string {
	out := make([]string, 0, len(grantTypes))
	for _, t := range grantTypes {
		out = append(out, strings.TrimSpace(strings.ToLower(t)))
	}
	return out
}

func containsAny(haystack []string, needles ...string) bool {
	for _, h := range haystack {
		for _, n := range needles {
			if h == n {
				return true
			}
		}
	}
	return false
}

// maxAudienceLength bounds one resource identifier.
const maxAudienceLength = 255

// IsAudience reports whether value can be one resource identifier: 1 to 255
// characters, no whitespace. Every place that takes an audience asks this one
// question.
func IsAudience(value string) bool {
	return value != "" && len(value) <= maxAudienceLength && !strings.ContainsAny(value, " \t\r\n")
}

// validateAudience checks the resource identifiers a client names. Each is an
// opaque identifier the resource server compares its own with — commonly the
// API's URL — so it must be something that survives as one value of a JWT's
// aud claim: not empty, no whitespace, not repeated.
func validateAudience(audience []string) *apierror.Refusal {
	seen := map[string]bool{}
	for _, value := range audience {
		if !IsAudience(value) || seen[value] {
			return &apierror.Refusal{
				Code:    "invalid_audience",
				Field:   "audience",
				Message: "each audience must be a distinct identifier of 1 to 255 characters without whitespace",
				Hint:    "Name each API the client's access tokens are for, usually by its URL (https://api.example.com). The API checks that the token's aud claim contains its own identifier.",
			}
		}
		seen[value] = true
	}
	return nil
}

// validateChosenClientID checks a client_id the caller chose. A client's own
// token (client credentials) has the client as its subject, and a user's token
// has the user's id — a UUID. A client_id in that form would let the client's
// token read as a user's to a resource server that looks at sub alone.
//
// A client_id in the form of an address is the address of the client's own
// metadata document (pkg/clientdoc): registered from that document only, so
// no one can take the place of the client the address describes.
func validateChosenClientID(clientID string, fromDocument bool) *apierror.Refusal {
	if clientID == "" {
		return nil
	}
	if !fromDocument && (strings.HasPrefix(clientID, "https://") || strings.HasPrefix(clientID, "http://")) {
		return &apierror.Refusal{
			Code:    "invalid_client_id",
			Field:   "client_id",
			Message: "a client_id in the form of an address is the address of the client's metadata document",
			Hint:    "Choose a name such as my-app, or let a tenant trust the address so the client registers itself from its document.",
		}
	}
	if _, err := uuid.Parse(clientID); err == nil {
		return &apierror.Refusal{
			Code:    "invalid_client_id",
			Field:   "client_id",
			Message: "client_id must not be in the form of a UUID, the form of a user's id",
			Hint:    "Choose a name such as my-app-backend, or omit client_id and let Authway generate one.",
		}
	}
	return nil
}

// refusedByAuthorizationServer turns the authorization server's refusal of a
// registration into the answer the caller gets. It checks the addresses a
// client names on its own side as well, when it connects to them — so it can
// refuse one this service let through, such as a host name that resolved
// differently for it.
func refusedByAuthorizationServer(refused *hydra.ClientRefusedError) *apierror.Refusal {
	if strings.Contains(refused.Reason, "backchannel_logout_uri") {
		return &apierror.Refusal{
			Code:    "invalid_backchannel_logout_uri",
			Field:   "backchannel_logout_uri",
			Message: "backchannel_logout_uri must not point at a local or private address",
			Hint:    "The authorization server may not call this address. Give a public https address of the application's backend.",
		}
	}
	return &apierror.Refusal{
		Code:    "invalid_client_metadata",
		Message: "The authorization server did not accept this client: " + refused.Reason,
		Hint:    "Correct the field the message names and try again.",
	}
}

// validateApplicationURI checks an address the application publishes for
// users — where it starts a sign-in, its home page: empty, or an absolute
// https URL without a fragment. Users are sent there, so a scheme other
// than https (javascript:, a custom one) is refused.
func validateApplicationURI(field, uri string) *apierror.Refusal {
	if uri == "" {
		return nil
	}
	u, err := url.Parse(uri)
	if err != nil || len(uri) > maxBackChannelLogoutURILength || u.Scheme != "https" || u.Host == "" || u.Fragment != "" {
		return &apierror.Refusal{Code: "invalid_" + field, Field: field, Message: field + " must be an absolute https URL without a fragment"}
	}
	return nil
}

// signInMethods are the ways of signing in a client can offer.
var signInMethods = map[string]bool{"email": true, "magic_link": true, "passkey": true, "google": true, "github": true, "microsoft": true, "apple": true}

// validateSignInMethods checks a client's enabled_auth_providers when the
// request names them (nil: not named). An empty list is refused: a client
// nobody can sign in to is not a configuration, and the stored empty list was
// read as the default — email and Google — the opposite of what was asked.
func validateSignInMethods(methods []string) *apierror.Refusal {
	if methods == nil {
		return nil
	}
	if len(methods) == 0 {
		return &apierror.Refusal{Code: "invalid_enabled_auth_providers", Field: "enabled_auth_providers", Message: "name at least one way to sign in", Hint: "One or more of email, magic_link, passkey, google, github, microsoft, apple."}
	}
	for _, m := range methods {
		if !signInMethods[m] {
			return &apierror.Refusal{Code: "invalid_enabled_auth_providers", Field: "enabled_auth_providers", Message: fmt.Sprintf("%q is not a way to sign in", m), Hint: "One or more of email, magic_link, passkey, google, github, microsoft, apple."}
		}
	}
	return nil
}

// maxBackChannelLogoutURILength bounds the logout address.
const maxBackChannelLogoutURILength = 2048

// validateBackChannelLogoutURI checks the address a client's backend is told
// about a logout at. Empty is valid: the client is not told.
//
// The authorization server calls it, not a browser, and it does so from
// inside the deployment's network — so the address must be one the
// deployment may call on a client's say-so (outbound.Policy): a public https
// address, unless private targets are allowed. A host name is looked up now
// and refused if it leads inward; what it resolves to later is for the
// authorization server to check when it connects.
func (s *service) validateBackChannelLogoutURI(uri string) *apierror.Refusal {
	if uri == "" {
		return nil
	}
	const hint = "Give the URL of an endpoint on the application's backend that accepts a POST with a logout_token, e.g. https://app.example.com/backchannel-logout."
	refuse := func(message string) *apierror.Refusal {
		return &apierror.Refusal{Code: "invalid_backchannel_logout_uri", Field: "backchannel_logout_uri", Message: message, Hint: hint}
	}
	u, err := url.Parse(uri)
	if err != nil || len(uri) > maxBackChannelLogoutURILength || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Fragment != "" {
		return refuse("backchannel_logout_uri must be an absolute https URL without a fragment")
	}
	if u.Scheme != "https" && !s.outbound.AllowPrivate {
		return refuse("backchannel_logout_uri must use https: the logout token names the user and their session")
	}
	if s.outbound.RefusesName(context.Background(), s.names, u.Hostname()) {
		return refuse("backchannel_logout_uri must not point at a local or private address")
	}
	return nil
}
