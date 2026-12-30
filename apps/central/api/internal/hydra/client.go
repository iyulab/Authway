package hydra

import (
	"authway/apps/central/api/pkg/sessiongrant"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ErrFlowNotFound is returned when Hydra does not know a login or consent
// challenge — the caller sent an id that was never issued or is malformed.
// ClientRefusedError is Hydra declining a client's registration because of
// what the registration says — as opposed to Hydra failing.
type ClientRefusedError struct {
	// Reason is Hydra's own account of what it would not accept.
	Reason string
}

func (e *ClientRefusedError) Error() string {
	return "the authorization server refused the client: " + e.Reason
}

func clientRefused(body []byte) *ClientRefusedError {
	var answer struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &answer)
	reason := answer.Description
	if reason == "" {
		reason = answer.Error
	}
	if reason == "" {
		reason = string(body)
	}
	return &ClientRefusedError{Reason: reason}
}

var ErrFlowNotFound = errors.New("login or consent flow not found")

// ErrClientNotFound is returned when the authorization server has no client
// with the id asked for.
var ErrClientNotFound = errors.New("client not found")

// ErrClientExists is returned when a client is to be created under an id the
// authorization server already holds one under.
var ErrClientExists = errors.New("client already exists")

// ErrFlowExpired is returned when Hydra knows the challenge but it can no
// longer be acted on — it was already accepted or rejected, or it timed out.
var ErrFlowExpired = errors.New("login or consent flow expired or already handled")

// ErrUserCodeRejected is returned when the authorization server does not
// accept the code a user typed for a device sign-in: it is not the code the
// device was shown, or the device's request has expired.
var ErrUserCodeRejected = errors.New("user code not accepted")

// flowError classifies a non-200 response to a call on a login, consent or
// logout challenge. The id comes from the caller, so calls fail for reasons
// the caller caused (unknown, used, expired), which must surface as client
// errors, not as Hydra being down.
func flowError(status int, body []byte) error {
	switch status {
	case http.StatusNotFound:
		return fmt.Errorf("%w: hydra returned %d", ErrFlowNotFound, status)
	case http.StatusGone:
		return fmt.Errorf("%w: hydra returned %d", ErrFlowExpired, status)
	default:
		return fmt.Errorf("hydra returned status %d: %s", status, string(body))
	}
}

type Client struct {
	AdminURL string
	client   *http.Client

	// SessionsEnding, when set, is told before the sessions of a subject end —
	// all of them, or all but keep. A sign-in on its way then has no session
	// yet, so ending those there are does not end it: this is where it is
	// noted.
	SessionsEnding func(subject, keep string) error

	// SessionEnding, when set, is the same for one session that ends alone, at
	// the request of the application asking, "" for none.
	SessionEnding func(sessionID, asking string) error

	// BrowserOf, when set, names the browser a session is in, "" for one it does
	// not know. A person who signs in again gets a new session in the same
	// browser; without it, signing out reaches the last one only.
	BrowserOf func(sessionID string) (string, error)

	// Grants, when set, knows the consents the authorization server does not
	// list. Without it their tokens outlive the session they were given in.
	Grants SessionGrants
}

// SessionGrants is where each consent whose tokens may still work is written
// down with the login session it was given in (sessiongrant.Store).
type SessionGrants interface {
	Of(ctx context.Context, subject string) ([]sessiongrant.Grant, error)
	Forget(ctx context.Context, consentIDs []string) error
}

// noteSessionsEnding tells SessionsEnding. The sessions are ended whatever it
// answers; the callers report its error once they have.
func (c *Client) noteSessionsEnding(subject, keep string) error {
	if c.SessionsEnding == nil {
		return nil
	}
	if err := c.SessionsEnding(subject, keep); err != nil {
		return fmt.Errorf("sessions ended, but a sign-in on its way may still finish: %w", err)
	}
	return nil
}

func NewClient(adminURL string) *Client {
	return &Client{
		AdminURL: adminURL,
		client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// Don't follow redirects - return error to stop redirect following
				// This prevents PUT requests from being converted to GET on redirect
				return http.ErrUseLastResponse
			},
		},
	}
}

