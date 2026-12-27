# Authway Setup Guide

Complete guide to install, configure, and integrate Authway authentication.
See [CHANGELOG.md](../CHANGELOG.md) for the current release.

## Table of Contents

- [Prerequisites](#prerequisites)
- [Quick Start](#quick-start)
- [Creating the First User](#creating-the-first-user)
- [Client Registration](#client-registration)
- [SDK Integration](#sdk-integration)
- [Configuration](#configuration)
- [Next Steps](#next-steps)

---

## Prerequisites

- **Node.js** 22.12+ and **pnpm** 10+
- **Go** 1.26+ (for backend development)
- **Docker** (for the backing services: PostgreSQL, Redis, MailHog, Hydra)

---

## Quick Start

See the [README Quick Start](../README.md#quick-start) — it is the single
source for cloning, installing, starting the backing services (Postgres,
Redis, MailHog and Hydra together via `docker compose up -d`), and running
each app. Keeping one copy here would drift from it the way this section
previously did.

---

## Creating the First User

A new tenant is **invitation-only**: there is no public sign-up form until the
tenant opens one ([who may sign up](FEATURES.md#who-can-have-an-account)). On a brand-new
instance or tenant nobody exists yet, so the first invitation is issued with the
admin API key rather than by a signed-in person. The console does the same under
*Invitations*.

In development the API prints an admin API key each time it starts
(`Auto-generated AUTHWAY_ADMIN_API_KEY`). To keep one across restarts, put
`AUTHWAY_ADMIN_API_KEY=` and a value of your own in `apps/central/api/.env`.

```bash
export AUTHWAY_ADMIN_API_KEY=<the key>

# 1. The tenant: a new installation has one, "default". Take its id.
curl http://localhost:8080/api/v1/tenants \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY"

# 2. Invite the first user
curl -X POST http://localhost:8080/api/v1/invitations \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "X-Tenant-ID: <tenant-id>" \
  -H "Content-Type: application/json" \
  -d '{"email":"first.user@example.com"}'
# 201 — inviter_id is null and inviter_name reads "system"
```

The invitee receives an email with a link; opening it and choosing a password
creates the account. In local development the mail is in MailHog
(http://localhost:8025). The link is only in the mail — the database keeps a hash
of its token — so an installation needs a mail server to invite anyone.

Once that user exists, they can invite others normally and those invitations are
attributed to them instead of to the system.

> Trying an application as people with different permissions? On a development
> installation, [test accounts](api/test-accounts.md) need no invitation, mailbox
> or password.

> Magic links and social login do **not** provide a way around this. A magic
> link is only issued for an address that already has a pending invitation (or
> an existing account), and a first-time Google/GitHub/Microsoft/Apple sign-in
> is refused unless that address was invited into the tenant. Signing in to an
> account that already exists is unaffected.

---

## Client Registration

Authway supports two OAuth 2.0 client types as defined by [RFC 6749](https://datatracker.ietf.org/doc/html/rfc6749#section-2.1):

| Type | Use Case | Security | Example |
|------|----------|----------|---------|
| **Public** | SPA, Mobile, Desktop, CLI | PKCE (no secret) | React, Vue, mobile and desktop apps ([native app redirects](api/client-management.md#native-apps-desktop-command-line-mobile)) |
| **Confidential** | Backend Services | Client Secret | Node.js API, ASP.NET |

### Public Clients (SPA, Mobile)

Public clients **cannot securely store secrets** - they use PKCE instead.

**Create Public Client**:
```bash
curl -X POST http://localhost:8080/api/v1/clients \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "YOUR_TENANT_ID",
    "client_id": "my_spa_app",
    "name": "My SPA Application",
    "public": true,
    "redirect_uris": ["http://localhost:5173"],
    "allowed_origins": ["http://localhost:5173"],
    "grant_types": ["authorization_code", "refresh_token"],
    "scopes": ["openid", "profile", "email"]
  }'
```

**Response**:
```json
{
  "client_id": "my_spa_app",
  "client_secret": "",  // Empty for public clients
  "public": true,
  "grant_types": ["authorization_code", "refresh_token"]
}
```

**Key Points**:
- ✅ `token_endpoint_auth_method: "none"`
- ✅ PKCE required (automatic in SDKs)
- ✅ `allowed_origins` required for a browser application: the origins its pages are served from
- ❌ No client_secret stored or transmitted

### Confidential Clients (Backend Services)

Confidential clients **can securely store secrets** on the backend.

**Create Confidential Client**:
```bash
curl -X POST http://localhost:8080/api/v1/clients \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "YOUR_TENANT_ID",
    "name": "Backend Service",
    "public": false,
    "redirect_uris": ["https://api.example.com/callback"],
    "grant_types": ["authorization_code", "refresh_token", "client_credentials"],
    "scopes": ["openid", "profile", "email", "api"]
  }'
```

**Response**:
```json
{
  "client_id": "authway_AbCd1234567890XyZ",
  "client_secret": "secret_1234567890abcdefghijklmnopqrstuvwxyz",
  "public": false,
  "grant_types": ["authorization_code", "refresh_token", "client_credentials"]
}
```

**Key Points**:
- ✅ `token_endpoint_auth_method: "client_secret_post"` (the default; register `"client_secret_basic"` for a library that sends HTTP Basic)
- ✅ Supports `client_credentials` grant
- 🔒 **Store secret securely** (environment variables, vault)

### Machine-to-Machine (M2M) Clients

A service that calls an API on its own behalf uses `client_credentials` only. This
grant never redirects a browser, so **`redirect_uris` is omitted entirely** — do not
invent a placeholder URI, it would also become the client's post-logout URI.

```bash
curl -X POST http://localhost:8080/api/v1/clients \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "YOUR_TENANT_ID",
    "name": "Batch Worker",
    "public": false,
    "grant_types": ["client_credentials"],
    "scopes": ["api"]
  }'
```

**Key Points**:
- ✅ No `redirect_uris`, no `post_logout_redirect_uris`
- ✅ Must be confidential (`public: false`) — public clients cannot use `client_credentials`
- ⚠️ Supply **both** `client_id` and `client_secret` or **neither**; supplying only one is rejected with `400 confidential_client_partial_credentials`
- 💡 If a resource server must validate these tokens offline (JWKS), add `"access_token_strategy": "jwt"` — see [Backend Integration](BACKEND_INTEGRATION.md). Access tokens are opaque by default.

### Redirect URI Configuration

**Best Practices**:

```javascript
// Development
redirect_uris: [
  "http://localhost:3000",
  "http://localhost:5173"
]

// Production
redirect_uris: [
  "https://app.example.com",
  "https://www.example.com/auth/callback"
]

// Logout URIs (optional - auto-populated from redirect_uris if omitted)
post_logout_redirect_uris: [
  "https://app.example.com/logged-out"
]
```

**Rules**:
- ✅ Exact match required (no wildcards)
- ✅ HTTPS required in production
- ✅ Multiple URIs supported
- ❌ No path traversal allowed

### Smart Defaults (Zero Configuration)

Authway minimizes boilerplate by auto-populating logout settings:

| Field | Explicit Value | Smart Default |
|-------|----------------|---------------|
| `post_logout_redirect_uris` | Uses provided value | Copies from `redirect_uris` |

**Example - Minimal Configuration**:
```bash
# Logout URIs are taken from redirect_uris
curl -X POST http://localhost:8080/api/v1/clients \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "...",
    "name": "My App",
    "redirect_uris": ["http://localhost:3000"],
    "allowed_origins": ["http://localhost:3000"],
    "public": true,
    "grant_types": ["authorization_code", "refresh_token"],
    "scopes": ["openid", "profile", "email"]
  }'

# Result: post_logout_redirect_uris = ["http://localhost:3000"] (auto)
```

**Override When Needed**:
```bash
# Explicit logout URIs for custom logout flow
curl -X POST http://localhost:8080/api/v1/clients \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "...",
    "name": "My App",
    "redirect_uris": ["http://localhost:3000/callback"],
    "post_logout_redirect_uris": ["http://localhost:3000/goodbye"],
    "allowed_origins": ["http://localhost:3000"],
    "public": true,
    "grant_types": ["authorization_code", "refresh_token"],
    "scopes": ["openid", "profile", "email"]
  }'
```

---

## SDK Integration

### React Integration

#### 1. Install SDK

```bash
npm install @authway/react
# or
pnpm add @authway/react
```

#### 2. Configure Provider

```tsx
import { AuthwayProvider } from '@authway/react'

function App() {
  return (
    <AuthwayProvider
      config={{
        domain: 'http://localhost:8080',  // Your Authway deployment (the API URL)
        clientId: 'my_spa_app',
        redirectUri: window.location.origin
      }}
    >
      <YourApp />
    </AuthwayProvider>
  )
}
```

#### 3. Use Auth Hooks

```tsx
import { useAuth } from '@authway/react'

function Dashboard() {
  const { isAuthenticated, user, loginWithPopup, logout } = useAuth()

  if (!isAuthenticated) {
    return <button onClick={() => loginWithPopup()}>Login</button>
  }

  return (
    <div>
      <h1>Welcome, {user.name}!</h1>
      <p>Email: {user.email}</p>
      <button onClick={() => logout()}>Logout</button>
    </div>
  )
}
```

### Vanilla JS/TypeScript Integration

#### 1. Install SDK

```bash
npm install @authway/client
```

#### 2. Initialize Client

```typescript
import { AuthwayClient } from '@authway/client'

const client = new AuthwayClient({
  domain: 'http://localhost:8080',
  clientId: 'my_spa_app',
  redirectUri: window.location.origin
})

// Wait for auto-discovery
await client.waitForReady()
```

#### 3. Authentication

```typescript
// Login with popup (recommended)
await client.loginWithPopup()

// Login with redirect
await client.loginWithRedirect()

// Get user info
const user = await client.getUser()
console.log(user.name, user.email)

// Get access token
const token = await client.getAccessToken()

// Logout
await client.logout()
```

---

## Configuration

Server settings for the API (database, OAuth server, email, CORS) are in
[CONFIGURATION.md](../CONFIGURATION.md).

### Auto-Discovery Endpoint

The SDK finds the OAuth server from the deployment's bootstrap document:

```bash
GET http://localhost:8080/.well-known/authway-config
```

**Response**:
```json
{
  "issuer": "http://localhost:4444",
  "api_url": "http://localhost:8080",
  "auth_ui": "http://localhost:3001",
  "version": "0.5.0"
}
```

Endpoints (authorize, token, userinfo, end session, JWKS) then come from the
issuer's standard OpenID Connect discovery document,
`<issuer>/.well-known/openid-configuration`.

### Browser origins (CORS)

Which pages may call the API from a browser is decided in three ways:

| Caller | What it may call | How it is admitted |
|---|---|---|
| A page on **any origin** | The documents that describe the deployment: `/.well-known/authway-config`, `/api/v1/capabilities` | Always (`Access-Control-Allow-Origin: *`) |
| An **application's** pages | The routes a signed-in user calls with their own access token: `/api/v1/profile/*`, `/api/v1/users/mfa/*`, `POST /api/v1/logout` | The origin is listed in `allowed_origins` on one of the deployment's active clients. No cookies are accepted from it — the token is the credential. |
| The deployment's **own** login screens and admin console | Everything, with cookies | The origin is listed in `AUTHWAY_CORS_ALLOWED_ORIGINS` (comma-separated) |

So a new browser application needs no change to the deployment: register its
origin on its client and its pages can call the user-token routes. A change to
`allowed_origins` takes effect within a minute.

The admin API is never open to an application's origin. Call it from a backend.

The OIDC endpoints (authorization, token, discovery, JWKS, userinfo) are served
by the authorization server, which has its own CORS setting.

Register an application's origin when you create its client:

```json
{ "public": true, "redirect_uris": ["https://app.example.com/callback"], "allowed_origins": ["https://app.example.com"] }
```

---

## Next Steps

### Development
- **[SDK Reference](./SDK_REFERENCE.md)** - Complete API documentation
- **[Backend Integration](./BACKEND_INTEGRATION.md)** - Integrate with your backend
- **[Features Guide](./FEATURES.md)** - Custom claims written by your backend ([claims API](./api/claims.md)), popup login, logout policies

### Deployment
- **[Deployment Guide](./DEPLOYMENT.md)** - Azure, Docker, production setup
- **[Database Migrations](./DATABASE.md)** - Schema changes and versioning

### Samples
- **[ASP.NET sample](../samples/asp-sample/)** - A server-side application
- **[React sample](../samples/react-sdk-sample/)** and **[ASP.NET API sample](../samples/asp-api/)** - A browser application and the API it calls

---

## Troubleshooting

### Common Issues

**Issue: "Client not found"**
- Verify `client_id` is registered
- Check tenant_id matches

**Issue: "Redirect URI mismatch"**
- Ensure exact URI match in client registration
- Check protocol (http vs https)

**Issue: "CORS error"**
- Calling a user-token route from an application: add the page's origin to `allowed_origins` on its client (exact match — scheme, host and port), then wait up to a minute
- Calling the admin API from a browser application: not allowed — call it from a backend
- A login screen or console you host yourself: add its origin to `AUTHWAY_CORS_ALLOWED_ORIGINS`

**Issue: "Invalid client_secret"** (Confidential clients)
- Verify secret is correct
- Check the client sends its secret the way it was registered: in the body for `"client_secret_post"`, as HTTP Basic for `"client_secret_basic"` — the other way is refused

### Getting Help

- **GitHub Issues**: [github.com/iyulab/authway/issues](https://github.com/iyulab/authway/issues)
- **Documentation**: [./README.md](./README.md)
- **Samples**: [../samples/](../samples/)
