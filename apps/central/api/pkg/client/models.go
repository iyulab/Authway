package client

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

// Client represents an OAuth 2.0 client application
// Each client belongs to one tenant
type Client struct {
	ID       uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID uuid.UUID `json:"tenant_id" gorm:"type:uuid;not null;index"`
	ClientID string    `json:"client_id" gorm:"uniqueIndex;not null"`
	// ClientSecretHash is what the secret is checked against (see secret.go).
	// The authorization server authenticates the client at the token
	// endpoint with its own copy; this one lets the API recognise the client.
	ClientSecretHash string         `json:"-" gorm:"column:client_secret_hash;not null;default:''"`
	Name             string         `json:"name" gorm:"not null"`
	Description      string         `json:"description"`
	Logo             string         `json:"logo"`
	RedirectURIs     pq.StringArray `json:"redirect_uris" gorm:"type:text[]"`
	GrantTypes       pq.StringArray `json:"grant_types" gorm:"type:text[]"`
	Scopes           pq.StringArray `json:"scopes" gorm:"type:text[]"`
	Public           bool           `json:"public" gorm:"default:false"`
	Active           bool           `json:"active"`
	// System marks an application Authway itself owns — the account screen's
	// client, and in the system tenant the console's: one of each kind per
	// tenant (see EnsureAccountClient, EnsureConsoleClient). The
	// administration API refuses to change or delete it.
	System bool `json:"-" gorm:"column:is_system;not null;default:false"`
	// RegisteredBy is the service credential that registered the client, when
	// one did: an agent may change those it registered.
	RegisteredBy *uuid.UUID `json:"-" gorm:"column:registered_by;type:uuid"`
	// EngineRemovalPending marks a deleted client whose removal did not reach
	// the authorization server; reconciliation removes it there and clears it.
	EngineRemovalPending bool `json:"-" gorm:"column:engine_removal_pending;not null;default:false"`
	// SystemKind says which of them a system client is (SystemKindAccount,
	// SystemKindConsole); empty for every other client.
	SystemKind string `json:"-" gorm:"column:system_kind;default:null"`

	// MetadataDocumentReadAt is when the registration was last read from the
	// client's metadata document (its client_id is that document's address —
	// see pkg/clientdoc); nil for a client an administrator registered.
	// MetadataDocumentFreshUntil is when the document is to be read again;
	// MetadataDocumentRefusedAt is set while the document, read last, refused
	// the client.
	MetadataDocumentReadAt     *time.Time `json:"metadata_document_read_at" gorm:"column:metadata_document_read_at"`
	MetadataDocumentFreshUntil *time.Time `json:"-" gorm:"column:metadata_document_fresh_until"`
	MetadataDocumentRefusedAt  *time.Time `json:"-" gorm:"column:metadata_document_refused_at"`
	// MetadataDocumentPorts are the localhost redirect URIs with a port such
	// a client used, each with when it was last used (Unix seconds).
	MetadataDocumentPorts map[string]int64 `json:"-" gorm:"column:metadata_document_ports;serializer:json;type:jsonb"`

	// Client-specific Google OAuth (optional - if enabled, uses client settings; otherwise uses Authway common OAuth)
	GoogleOAuthEnabled bool    `json:"google_oauth_enabled" gorm:"column:google_oauth_enabled;default:false"`
	GoogleClientID     *string `json:"-" gorm:"column:google_client_id;null"`
	GoogleClientSecret *string `json:"-" gorm:"column:google_client_secret;null;serializer:sealed"`
	GoogleRedirectURI  *string `json:"google_redirect_uri" gorm:"column:google_redirect_uri;null"`

	// Client-specific GitHub OAuth (optional)
	GithubOAuthEnabled bool    `json:"github_oauth_enabled" gorm:"column:github_oauth_enabled;default:false"`
	GithubClientID     *string `json:"-" gorm:"column:github_client_id;null"`
	GithubClientSecret *string `json:"-" gorm:"column:github_client_secret;null;serializer:sealed"`

	// CORS Allowed Origins for dynamic CORS validation by reverse proxy
	// Used to validate browser requests to /oauth2/token endpoint
	AllowedOrigins pq.StringArray `json:"allowed_origins" gorm:"type:text[];column:allowed_origins;default:'{}'"`

	// PostLogoutRedirectURIs are the addresses an RP-initiated logout may return
	// to. Hydra checks the requested post_logout_redirect_uri against them (synced
	// via SyncAllClientsToHydra) and alone decides where the browser goes.
	PostLogoutRedirectURIs pq.StringArray `json:"post_logout_redirect_uris" gorm:"type:text[];column:post_logout_redirect_uris;default:'{}'"`

	// Audience names the resource servers (APIs) this client's access tokens
	// are for. It becomes the token's aud claim, which an API checks to accept
	// only tokens issued for it.
	Audience pq.StringArray `json:"audience" gorm:"type:text[];column:audience;default:'{}'"`

	// TokenEndpointAuthMethod is how the client authenticates at the token
	// endpoint when that is not what its kind implies (see AuthMethod):
	// empty, or private_key_jwt. JWKS and JWKSURI are where such a client's
	// public keys are — one or the other.
	TokenEndpointAuthMethod string `json:"-" gorm:"column:token_endpoint_auth_method;not null;default:''"`
	JWKS                    string `json:"-" gorm:"column:jwks;not null;default:''"`
	JWKSURI                 string `json:"-" gorm:"column:jwks_uri;not null;default:''"`
	// TokenEndpointAuthSigningAlg is the algorithm such a client's assertion
	// is signed with (see AssertionAlg).
	TokenEndpointAuthSigningAlg string `json:"-" gorm:"column:token_endpoint_auth_signing_alg;not null;default:''"`

	// BackChannelLogoutURI is where the authorization server tells this
	// client's backend that a user's session has ended (OpenID Connect
	// Back-Channel Logout 1.0). Empty = the client is not told.
	BackChannelLogoutURI string `json:"backchannel_logout_uri" gorm:"column:backchannel_logout_uri;not null;default:''"`

	// InitiateLoginURI is where the application starts a sign-in when asked
	// to by a third party (OpenID Connect Core 1.0 section 4): a user who
	// arrives from outside a login flow — an emailed invitation — is sent
	// there with iss and login_hint. ClientURI is the application's home
	// page, where such a user goes when there is no InitiateLoginURI.
	InitiateLoginURI string `json:"initiate_login_uri" gorm:"column:initiate_login_uri;not null;default:''"`
	ClientURI        string `json:"client_uri" gorm:"column:client_uri;not null;default:''"`

	// LoginDomain is a host its tenant registered for the login screen; the
	// client's sign-in and consent screens open there while the tenant's
	// proof of the host holds (pkg/logindomain). "" is the deployment's own.
	LoginDomain string `json:"login_domain" gorm:"column:login_domain;not null;default:''"`

	// Authentication Provider Settings
	// Controls which authentication methods are available for this client
	EnabledAuthProviders pq.StringArray `json:"enabled_auth_providers" gorm:"type:text[];column:enabled_auth_providers;default:'{email,google}'"`

	// Consent Flow Configuration
	// SkipConsent bypasses the OAuth consent screen; SkipLogoutConsent bypasses
	// the logout confirmation. Intended for first-party/trusted clients so users
	// aren't prompted on every login. Propagated to Hydra's per-client
	// skip_consent / skip_logout_consent (admin-API-only) fields on sync.
	SkipConsent       bool `json:"skip_consent" gorm:"column:skip_consent;default:false"`
	SkipLogoutConsent bool `json:"skip_logout_consent" gorm:"column:skip_logout_consent;default:false"`

	// Access Token Format
	// nil inherits the deployment-wide strategy (Hydra `strategies.access_token`,
	// currently opaque); "jwt" makes this client's access tokens self-contained so
	// a resource server can validate them offline via OIDC discovery / JWKS.
	// Propagated to Hydra's per-client access_token_strategy, which overrides the
	// global setting for this client only.
	AccessTokenStrategy *string `json:"access_token_strategy" gorm:"column:access_token_strategy;null"`

	// ExchangesTokensFor names the resource servers the client is: it may
	// exchange a person's access token for one of them for one of another
	// resource server (RFC 8693). Empty, it exchanges none. An administrator
	// says so: the person is not asked.
	ExchangesTokensFor pq.StringArray `json:"exchanges_tokens_for" gorm:"type:text[];column:exchanges_tokens_for;not null;default:'{}'"`

	// Microsoft OAuth settings (optional - client-specific credentials)
	MicrosoftOAuthEnabled bool    `json:"microsoft_oauth_enabled" gorm:"column:microsoft_oauth_enabled;default:false"`
	MicrosoftClientID     *string `json:"-" gorm:"column:microsoft_client_id;null"`
	MicrosoftClientSecret *string `json:"-" gorm:"column:microsoft_client_secret;null;serializer:sealed"`
	MicrosoftTenantID     *string `json:"microsoft_tenant_id" gorm:"column:microsoft_tenant_id;null"`

	// Apple OAuth settings (optional - client-specific credentials)
	AppleOAuthEnabled bool    `json:"apple_oauth_enabled" gorm:"column:apple_oauth_enabled;default:false"`
	AppleClientID     *string `json:"-" gorm:"column:apple_client_id;null"`
	AppleTeamID       *string `json:"-" gorm:"column:apple_team_id;null"`
	AppleKeyID        *string `json:"-" gorm:"column:apple_key_id;null"`
	ApplePrivateKey   *string `json:"-" gorm:"column:apple_private_key;null;serializer:sealed"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// BeforeCreate sets UUID if not provided
func (c *Client) BeforeCreate(tx *gorm.DB) error {
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	return nil
}

// PublicClient returns client data safe for public consumption
type PublicClient struct {
	System       bool      `json:"system"`
	ID           uuid.UUID `json:"id"`
	TenantID     uuid.UUID `json:"tenant_id"`
	ClientID     string    `json:"client_id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Logo         string    `json:"logo"`
	RedirectURIs []string  `json:"redirect_uris"`
	GrantTypes   []string  `json:"grant_types"`
	Scopes       []string  `json:"scopes"`
	Public       bool      `json:"public"`
	Active       bool      `json:"active"`

	// OAuth Settings (public fields only)
	GoogleOAuthEnabled bool    `json:"google_oauth_enabled"`
	GoogleRedirectURI  *string `json:"google_redirect_uri"`
	GithubOAuthEnabled bool    `json:"github_oauth_enabled"`

	// CORS Allowed Origins
	AllowedOrigins []string `json:"allowed_origins"`

	// Logout Redirect Policy
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris"`

	// Resource servers the client's access tokens are for.
	Audience []string `json:"audience"`

	// How the client authenticates at the token endpoint, and — for one
	// that does so with a key — its public keys or where they are fetched.
	TokenEndpointAuthMethod     string          `json:"token_endpoint_auth_method"`
	TokenEndpointAuthSigningAlg string          `json:"token_endpoint_auth_signing_alg,omitempty"`
	JWKS                        json.RawMessage `json:"jwks,omitempty"`
	JWKSURI                     string          `json:"jwks_uri,omitempty"`

	// Where the client's backend is told that a user's session has ended.
	BackChannelLogoutURI string `json:"backchannel_logout_uri"`

	// Where the application starts a sign-in, and its home page.
	InitiateLoginURI string `json:"initiate_login_uri"`
	ClientURI        string `json:"client_uri"`

	// The host whose login screen the client's flows open; "" is the
	// deployment's own.
	LoginDomain string `json:"login_domain"`

	// Authentication Provider Settings
	EnabledAuthProviders []string `json:"enabled_auth_providers"`

	// Access Token Format (null = inherit the deployment-wide strategy)
	AccessTokenStrategy *string `json:"access_token_strategy"`

	// The resource servers whose access tokens the client exchanges.
	ExchangesTokensFor []string `json:"exchanges_tokens_for"`

	// Consent screens the client skips. An editor that cannot read these writes
	// them back as false, so they belong in every read of a client.
	SkipConsent       bool `json:"skip_consent"`
	SkipLogoutConsent bool `json:"skip_logout_consent"`

	// Microsoft OAuth (public fields)
	MicrosoftOAuthEnabled bool    `json:"microsoft_oauth_enabled"`
	MicrosoftTenantID     *string `json:"microsoft_tenant_id"`

	// Apple OAuth (public fields)
	AppleOAuthEnabled bool `json:"apple_oauth_enabled"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ToPublic converts Client to PublicClient
// defaultSignInMethods applies when a client has no provider list stored,
// matching the column default.
var defaultSignInMethods = []string{"email", "google"}

// AllowsSignInMethod reports whether users of this client may sign in with
// method: "email" (password) or a social provider name such as "google".
func (c *Client) AllowsSignInMethod(method string) bool {
	methods := []string(c.EnabledAuthProviders)
	if len(methods) == 0 {
		methods = defaultSignInMethods
	}
	listed := false
	for _, m := range methods {
		if m == method {
			listed = true
			break
		}
	}
	return listed
}

// AllowsPasskey reports whether users of this client may sign in with a
// passkey: wherever the password form is offered ("email" - a passkey is a
// stronger answer to the same question, so it needs no setting of its own), and
// where "passkey" is named, for a client that offers passkeys without
// passwords.
func (c *Client) AllowsPasskey() bool {
	return c.AllowsSignInMethod("email") || c.AllowsSignInMethod("passkey")
}

// IsAccountScreen reports whether c is the account screen's client - the one
// Authway registers in every tenant for users to manage their own sign-in. It is
// not every system client: the console's is one too, and a token issued to the
// console must not be able to add a way to sign in to an operator's account.
func (c *Client) IsAccountScreen() bool {
	return c.System && c.SystemKind == SystemKindAccount
}

func (c *Client) ToPublic() PublicClient {
	return PublicClient{
		System:       c.System,
		ID:           c.ID,
		TenantID:     c.TenantID,
		ClientID:     c.ClientID,
		Name:         c.Name,
		Description:  c.Description,
		Logo:         c.Logo,
		RedirectURIs: c.RedirectURIs,
		GrantTypes:   c.GrantTypes,
		Scopes:       c.Scopes,
		Public:       c.Public,
		Active:       c.Active,

		// OAuth public fields
		GoogleOAuthEnabled: c.GoogleOAuthEnabled,
		GoogleRedirectURI:  c.GoogleRedirectURI,
		GithubOAuthEnabled: c.GithubOAuthEnabled,

		// CORS origins
		AllowedOrigins: c.AllowedOrigins,

		// Logout policy
		PostLogoutRedirectURIs: c.PostLogoutRedirectURIs,

		Audience: nonNil(c.Audience),

		TokenEndpointAuthMethod:     c.AuthMethod(),
		TokenEndpointAuthSigningAlg: c.AssertionAlg(),
		JWKS:                        c.registeredKeys(),
		JWKSURI:                     c.JWKSURI,

		BackChannelLogoutURI: c.BackChannelLogoutURI,

		InitiateLoginURI: c.InitiateLoginURI,
		ClientURI:        c.ClientURI,
		LoginDomain:      c.LoginDomain,

		// Auth provider settings
		EnabledAuthProviders: c.EnabledAuthProviders,

		AccessTokenStrategy: c.AccessTokenStrategy,
		SkipConsent:         c.SkipConsent,
		SkipLogoutConsent:   c.SkipLogoutConsent,

		ExchangesTokensFor: append([]string{}, c.ExchangesTokensFor...),

		// Microsoft OAuth public fields
		MicrosoftOAuthEnabled: c.MicrosoftOAuthEnabled,
		MicrosoftTenantID:     c.MicrosoftTenantID,

		// Apple OAuth public fields
		AppleOAuthEnabled: c.AppleOAuthEnabled,

		CreatedAt: c.CreatedAt,
		UpdatedAt: c.UpdatedAt,
	}
}

// CreateClientRequest represents the request to create a new OAuth client
type CreateClientRequest struct {
	// System and SystemKind are set only by Authway itself (the Ensure…Client
	// functions); a request body cannot carry them.
	System bool `json:"-"`
	// RegisteredBy: see Client. Set by the handler from the caller's
	// credential, never read from a request.
	RegisteredBy *uuid.UUID `json:"-"`
	SystemKind   string     `json:"-"`
	// FromMetadataDocument is set only by pkg/clientdoc: the client_id is the
	// address of the client's metadata document, a form no request body may
	// choose.
	FromMetadataDocument bool `json:"-"`

	// TenantID names the tenant in the body; the X-Tenant-ID header may name
	// it instead, and when both do they must agree (the handler settles it).
	TenantID string `json:"tenant_id" validate:"omitempty,uuid"`
	Name     string `json:"name" validate:"required"`
	Public   bool   `json:"public"` // true: Public client (SPA, Mobile), false: Confidential client (Backend)

	// Client Credentials:
	// - Public clients: Only client_id is used (client_secret ignored/not required)
	// - Confidential clients: Both client_id and client_secret must be provided together, or both omitted for auto-generation
	ClientID     string `json:"client_id"`     // Optional: Custom client_id (for both public and confidential)
	ClientSecret string `json:"client_secret"` // Optional: Required only for confidential clients (ignored for public clients)

	Description string `json:"description"`
	// Logo is shown on the sign-in and consent screens: an absolute https
	// URL, validated in Create.
	Logo string `json:"logo"`
	// RedirectURIs is required only for redirect-based grants (authorization_code,
	// implicit) — see validateClientConfig. A struct tag cannot express that
	// condition, so the presence rule lives in validation.go — as does the
	// shape of each URI, which the `url` tag gets wrong for a native app's
	// private-use scheme (`com.example.app:/callback`).
	RedirectURIs []string `json:"redirect_uris"`
	GrantTypes   []string `json:"grant_types" validate:"required,min=1"`
	Scopes       []string `json:"scopes" validate:"required,min=1"`

	// The client's own sign-in provider apps (optional). The four providers
	// follow one rule — see providers.go.
	GoogleOAuthEnabled bool   `json:"google_oauth_enabled"`
	GoogleClientID     string `json:"google_client_id"`
	GoogleClientSecret string `json:"google_client_secret"`
	GoogleRedirectURI  string `json:"google_redirect_uri" validate:"omitempty,url"`

	GithubOAuthEnabled bool   `json:"github_oauth_enabled"`
	GithubClientID     string `json:"github_client_id"`
	GithubClientSecret string `json:"github_client_secret"`

	// CORS Allowed Origins for browser-based OAuth flows
	// Required for SPA clients using Authorization Code Flow with PKCE
	// Example: ["https://app.example.com", "https://staging.example.com"]
	AllowedOrigins []string `json:"allowed_origins" validate:"omitempty,dive,url"`

	// Logout Redirect Policy Configuration
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris" validate:"omitempty,dive,url"`

	// Audience: the resource servers the client's access tokens are for.
	// Validated in validateAudience.
	Audience []string `json:"audience"`

	// TokenEndpointAuthMethod: how the client authenticates at the token
	// endpoint. Empty takes what the kind of client implies — a secret for
	// a confidential client, none for a public one. private_key_jwt takes
	// JWKS or JWKSURI and gives the client no secret.
	// TokenEndpointAuthSigningAlg is the algorithm its assertion is signed
	// with; empty takes it from the keys (RS256 for keys fetched from
	// JWKSURI).
	TokenEndpointAuthMethod     string          `json:"token_endpoint_auth_method"`
	TokenEndpointAuthSigningAlg string          `json:"token_endpoint_auth_signing_alg"`
	JWKS                        json.RawMessage `json:"jwks"`
	JWKSURI                     string          `json:"jwks_uri"`

	// BackChannelLogoutURI: where the client's backend receives a logout
	// token when a user's session ends. Validated in
	// validateBackChannelLogoutURI.
	BackChannelLogoutURI string `json:"backchannel_logout_uri"`

	// InitiateLoginURI and ClientURI: where the application starts a
	// sign-in, and its home page (validateApplicationURI).
	InitiateLoginURI string `json:"initiate_login_uri"`
	ClientURI        string `json:"client_uri"`

	// LoginDomain: a host the tenant registered for its login screen, or "".
	LoginDomain string `json:"login_domain"`

	// Authentication Provider Settings
	// EnabledAuthProviders: array of provider names (email, google, github, microsoft, apple)
	EnabledAuthProviders []string `json:"enabled_auth_providers"`

	// Consent Flow Configuration (default: false — consent/logout screens shown)
	SkipConsent       bool `json:"skip_consent"`
	SkipLogoutConsent bool `json:"skip_logout_consent"`

	// Access Token Format (optional; empty inherits the deployment-wide strategy).
	// "jwt" lets a resource server validate this client's access tokens offline
	// via OIDC discovery / JWKS — at the cost of not being revocable before expiry.
	// Validated in validateAccessTokenStrategy, not by a struct tag — see the
	// comment there for why `oneof` cannot express this.
	AccessTokenStrategy string `json:"access_token_strategy"`

	// ExchangesTokensFor: see Client and validateTokenExchange.
	ExchangesTokensFor []string `json:"exchanges_tokens_for"`

	// Microsoft OAuth Settings (optional - client-specific credentials)
	MicrosoftOAuthEnabled bool   `json:"microsoft_oauth_enabled"`
	MicrosoftClientID     string `json:"microsoft_client_id"`
	MicrosoftClientSecret string `json:"microsoft_client_secret"`
	MicrosoftTenantID     string `json:"microsoft_tenant_id"`

	// Apple OAuth Settings (optional - client-specific credentials)
	AppleOAuthEnabled bool   `json:"apple_oauth_enabled"`
	AppleClientID     string `json:"apple_client_id"`
	AppleTeamID       string `json:"apple_team_id"`
	AppleKeyID        string `json:"apple_key_id"`
	ApplePrivateKey   string `json:"apple_private_key"`
}

