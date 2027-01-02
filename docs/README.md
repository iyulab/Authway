# Authway Documentation

See [CHANGELOG.md](../CHANGELOG.md) for the current release and full history.

## Recent additions

Since the feature set below was last written up, these have shipped —
covered in the CHANGELOG rather than a dedicated guide for now:

- **Invitation-only onboarding by default** - every account starts from an
  invitation unless a tenant opens sign-up
- **Magic-link sign-in** - passwordless email links, gated by the same
  sign-up policy as password and social accounts
- **MFA (TOTP)** - encrypted secrets, backup codes
- **Audit logging** - auth, admin and webhook actions per tenant

---

## What Authway is

- **[Constitution](./CONSTITUTION.md)** - What Authway is for and the rules it keeps whatever is built next
- **[Scope](./scope.md)** - What is in Authway and what stays with the applications that use it
- **[Conformance](./CONFORMANCE.md)** - What the OpenID Foundation's conformance suite finds on both editions, and how to repeat the run

## Core Documentation

### Getting Started
- **[Setup Guide](./SETUP.md)** - Installation, first-user invitation flow, client registration, SDK integration
- **[SDK Reference](./SDK_REFERENCE.md)** - Full API documentation for React and Vanilla JS SDKs

### Features & Integration
- **[Features Guide](./FEATURES.md)** - Custom claims written by your backend ([claims API](./api/claims.md)), Popup Login, Logout Redirects, OAuth/JWT Best Practices
- **[Backend Integration](./BACKEND_INTEGRATION.md)** - Protect your APIs with JWT validation
- **[Your own sign-in address](./LOGIN_DOMAINS.md)** - Show the sign-in and consent screens at a domain you own: register the host, prove it with a DNS TXT record, serve the screen there, choose it for a client
- **[.NET client](../clients/csharp/README.md)** - `Authway.Client`: the administration API, typed refusals and webhook verification from a .NET backend
- **[Client Management API](./api/client-management.md)** - OAuth client config, Hydra sync semantics, application-type matrix (ASP.NET / SPA / M2M)
- **[Console accounts](./api/console-accounts.md)** - Administering with an account of the system tenant: memberships (operator · owner · admin), which tenant a call is about
- **[Delegation](./api/delegation.md)** - A client acting for a user who is away: the `delegation` scope, exchanging the handle (RFC 8693), `act` at the resource server, revoking
- **[Calling another API for the person](./api/token-exchange.md)** - A service exchanges the access token it was called with for one of another API (RFC 8693)
- **[Service Clients](./api/service-clients.md)** - Tenant-scoped machine credentials for provisioning clients and writing claims
- **[Custom Claims](./api/claims.md)** - Claims your backend stores for a user, and where they appear
- **[The User's Own Account](./api/account.md)** - Reading the profile and deleting the account with the user's access token; the recent sign-in requirement
- **[What Authway keeps about a user](./data-facts.md)** - What is stored, for how long, what leaves Authway, and what deleting an account removes
- **[Errors](./api/errors.md)** - Problem details (RFC 9457): `detail` to show, `code` to branch on
- **[Groups](./api/groups.md)** - Groups of a tenant's people, told to its applications
- **[Roles of an application](./api/application-roles.md)** - An application declares its roles, administrators give them to people and groups, and it reads them in the token or asks
- **[Access for an agent](./api/agent-access.md)** - One approval by a person, and an agent makes accounts, gets access tokens and registers applications by itself, in production too
- **[Test accounts](./api/test-accounts.md)** - On a development installation, sign in as people with different permissions by choosing them on the login screen
- **[Webhooks](./api/webhooks.md)** - Events, payloads, signatures, deliveries
- **[Login, Consent and Logout Flows](./api/login-flows.md)** - The contract a login screen uses: flow ids, sign-in methods, magic links, capabilities

### Operations
- **[Deployment Guide](./DEPLOYMENT.md)** - Azure, Docker, CORS, production checklist
- **[Database Guide](./DATABASE.md)** - Schema, migrations, auto-migration system

## Samples

Example applications in `../samples/`:

- **[ASP.NET sample](../samples/asp-sample/)** - A server-side application that signs users in and keeps its own session
- **[React sample](../samples/react-sdk-sample/)** - A browser application that signs users in and calls an API
- **[ASP.NET API sample](../samples/asp-api/)** - An API that accepts Authway access tokens
  - React with @authway/react SDK
  - Vanilla JS with oauth4webapi (learning OAuth2 internals)

## Architecture

```
Your App → Authway API (8080) → Hydra (4444) → PostgreSQL
```

**Key Concepts**:
- **Auto-Discovery**: Apps only need the Authway API URL
- **Config Endpoint**: `GET /.well-known/authway-config`
- **One backend**: The API serves the login screens, the admin console and Authway's own APIs
- **OAuth Server**: Hydra handles OAuth 2.0 protocol

## Support

- **GitHub Issues**: [github.com/iyulab/authway/issues](https://github.com/iyulab/authway/issues)
- **Main README**: [../README.md](../README.md)
