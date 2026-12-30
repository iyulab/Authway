/**
 * Authway client configuration
 */
export interface AuthwayConfig {
  /**
   * URL of your Authway deployment (e.g. 'https://auth.example.com', or
   * 'http://localhost:8080' in local development).
   *
   * The client asks it for `/.well-known/authway-config` to find the OIDC
   * issuer, then takes every endpoint from the issuer's OpenID Connect
   * discovery document. A deployment that serves no such document is treated
   * as its own issuer.
   */
  domain: string

  /**
   * OAuth 2.0 client ID
   */
  clientId: string

  /**
   * OIDC issuer URL. Set it only to skip asking `domain` for it — every
   * endpoint is still read from the issuer's discovery document.
   * @default discovered from domain
   */
  issuer?: string

  /**
   * Redirect URI after authentication
   * @default window.location.origin
   */
  redirectUri?: string

  /**
   * The APIs the access token is for, separated by spaces — each one the
   * client is registered for. Sent as the authorization request's `audience`;
   * left out, the token is for every API the client is registered for. The
   * token keeps them when it is renewed.
   */
  audience?: string

  /**
   * OAuth scopes
   * @default 'openid profile email'
   */
  scope?: string

  /**
   * Ask for a refresh token, so that an access token that runs out is
   * renewed without sending the user through authorization again: adds
   * `offline_access` to the requested scope. The client must be registered
   * for it — the `refresh_token` grant and the `offline_access` scope —
   * or the provider refuses the sign-in.
   *
   * A refresh token is kept where the other tokens are (`cacheLocation`).
   * @default false
   */
  useRefreshTokens?: boolean

  /**
   * Where the tokens are kept.
   * - 'memory': only in the page. A reload or a new tab has none; call
   *   `checkSession()` to get them again from the user's session at the
   *   provider (a round trip there and back).
   * - 'sessionstorage': in the tab. They survive a reload and end with the
   *   tab; a new tab starts without them, as with 'memory'.
   * - 'localstorage': in the browser, shared by every tab, until logout.
   *
   * No location keeps tokens from a script running in the page — one that
   * cannot read them can still ask the provider for new ones. The choice is
   * how long, and how widely, tokens lie around: the default leaves none
   * behind when the tab is closed, and costs no round trip on a reload.
   * @default 'sessionstorage'
   */
  cacheLocation?: 'memory' | 'sessionstorage' | 'localstorage'

  /**
   * Tenant ID for multi-tenant mode
   */
  tenantId?: string

  /**
   * How far a token's expiry is allowed for (seconds): an access token is
   * renewed this long before it expires, and an ID token is accepted this long
   * after, since this device's clock may be ahead of the issuer's.
   * @default 60
   */
  leeway?: number

  /**
   * Maximum token age for silent refresh (seconds)
   * @default 86400 (24 hours)
   */
  maxAge?: number

  /**
   * Enable DPoP (Demonstrating Proof-of-Possession) RFC 9449
   * Adds an extra layer of security by binding tokens to a cryptographic key
   * @default false
   */
  useDPoP?: boolean
}

/**
 * Normalized configuration with defaults applied
 */
export interface NormalizedConfig extends Required<Omit<AuthwayConfig, 'audience' | 'tenantId' | 'issuer'>> {
  audience?: string
  tenantId?: string
  issuer?: string
}