// ScopedCreateClientRequest is the reduced client-creation surface exposed
// to service_client credentials (pkg/serviceclient) via the GetClientAuth
// middleware. It deliberately excludes every field a full admin caller can
// set — Apple/Google/GitHub/Microsoft secrets, MFA, logout policy, custom
// client_id/client_secret — so a leaked service credential cannot escalate
// beyond "create an OAuth client with these public-facing settings, in the
// tenant the credential is scoped to." GrantTypes additionally excludes
// client_credentials/implicit: a scoped credential must never be able to
// mint another M2M credential.
//
// BackChannelLogoutURI is among them: where an application's own backend is
// told of a logout is the application's to say, and the address is held to
// the same rule whoever registers it (a public https address — see
// validateBackChannelLogoutURI). Audience is not: it names an API, and
// whether a tenant may claim one is a question of its own.
type ScopedCreateClientRequest struct {
	Name                 string   `json:"name" validate:"required"`
	Public               bool     `json:"public"`
	RedirectURIs         []string `json:"redirect_uris"`
	GrantTypes           []string `json:"grant_types" validate:"required,min=1,dive,oneof=authorization_code refresh_token urn:ietf:params:oauth:grant-type:device_code"`
	Scopes               []string `json:"scopes" validate:"required,min=1"`
	AllowedOrigins       []string `json:"allowed_origins" validate:"omitempty,dive,url"`
	BackChannelLogoutURI string   `json:"backchannel_logout_uri"`
	InitiateLoginURI     string   `json:"initiate_login_uri"`
	ClientURI            string   `json:"client_uri"`
}