// OAuth2 Client Management
type OAuth2Client struct {
	ClientID               string   `json:"client_id"`
	ClientName             string   `json:"client_name"`
	ClientSecret           string   `json:"client_secret,omitempty"`
	RedirectUris           []string `json:"redirect_uris"`
	PostLogoutRedirectUris []string `json:"post_logout_redirect_uris,omitempty"`
	// Audience is the resource servers the client's access tokens may be
	// for. Not omitempty: an update replaces the whole client, and an empty
	// list has to reach Hydra to clear one set earlier.
	Audience []string `json:"audience"`
	// BackChannelLogoutURI is where the client is told that a session ended
	// (OpenID Connect Back-Channel Logout). Omitted when empty, which on an
	// update clears it.
	BackChannelLogoutURI string `json:"backchannel_logout_uri,omitempty"`
	// ClientURI is the application's home page (OpenID Connect Dynamic
	// Client Registration).
	ClientURI string `json:"client_uri,omitempty"`
	// LogoURI is the application's logo (OpenID Connect Dynamic Client
	// Registration), which the sign-in and consent screens show.
	LogoURI                          string   `json:"logo_uri,omitempty"`
	BackChannelLogoutSessionRequired bool     `json:"backchannel_logout_session_required,omitempty"`
	GrantTypes                       []string `json:"grant_types"`
	ResponseTypes                    []string `json:"response_types"`
	Scope                            string   `json:"scope"`
	TokenEndpointAuthMethod          string   `json:"token_endpoint_auth_method"`
	// TokenEndpointAuthSigningAlg is the one algorithm a private_key_jwt
	// client's assertion is checked with; the server takes RS256 when it is
	// omitted.
	TokenEndpointAuthSigningAlg string `json:"token_endpoint_auth_signing_alg,omitempty"`
	// JWKS / JWKSURI are the public keys of a client that authenticates with
	// a signed assertion (private_key_jwt). Omitted when empty, which on an
	// update clears them.
	JWKS    json.RawMessage `json:"jwks,omitempty"`
	JWKSURI string          `json:"jwks_uri,omitempty"`

	// Consent flow configuration (Hydra admin-API-only fields).
	// Deliberately NOT omitempty: the Authway DB is the source of truth, so a
	// false value must be transmitted to overwrite a previously-true state in
	// Hydra (e.g. when an admin toggles skip_consent back off, or on secret
	// regeneration which re-sends the full client object).
	SkipConsent       bool `json:"skip_consent"`
	SkipLogoutConsent bool `json:"skip_logout_consent"`

	// Per-client access token format ("jwt" | "opaque"), overriding Hydra's
	// global `strategies.access_token`. omitempty is correct here — unlike the
	// booleans above, the zero value *is* the "inherit the global setting" state,
	// and client update is a PUT full-replace, so omitting the field resets a
	// previously-pinned client back to inheriting.
	AccessTokenStrategy string `json:"access_token_strategy,omitempty"`

	// JWTBearerGrantAccessTokenLifespan is how long an access token issued to
	// the client by the assertion grant (RFC 7523) lasts, e.g. "5m0s". Empty:
	// the engine's default.
	JWTBearerGrantAccessTokenLifespan string `json:"jwt_bearer_grant_access_token_lifespan,omitempty"`
}

// JWTBearerGrant is the assertion grant (RFC 7523) the engine issues tokens
// by when it trusts the assertion's issuer.
const JWTBearerGrant = "urn:ietf:params:oauth:grant-type:jwt-bearer"

