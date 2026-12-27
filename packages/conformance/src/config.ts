/**
 * Target provider configuration, read from the environment.
 *
 * The suite is black-box: it only knows the provider's public surface (the OIDC
 * issuer, the login-UI backend and the admin API) plus an SMTP capture service
 * that receives the provider's outgoing mail. Nothing here reaches into a
 * database or depends on the implementation language of the provider.
 */
export interface ConformanceConfig {
  /** OIDC issuer — discovery, authorize, token, userinfo. */
  issuer: string
  /** Backend the login UI talks to (login, consent, logout, invitations). */
  api: string
  /** Admin credential for provisioning test clients and invitations. */
  adminKey: string
  /** MailHog-compatible HTTP API that captured the provider's mail. */
  mailApi: string
  /** Tenant to provision into; resolved from the admin API when omitted. */
  tenantId?: string
  /**
   * The name under which the provider reaches this machine, for scenarios in
   * which the provider calls the suite (back-channel logout). `localhost`
   * unless the provider runs somewhere that calls this machine differently.
   */
  callbackHost: string
  /**
   * Where the suite serves a stand-in identity provider, e.g.
   * `http://localhost:9912`. The provider under test must be configured to
   * exchange codes and read profiles there for the sign-in provider named in
   * `idpStandInAs`. Required when the provider offers sign-in through other
   * identity providers at all.
   */
  idpStandIn?: string
  /** The sign-in provider the stand-in is put in the place of. */
  idpStandInAs: string
  /**
   * The console address the provider is configured with, when it signs
   * console accounts in to its console (e.g. `http://localhost:3000`). Unset,
   * the provider is expected to offer no console sign-in.
   */
  consoleUrl?: string
  /** Further addresses the console is served at, which the same sign-in returns to. */
  otherConsoleUrls: string[]
  /**
   * Where the suite serves a stand-in range service (the Pwned Passwords range
   * API's shape), e.g. `http://localhost:9913`. A provider that checks passwords
   * against known breaches (`capabilities.breached_password_check`) must be
   * configured to ask `<this>/range/`. Required for such a provider.
   */
  breachedPasswordRange?: string
  /**
   * Whether the deployment routes the issuer's browser endpoints to its API,
   * which gives a browser one session per tenant: the two share an address, or
   * the suite plays the routing (CONFORMANCE_EDGE_API).
   */
  sessionPerTenant: boolean
}

const REQUIRED = {
  issuer: 'CONFORMANCE_ISSUER',
  api: 'CONFORMANCE_API',
  adminKey: 'CONFORMANCE_ADMIN_KEY',
  mailApi: 'CONFORMANCE_MAIL_API',
} as const

export function loadConfig(env: NodeJS.ProcessEnv = process.env): ConformanceConfig {
  const missing = Object.values(REQUIRED).filter((name) => !env[name])
  if (missing.length > 0) {
    // Fail loudly instead of skipping: a suite that silently skips reports
    // green while having verified nothing.
    throw new Error(
      `Conformance target is not configured. Set: ${missing.join(', ')}. See packages/conformance/README.md.`,
    )
  }
  const trim = (v: string) => v.replace(/\/+$/, '')
  const consoleUrls = (env.CONFORMANCE_CONSOLE_URL ?? '').split(',').map((v) => trim(v.trim())).filter(Boolean)
  return {
    issuer: trim(env[REQUIRED.issuer]!),
    api: trim(env[REQUIRED.api]!),
    adminKey: env[REQUIRED.adminKey]!,
    mailApi: trim(env[REQUIRED.mailApi]!),
    tenantId: env.CONFORMANCE_TENANT_ID || undefined,
    callbackHost: env.CONFORMANCE_CALLBACK_HOST || 'localhost',
    idpStandIn: env.CONFORMANCE_IDP_STANDIN ? trim(env.CONFORMANCE_IDP_STANDIN) : undefined,
    idpStandInAs: env.CONFORMANCE_IDP_STANDIN_AS || 'google',
    consoleUrl: consoleUrls[0],
    otherConsoleUrls: consoleUrls.slice(1),
    breachedPasswordRange: env.CONFORMANCE_BREACHED_PASSWORD_RANGE ? trim(env.CONFORMANCE_BREACHED_PASSWORD_RANGE) : undefined,
    sessionPerTenant: !!env.CONFORMANCE_EDGE_API || trim(env[REQUIRED.issuer]!) === trim(env[REQUIRED.api]!),
  }
}