// AgentCreateClientRequest is what an agent registers an application with
// (dev-docs/agent-access.md): what any service credential may say, which of
// the APIs the tenant's applications already name it is for, and whether its
// access tokens are JWTs — an agent building an API that verifies them needs to.
type AgentCreateClientRequest struct {
	ScopedCreateClientRequest
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris" validate:"omitempty,dive,url"`
	Audience               []string `json:"audience"`
	AccessTokenStrategy    string   `json:"access_token_strategy"`
}

// AgentUpdateClientRequest is what an agent may change of one: no provider
// credentials, no keys, not whether the client is public or on, and not
// whether people are asked for their consent.
type AgentUpdateClientRequest struct {
	Name                   string   `json:"name"`
	Description            *string  `json:"description"`
	RedirectURIs           []string `json:"redirect_uris" validate:"omitempty,min=1"`
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris" validate:"omitempty,dive,url"`
	AllowedOrigins         []string `json:"allowed_origins" validate:"omitempty,dive,url"`
	GrantTypes             []string `json:"grant_types" validate:"omitempty,min=1,dive,oneof=authorization_code refresh_token urn:ietf:params:oauth:grant-type:device_code"`
	Scopes                 []string `json:"scopes" validate:"omitempty,min=1"`
	Audience               []string `json:"audience"`
	AccessTokenStrategy    *string  `json:"access_token_strategy"`
	BackChannelLogoutURI   *string  `json:"backchannel_logout_uri"`
	InitiateLoginURI       *string  `json:"initiate_login_uri"`
	ClientURI              *string  `json:"client_uri"`
}