// TrustedIssuer is an issuer whose assertions the engine accepts for the
// assertion grant: its key, the scopes it may ask for, until when.
type TrustedIssuer struct {
	ID              string          `json:"id,omitempty"`
	Issuer          string          `json:"issuer"`
	AllowAnySubject bool            `json:"allow_any_subject"`
	Scope           []string        `json:"scope"`
	JWK             json.RawMessage `json:"jwk,omitempty"`
	PublicKey       *struct {
		KeyID string `json:"kid"`
	} `json:"public_key,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

// KeyID is the id of the trusted key.
func (t TrustedIssuer) KeyID() string {
	if t.PublicKey == nil {
		return ""
	}
	return t.PublicKey.KeyID
}

// TrustedIssuers lists the engine's trust in one issuer.
func (c *Client) TrustedIssuers(issuer string) ([]TrustedIssuer, error) {
	resp, err := c.client.Get(c.AdminURL + "/admin/trust/grants/jwt-bearer/issuers?issuer=" + url.QueryEscape(issuer))
	if err != nil {
		return nil, fmt.Errorf("list trusted issuers: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("list trusted issuers: status=%d body=%s", resp.StatusCode, string(body))
	}
	var out []TrustedIssuer
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("list trusted issuers: %w", err)
	}
	// The engine filters by issuer; a listing that answers more is not
	// trusted to be about this one.
	mine := out[:0]
	for _, t := range out {
		if t.Issuer == issuer {
			mine = append(mine, t)
		}
	}
	return mine, nil
}

// TrustIssuer makes the engine accept assertions t's key signs.
func (c *Client) TrustIssuer(t TrustedIssuer) error {
	body, err := json.Marshal(t)
	if err != nil {
		return err
	}
	resp, err := c.client.Post(c.AdminURL+"/admin/trust/grants/jwt-bearer/issuers", "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("trust issuer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("trust issuer: status=%d body=%s", resp.StatusCode, string(b))
	}
	return nil
}

// DistrustIssuer removes one trust relationship.
func (c *Client) DistrustIssuer(id string) error {
	req, err := http.NewRequest(http.MethodDelete, c.AdminURL+"/admin/trust/grants/jwt-bearer/issuers/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("distrust issuer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("distrust issuer: status=%d body=%s", resp.StatusCode, string(b))
	}
	return nil
}

func (c *Client) CreateOAuth2Client(client *OAuth2Client) (*OAuth2Client, error) {
	data, err := json.Marshal(client)
	if err != nil {
		return nil, err
	}

	resp, err := c.client.Post(
		fmt.Sprintf("%s/admin/clients", c.AdminURL),
		"application/json",
		bytes.NewBuffer(data),
	)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusBadRequest {
			return nil, clientRefused(body)
		}
		if resp.StatusCode == http.StatusConflict {
			return nil, ErrClientExists
		}
		return nil, fmt.Errorf("failed to create client: %s", string(body))
	}

	var result OAuth2Client
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	return &result, nil
}

func (c *Client) GetOAuth2Client(clientID string) (*OAuth2Client, error) {
	resp, err := c.client.Get(
		fmt.Sprintf("%s/admin/clients/%s", c.AdminURL, url.PathEscape(clientID)),
	)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrClientNotFound
	default:
		return nil, fmt.Errorf("reading client %s: authorization server answered %d", clientID, resp.StatusCode)
	}

	var client OAuth2Client
	if err := json.NewDecoder(resp.Body).Decode(&client); err != nil {
		return nil, err
	}

	return &client, nil
}

func (c *Client) UpdateOAuth2Client(clientID string, client *OAuth2Client) (*OAuth2Client, error) {
	data, err := json.Marshal(client)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/admin/clients/%s", c.AdminURL, url.PathEscape(clientID)),
		bytes.NewBuffer(data),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		// As on registration: what the update says was refused.
		if resp.StatusCode == http.StatusBadRequest {
			return nil, clientRefused(body)
		}
		return nil, fmt.Errorf("failed to update client: %s", string(body))
	}

	var result OAuth2Client
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	return &result, nil
}

func (c *Client) DeleteOAuth2Client(clientID string) error {
	req, err := http.NewRequest(
		http.MethodDelete,
		fmt.Sprintf("%s/admin/clients/%s", c.AdminURL, url.PathEscape(clientID)),
		nil,
	)
	if err != nil {
		return err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrClientNotFound
	}
	if resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to delete client: %s", string(body))
	}

	return nil
}

// DeleteClientTokens ends the access tokens issued to a client: they are no
// longer active when introspected, and Authway's own endpoints refuse them.
func (c *Client) DeleteClientTokens(clientID string) error {
	req, err := http.NewRequest(http.MethodDelete, c.AdminURL+"/admin/oauth2/tokens?client_id="+url.QueryEscape(clientID), nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to delete the client's tokens: %s", string(body))
	}
	return nil
}

// Login and Consent Flow Management
type LoginRequest struct {
	Challenge         string        `json:"challenge"`
	RequestedScope    []string      `json:"requested_scope"`
	RequestedAudience []string      `json:"requested_access_token_audience"`
	Subject           string        `json:"subject"`
	Client            *OAuth2Client `json:"client"`
	RequestURL        string        `json:"request_url"`
	SessionID         string        `json:"session_id"`
	Skip              bool          `json:"skip"`
	// OIDCContext is what the authorization request said about how the user
	// should be signed in (OpenID Connect Core §3.1.2.1).
	OIDCContext *OIDCContext `json:"oidc_context,omitempty"`
}

// OIDCContext carries the optional OpenID Connect parameters of an
// authorization request that concern the sign-in screen.
type OIDCContext struct {
	LoginHint string   `json:"login_hint,omitempty"`
	UILocales []string `json:"ui_locales,omitempty"`
}

type AcceptLoginRequest struct {
	Subject     string `json:"subject"`
	Remember    bool   `json:"remember"`
	RememberFor int    `json:"remember_for"`
	// ExtendSession makes RememberFor count again from now for a session that
	// is reused; without it the authorization server leaves the session's end
	// where it was. Never send it without a RememberFor.
	ExtendSession bool   `json:"extend_session_lifespan,omitempty"`
	ACR           string `json:"acr,omitempty"`
	// AMR is how the user authenticated; the authorization server puts it in
	// the ID token as the amr claim.
	AMR     []string       `json:"amr,omitempty"`
	Context map[string]any `json:"context,omitempty"`
}

type LoginResponse struct {
	RedirectTo string `json:"redirect_to"`
}

func (c *Client) GetLoginRequest(challenge string) (*LoginRequest, error) {
	url := fmt.Sprintf("%s/admin/oauth2/auth/requests/login?challenge=%s", c.AdminURL, url.QueryEscape(challenge))
	resp, err := c.client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("failed to request Hydra at %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, flowError(resp.StatusCode, body)
	}

	var loginReq LoginRequest
	if err := json.NewDecoder(resp.Body).Decode(&loginReq); err != nil {
		return nil, fmt.Errorf("failed to decode login request: %w", err)
	}

	return &loginReq, nil
}

func (c *Client) AcceptLoginRequest(challenge string, body *AcceptLoginRequest) (*LoginResponse, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/admin/oauth2/auth/requests/login/accept?challenge=%s", c.AdminURL, url.QueryEscape(challenge)),
		bytes.NewBuffer(data),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Read response body for proper error handling
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hydra accept login: %w", flowError(resp.StatusCode, bodyBytes))
	}

	var loginResp LoginResponse
	if err := json.Unmarshal(bodyBytes, &loginResp); err != nil {
		return nil, fmt.Errorf("failed to decode login response: %w, body: %s", err, string(bodyBytes))
	}

	return &loginResp, nil
}

func (c *Client) RejectLoginRequest(challenge string, error_code, error_description string) (*LoginResponse, error) {
	body := map[string]string{
		"error":             error_code,
		"error_description": error_description,
	}

	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/admin/oauth2/auth/requests/login/reject?challenge=%s", c.AdminURL, url.QueryEscape(challenge)),
		bytes.NewBuffer(data),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Read response body for proper error handling
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hydra reject login: %w", flowError(resp.StatusCode, bodyBytes))
	}

	var loginResp LoginResponse
	if err := json.Unmarshal(bodyBytes, &loginResp); err != nil {
		return nil, fmt.Errorf("failed to decode login response: %w, body: %s", err, string(bodyBytes))
	}

	return &loginResp, nil
}

// Consent Flow
type ConsentRequest struct {
	Challenge         string         `json:"challenge"`
	RequestedScope    []string       `json:"requested_scope"`
	RequestedAudience []string       `json:"requested_access_token_audience"`
	Subject           string         `json:"subject"`
	Client            *OAuth2Client  `json:"client"`
	LoginChallenge    string         `json:"login_challenge"`
	LoginSessionID    string         `json:"login_session_id"`
	ACR               string         `json:"acr"`
	Context           map[string]any `json:"context"`
	Skip              bool           `json:"skip"`
	// RequestURL is the authorization request's address, with the parameters
	// the authorization server does not read itself (resource).
	RequestURL string `json:"request_url"`
}

type AcceptConsentRequest struct {
	GrantScope               []string        `json:"grant_scope"`
	GrantAccessTokenAudience []string        `json:"grant_access_token_audience,omitempty"`
	Remember                 bool            `json:"remember"`
	RememberFor              int             `json:"remember_for"`
	Session                  *ConsentSession `json:"session,omitempty"`
}

type ConsentSession struct {
	AccessToken map[string]any `json:"access_token,omitempty"`
	IDToken     map[string]any `json:"id_token,omitempty"`
}

func (c *Client) GetConsentRequest(challenge string) (*ConsentRequest, error) {
	resp, err := c.client.Get(
		fmt.Sprintf("%s/admin/oauth2/auth/requests/consent?challenge=%s", c.AdminURL, url.QueryEscape(challenge)),
	)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Read response body for proper error handling
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		return nil, flowError(resp.StatusCode, bodyBytes)
	}

	var consentReq ConsentRequest
	if err := json.Unmarshal(bodyBytes, &consentReq); err != nil {
		return nil, fmt.Errorf("failed to decode consent request: %w, body: %s", err, string(bodyBytes))
	}

	return &consentReq, nil
}

func (c *Client) AcceptConsentRequest(challenge string, body *AcceptConsentRequest) (*LoginResponse, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/admin/oauth2/auth/requests/consent/accept?challenge=%s", c.AdminURL, url.QueryEscape(challenge)),
		bytes.NewBuffer(data),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Read response body for proper error handling
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hydra accept consent: %w", flowError(resp.StatusCode, bodyBytes))
	}

	var consentResp LoginResponse
	if err := json.Unmarshal(bodyBytes, &consentResp); err != nil {
		return nil, fmt.Errorf("failed to decode consent response: %w, body: %s", err, string(bodyBytes))
	}

	return &consentResp, nil
}

func (c *Client) RejectConsentRequest(challenge string, error_code, error_description string) (*LoginResponse, error) {
	body := map[string]string{
		"error":             error_code,
		"error_description": error_description,
	}

	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/admin/oauth2/auth/requests/consent/reject?challenge=%s", c.AdminURL, url.QueryEscape(challenge)),
		bytes.NewBuffer(data),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Read response body for proper error handling
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hydra reject consent: %w", flowError(resp.StatusCode, bodyBytes))
	}

	var consentResp LoginResponse
	if err := json.Unmarshal(bodyBytes, &consentResp); err != nil {
		return nil, fmt.Errorf("failed to decode consent response: %w, body: %s", err, string(bodyBytes))
	}

	return &consentResp, nil
}

// Session Management
// ErrApplicationsNotNotified reports that a user's sessions were ended but the
// applications signed in on them could not all be told (back-channel logout).
// The sessions are gone either way; callers treat it as a warning.
var ErrApplicationsNotNotified = errors.New("sessions ended, but not every application could be notified")

// RevokeUserSessions ends every session of a user and tells the applications
// that were signed in on them.
//
// Ending the sessions of a subject in one call is silent: the authorization
// server sends a logout token to an application's backchannel_logout_uri only
// when a session is ended by its id (measured against v26.2.0). So the
// subject's sessions are listed and ended one by one first; the by-subject
// calls that follow remove whatever is left and the remembered consents.
//
// The subject is URL-escaped, so an identifier containing reserved characters
// is transmitted intact.
func (c *Client) RevokeUserSessions(subject string) error {
	escapedSubject := url.QueryEscape(subject)
	noted := c.noteSessionsEnding(subject, "")

	consents, notifyErr := c.grantedConsents(subject)
	if err := c.endLoginSessions(consents); err != nil {
		notifyErr = err
	}

	if err := c.deleteSessions("login?subject=" + escapedSubject); err != nil {
		return fmt.Errorf("failed to revoke login sessions: %w", err)
	}
	if err := c.deleteSessions("consent?subject=" + escapedSubject + "&all=true"); err != nil {
		return fmt.Errorf("failed to revoke consent sessions: %w", err)
	}
	c.forgetGrants(consents)
	if noted != nil {
		return noted
	}
	if notifyErr != nil {
		return fmt.Errorf("%w: %v", ErrApplicationsNotNotified, notifyErr)
	}
	return nil
}

// EndSession ends one login session, telling the applications signed in on it.
func (c *Client) EndSession(sessionID string) error {
	return c.deleteSessions("login?sid=" + url.QueryEscape(sessionID))
}

// SignOutSession signs a user out of the browser one of their login sessions is
// in, at the request of the application asking ("" for none): it ends that
// session and those the user had in the browser before it, tells the
// applications signed in on them, and ends the tokens given in them. What was
// given on another browser or device goes on, and so does what stays names by
// its client; nil names none. Where that cannot be told the tokens are left, and
// the error says so: SessionEnding has noted that they are not to be renewed.
//
// Without a session id there is nothing to tell apart: it is RevokeUserSessions.
func (c *Client) SignOutSession(subject, sessionID, asking string, stays func(clientID string) (bool, error)) error {
	if sessionID == "" {
		return c.RevokeUserSessions(subject)
	}
	noted := c.noteSessionEnding(sessionID, asking)
	sessions, unknown := c.sessionsOfBrowser(subject, sessionID)
	for _, id := range sessions[1:] {
		if err := c.noteSessionEnding(id, asking); err != nil {
			noted = err
		}
	}
	// Read once they are noted: a token given meanwhile is found here, or
	// refused by the note. What could be read is ended also when not all of it
	// could.
	granted, unread := c.grantedConsents(subject)
	unread = errors.Join(unknown, unread)
	ending := granted[:0]
	for _, consent := range granted {
		if !slices.Contains(sessions, consent.LoginSessionID) {
			continue
		}
		if stays != nil {
			spared, err := stays(consent.ClientID)
			unread = errors.Join(unread, err)
			if spared || err != nil {
				continue
			}
		}
		ending = append(ending, consent)
	}
	var notifyErr error
	for _, id := range sessions {
		if err := c.EndSession(id); err != nil {
			notifyErr = err
		}
	}
	if err := c.revokeConsents(ending); err != nil {
		return err
	}
	if unread != nil {
		return fmt.Errorf("session ended, but tokens given in it may still work: %w", unread)
	}
	if noted != nil {
		return noted
	}
	if notifyErr != nil {
		return fmt.Errorf("%w: %v", ErrApplicationsNotNotified, notifyErr)
	}
	return nil
}

func (c *Client) noteSessionEnding(sessionID, asking string) error {
	if c.SessionEnding == nil {
		return nil
	}
	if err := c.SessionEnding(sessionID, asking); err != nil {
		return fmt.Errorf("session ended, but a sign-in on its way may still finish: %w", err)
	}
	return nil
}

// sessionsOfBrowser returns sessionID, first, and the other sessions of the user
// that were in the same browser and may still have tokens. An error comes with
// what could be told.
func (c *Client) sessionsOfBrowser(subject, sessionID string) ([]string, error) {
	sessions := []string{sessionID}
	if c.Grants == nil {
		return sessions, nil
	}
	browser, unknown := "", error(nil)
	if c.BrowserOf != nil {
		browser, unknown = c.BrowserOf(sessionID)
	}
	grants, err := c.Grants.Of(context.Background(), subject)
	if err != nil {
		return sessions, errors.Join(unknown, err)
	}
	for _, g := range grants {
		if browser == "" && g.SessionID == sessionID {
			browser = g.BrowserID
		}
	}
	for _, g := range grants {
		if browser != "" && g.BrowserID == browser && !slices.Contains(sessions, g.SessionID) {
			sessions = append(sessions, g.SessionID)
		}
	}
	return sessions, unknown
}

// RevokeOtherSessions ends every session of a user except the one named, and
// tells the applications that were signed in on the others. With keep empty
// it is RevokeUserSessions: there is no session to tell apart.
//
// What ends a session's tokens is revoking the consent granted in it, named
// by its own id; deleting the login session alone leaves its access and
// refresh tokens working (both measured against v26.2.0). A consent names the
// login session it was granted in, so the consents of other sessions are
// revoked one by one and their login sessions ended by id, which is also what
// sends the logout token. The consents are read first: ending a login session
// blanks the session id on its consents.
func (c *Client) RevokeOtherSessions(subject, keep string) error {
	if keep == "" {
		return c.RevokeUserSessions(subject)
	}
	noted := c.noteSessionsEnding(subject, keep)
	granted, unread := c.grantedConsents(subject)
	ending := granted[:0]
	for _, consent := range granted {
		if consent.LoginSessionID != keep {
			ending = append(ending, consent)
		}
	}
	notifyErr := c.endLoginSessions(ending)
	if err := c.revokeConsents(ending); err != nil {
		return err
	}
	if unread != nil {
		return unread
	}
	if noted != nil {
		return noted
	}
	if notifyErr != nil {
		return fmt.Errorf("%w: %v", ErrApplicationsNotNotified, notifyErr)
	}
	return nil
}

// endLoginSessions ends the login session of each consent, by its id. All are
// tried; the error is that of the last that failed.
func (c *Client) endLoginSessions(consents []consentSession) error {
	var failed error
	ended := map[string]bool{"": true}
	for _, consent := range consents {
		if ended[consent.LoginSessionID] {
			continue
		}
		ended[consent.LoginSessionID] = true
		if err := c.EndSession(consent.LoginSessionID); err != nil {
			failed = err
		}
	}
	return failed
}

// revokeConsents ends the tokens of each consent. One that fails does not keep
// the others: what is left standing is somebody's access.
func (c *Client) revokeConsents(consents []consentSession) error {
	var failed error
	revoked := consents[:0:0]
	for _, consent := range consents {
		if err := c.deleteSessions("consent?consent_request_id=" + url.QueryEscape(consent.RequestID)); err != nil {
			failed = fmt.Errorf("failed to revoke a consent session: %w", err)
			continue
		}
		revoked = append(revoked, consent)
	}
	c.forgetGrants(revoked)
	return failed
}

// forgetGrants removes ended consents from Grants. One that stays behind is
// ended again next time, which changes nothing.
func (c *Client) forgetGrants(consents []consentSession) {
	if c.Grants == nil {
		return
	}
	ids := make([]string, 0, len(consents))
	for _, consent := range consents {
		ids = append(ids, consent.RequestID)
	}
	_ = c.Grants.Forget(context.Background(), ids)
}

// grantedConsents returns the consents of a user whose tokens may still work:
// those the authorization server lists, and those it does not — it leaves out
// every one it remembered — from Grants. An error comes with what could be read.
func (c *Client) grantedConsents(subject string) ([]consentSession, error) {
	consents, listErr := c.consentSessions(url.QueryEscape(subject))
	if c.Grants == nil {
		return consents, listErr
	}
	grants, err := c.Grants.Of(context.Background(), subject)
	if err != nil {
		return consents, errors.Join(listErr, err)
	}
	at := make(map[string]int, len(consents))
	for i, consent := range consents {
		at[consent.RequestID] = i
	}
	for _, g := range grants {
		if i, listed := at[g.ConsentID]; listed {
			// The list no longer names a session that has ended.
			consents[i].LoginSessionID = g.SessionID
			continue
		}
		consents = append(consents, consentSession{RequestID: g.ConsentID, LoginSessionID: g.SessionID, ClientID: g.ClientID})
	}
	return consents, listErr
}

// RevokeClientConsent revokes what a subject granted one client, and with it
// the client's refresh tokens for them. The authorization server revokes a
// client's consents only subject by subject (measured against v26.2.0: the
// client alone is refused).
func (c *Client) RevokeClientConsent(subject, clientID string) error {
	return c.deleteSessions("consent?subject=" + url.QueryEscape(subject) + "&client=" + url.QueryEscape(clientID))
}

// consentSession is a consent a user granted: its own id and the login
// session it was granted in (empty once that session has ended).
type consentSession struct {
	RequestID      string
	LoginSessionID string
	ClientID       string
}

// consentSessions lists the consents a subject was asked for and granted.
func (c *Client) consentSessions(escapedSubject string) ([]consentSession, error) {
	resp, err := c.client.Get(c.AdminURL + "/admin/oauth2/auth/sessions/consent?page_size=500&subject=" + escapedSubject)
	if err != nil {
		return nil, fmt.Errorf("failed to list sessions: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("failed to list sessions: status=%d body=%s", resp.StatusCode, string(body))
	}
	var listed []struct {
		RequestID      string `json:"consent_request_id"`
		ConsentRequest struct {
			LoginSessionID string `json:"login_session_id"`
			Client         struct {
				ClientID string `json:"client_id"`
			} `json:"client"`
		} `json:"consent_request"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		return nil, fmt.Errorf("failed to decode sessions: %w", err)
	}
	sessions := make([]consentSession, 0, len(listed))
	for _, l := range listed {
		sessions = append(sessions, consentSession{RequestID: l.RequestID, LoginSessionID: l.ConsentRequest.LoginSessionID, ClientID: l.ConsentRequest.Client.ClientID})
	}
	return sessions, nil
}

// deleteSessions calls DELETE /admin/oauth2/auth/sessions/<pathAndQuery>.
// Nothing to delete is not a failure.
func (c *Client) deleteSessions(pathAndQuery string) error {
	req, err := http.NewRequest(http.MethodDelete, c.AdminURL+"/admin/oauth2/auth/sessions/"+pathAndQuery, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status=%d body=%s", resp.StatusCode, string(body))
	}
	return nil
}

// Token Introspection
type IntrospectRequest struct {
	Token string `json:"token"`
	Scope string `json:"scope,omitempty"`
}

type IntrospectResponse struct {
	Active    bool           `json:"active"`
	Subject   string         `json:"sub,omitempty"`
	ClientID  string         `json:"client_id,omitempty"`
	Scope     string         `json:"scope,omitempty"`
	TokenType string         `json:"token_type,omitempty"`
	TokenUse  string         `json:"token_use,omitempty"`
	Issuer    string         `json:"iss,omitempty"`
	Audience  []string       `json:"aud,omitempty"`
	Exp       int64          `json:"exp,omitempty"`
	Iat       int64          `json:"iat,omitempty"`
	Nbf       int64          `json:"nbf,omitempty"`
	Ext       map[string]any `json:"ext,omitempty"`
}

func (c *Client) IntrospectToken(token string) (*IntrospectResponse, error) {
	// OAuth 2.0 Token Introspection requires form-encoded data
	formData := url.Values{}
	formData.Set("token", token)

	req, err := http.NewRequest(
		http.MethodPost,
		fmt.Sprintf("%s/admin/oauth2/introspect", c.AdminURL),
		strings.NewReader(formData.Encode()),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("introspection failed with status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var introspectResp IntrospectResponse
	if err := json.Unmarshal(bodyBytes, &introspectResp); err != nil {
		return nil, fmt.Errorf("failed to decode introspection response: %w, body: %s", err, string(bodyBytes))
	}

	return &introspectResp, nil
}

// TokenFacts is what the authorization server says of a token it issued.
type TokenFacts struct {
	// Audience is the resource servers it is for; a refresh token's is its
	// grant's.
	Audience []string
	// ClientID is the client it was issued to.
	ClientID string
	Active   bool
}

// AudienceOf reads what the authorization server says of a token it issued
// — an access token or a refresh token.
func (c *Client) AudienceOf(token string) (TokenFacts, error) {
	introspected, err := c.IntrospectToken(token)
	if err != nil {
		return TokenFacts{}, err
	}
	return TokenFacts{Audience: introspected.Audience, ClientID: introspected.ClientID, Active: introspected.Active}, nil
}

// LogoutRequest is Hydra's view of an RP- or browser-initiated logout.
type LogoutRequest struct {
	Challenge   string `json:"challenge"`
	Subject     string `json:"subject"`
	SessionID   string `json:"sid"`
	RequestURL  string `json:"request_url"`
	RPInitiated bool   `json:"rp_initiated"`
	Client      *struct {
		ClientID string `json:"client_id"`
	} `json:"client,omitempty"`
}

// GetLogoutRequest fetches a logout request. Unknown and already-handled
// challenges are reported as ErrFlowNotFound / ErrFlowExpired.
func (c *Client) GetLogoutRequest(challenge string) (*LogoutRequest, error) {
	resp, err := c.client.Get(fmt.Sprintf("%s/admin/oauth2/auth/requests/logout?logout_challenge=%s",
		c.AdminURL, url.QueryEscape(challenge)))
	if err != nil {
		return nil, fmt.Errorf("failed to request Hydra: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, flowError(resp.StatusCode, body)
	}
	var req LogoutRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("failed to decode logout request: %w", err)
	}
	return &req, nil
}

// AcceptUserCodeRequest confirms the code a user typed on the device sign-in
// page (RFC 8628) and returns where the browser goes next — on to the
// ordinary login and consent requests for the device's client.
func (c *Client) AcceptUserCodeRequest(challenge, userCode string) (*LoginResponse, error) {
	data, err := json.Marshal(map[string]string{"user_code": userCode})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/admin/oauth2/auth/requests/device/accept?device_challenge=%s",
		c.AdminURL, url.QueryEscape(challenge)), bytes.NewBuffer(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to accept user code: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusBadRequest {
		return nil, fmt.Errorf("%w: hydra returned %d", ErrUserCodeRejected, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, flowError(resp.StatusCode, respBody)
	}
	var out LoginResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("failed to decode user code accept response: %w", err)
	}
	return &out, nil
}

// AcceptLogoutRequest accepts a logout request and returns where Hydra wants
// the browser to go next. The request carries no body: Hydra decides the
// post-logout destination itself (the RP's validated post_logout_redirect_uri,
// or its configured default).
func (c *Client) AcceptLogoutRequest(challenge string) (*LoginResponse, error) {
	req, err := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/admin/oauth2/auth/requests/logout/accept?logout_challenge=%s",
		c.AdminURL, url.QueryEscape(challenge)), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to accept logout: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, flowError(resp.StatusCode, respBody)
	}
	var out LoginResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("failed to decode logout accept response: %w", err)
	}
	return &out, nil
}