// ToUpdateClientRequest is the change as the service takes it.
func (r *AgentUpdateClientRequest) ToUpdateClientRequest() *UpdateClientRequest {
	return &UpdateClientRequest{
		Name: r.Name, Description: r.Description, RedirectURIs: r.RedirectURIs, PostLogoutRedirectURIs: r.PostLogoutRedirectURIs,
		AllowedOrigins: r.AllowedOrigins, GrantTypes: r.GrantTypes, Scopes: r.Scopes, Audience: r.Audience,
		AccessTokenStrategy: r.AccessTokenStrategy, BackChannelLogoutURI: r.BackChannelLogoutURI, InitiateLoginURI: r.InitiateLoginURI, ClientURI: r.ClientURI,
	}
}

// ToCreateClientRequest maps the whitelisted fields into the full request
// client.Service.Create accepts, forcing tenantID from the caller's
// validated scope (never the request body) and leaving every
// non-whitelisted field at its zero value.
func (r *ScopedCreateClientRequest) ToCreateClientRequest(tenantID string) *CreateClientRequest {
	return &CreateClientRequest{
		TenantID:       tenantID,
		Name:           r.Name,
		Public:         r.Public,
		RedirectURIs:   r.RedirectURIs,
		GrantTypes:     r.GrantTypes,
		Scopes:         r.Scopes,
		AllowedOrigins: r.AllowedOrigins,

		BackChannelLogoutURI: r.BackChannelLogoutURI,
		InitiateLoginURI:     r.InitiateLoginURI,
		ClientURI:            r.ClientURI,
	}
}

// UpdateClientRequest represents the request to update an OAuth client
type UpdateClientRequest struct {
	Name string `json:"name"`
	// Description and Logo change only when named; an empty string clears.
	Description *string `json:"description"`
	// Logo is shown on the sign-in and consent screens — validated as an
	// absolute https URL in Update.
	Logo         *string  `json:"logo"`
	RedirectURIs []string `json:"redirect_uris" validate:"omitempty,min=1"`
	GrantTypes   []string `json:"grant_types" validate:"omitempty,min=1"`
	Scopes       []string `json:"scopes" validate:"omitempty,min=1"`
	Public       *bool    `json:"public"` // Pointer to allow explicit false
	Active       *bool    `json:"active"` // Pointer to allow explicit false

	// Google OAuth Settings (optional)
	GoogleOAuthEnabled *bool   `json:"google_oauth_enabled"` // Pointer to allow explicit false
	GoogleClientID     *string `json:"google_client_id"`
	GoogleClientSecret *string `json:"google_client_secret"`
	GoogleRedirectURI  *string `json:"google_redirect_uri" validate:"omitempty,url"`

	// GitHub OAuth Settings (optional) — the same rule as the other providers.
	GithubOAuthEnabled *bool   `json:"github_oauth_enabled"`
	GithubClientID     *string `json:"github_client_id"`
	GithubClientSecret *string `json:"github_client_secret"`

	// CORS Allowed Origins
	AllowedOrigins []string `json:"allowed_origins" validate:"omitempty,dive,url"`

	// Logout Redirect Policy Configuration
	// PostLogoutRedirectURIs: empty array means "clear", nil means "not provided"
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris" validate:"omitempty,dive,url"`

	// Audience: empty array means "clear", nil means "not provided".
	Audience []string `json:"audience"`

	// TokenEndpointAuthMethod cannot be changed: naming a different one is
	// refused. JWKS / JWKSURI replace the keys of a client that authenticates
	// with one (giving one clears the other); the signing algorithm is taken
	// from them again unless TokenEndpointAuthSigningAlg names one, which
	// may also be given alone.
	TokenEndpointAuthMethod     *string         `json:"token_endpoint_auth_method"`
	TokenEndpointAuthSigningAlg *string         `json:"token_endpoint_auth_signing_alg"`
	JWKS                        json.RawMessage `json:"jwks"`
	JWKSURI                     *string         `json:"jwks_uri"`

	// BackChannelLogoutURI: "" means "clear", nil means "not provided".
	BackChannelLogoutURI *string `json:"backchannel_logout_uri"`
	// InitiateLoginURI and ClientURI: "" clears, nil leaves as is.
	InitiateLoginURI *string `json:"initiate_login_uri"`
	ClientURI        *string `json:"client_uri"`
	// LoginDomain: a host the tenant registered; "" clears, nil leaves as is.
	LoginDomain *string `json:"login_domain"`

	// Authentication Provider Settings
	// EnabledAuthProviders: array of provider names (email, google, github, microsoft, apple)
	// Empty array means "clear all", nil means "not provided"
	EnabledAuthProviders []string `json:"enabled_auth_providers"`

	// Consent Flow Configuration (pointer: nil = not provided, allows explicit false)
	SkipConsent       *bool `json:"skip_consent"`
	SkipLogoutConsent *bool `json:"skip_logout_consent"`

	// Access Token Format: nil = not provided, "" = clear (inherit global),
	// "jwt"/"opaque" = pin this client. No struct tag — `omitempty` does not
	// short-circuit for a non-nil pointer to "", so `oneof` would reject the
	// un-pin signal. See validateAccessTokenStrategy.
	AccessTokenStrategy *string `json:"access_token_strategy"`

	// ExchangesTokensFor: empty array means "none", nil means "not provided".
	ExchangesTokensFor []string `json:"exchanges_tokens_for"`

	// Microsoft OAuth Settings (optional - client-specific credentials)
	MicrosoftOAuthEnabled *bool   `json:"microsoft_oauth_enabled"`
	MicrosoftClientID     *string `json:"microsoft_client_id"`
	MicrosoftClientSecret *string `json:"microsoft_client_secret"`
	MicrosoftTenantID     *string `json:"microsoft_tenant_id"`

	// Apple OAuth Settings (optional - client-specific credentials)
	AppleOAuthEnabled *bool   `json:"apple_oauth_enabled"`
	AppleClientID     *string `json:"apple_client_id"`
	AppleTeamID       *string `json:"apple_team_id"`
	AppleKeyID        *string `json:"apple_key_id"`
	ApplePrivateKey   *string `json:"apple_private_key"`
}

// ClientCredentials represents client ID and secret
type ClientCredentials struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// Sync state constants for SyncStatus.State.
const (
	SyncStateOK      = "ok"      // upstream confirmed the change
	SyncStateFailed  = "failed"  // upstream rejected or unreachable; DB drift
	SyncStateSkipped = "skipped" // operation didn't require an upstream call
)

// SyncStatus describes the outcome of replicating a client-config change to
// the upstream OAuth2/OIDC provider (currently Ory Hydra).
//
// API responses include this so callers can detect drift between Authway's
// database and Hydra without scraping logs, instead of a warning in the log
// behind a 200 OK.
type SyncStatus struct {
	State string `json:"state"`           // "ok", "failed", "skipped"
	Error string `json:"error,omitempty"` // human-readable upstream error
}

// OK reports whether the sync completed successfully (or wasn't needed).
func (s SyncStatus) OK() bool {
	return s.State == SyncStateOK || s.State == SyncStateSkipped
}

// nonNil returns values, or an empty list for nil, so a JSON answer carries
// [] rather than null.
func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
