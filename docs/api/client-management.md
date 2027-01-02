# Client Management API

The `/api/v1/clients/*` endpoints manage OAuth2/OIDC clients. Most of them
require admin authentication — either the long-lived `AUTHWAY_ADMIN_API_KEY`
(via `Authorization: Bearer …`) or the access token of a
[console account](./console-accounts.md).

`POST /api/v1/clients` (client creation) additionally accepts a third method:
a scoped **service client** credential — a tenant-scoped `client_credentials`
bearer token obtained from Hydra. A request authenticated this way may only
create clients in the tenant the credential was provisioned for, and is
restricted to a reduced field set (no provider secrets, no MFA/logout policy,
no custom `client_id`/`client_secret`). See
[Service Clients](./service-clients.md) for provisioning, token acquisition,
and the exact request restrictions. Every other `/clients*` route (`GET`,
`PUT`, `DELETE`, `regenerate-secret`, …) is unchanged and still accepts only
the two admin methods above. A missing or rejected credential answers `401` with
problem details with `"code": "unauthorized"` ([Errors](errors.md)).

This document covers two semantics that are easy to get wrong: **Hydra sync
visibility** and **client-config validation**.

---

## Hydra sync — best-effort by default, strict on demand

Authway stores OAuth client configuration in its own database and replicates
relevant fields (`redirect_uris`, `grant_types`, secret, …) to Ory Hydra.
Hydra is the actual OAuth2 authorization server, so a config change isn't
"live" until Hydra sees it.

### What you used to see (≤ 0.2.x)

```http
PUT /api/v1/clients/{id}
Content-Type: application/json

{ "redirect_uris": ["https://app.example/new-callback"] }

→ HTTP/1.1 200 OK
{ "message": "Client updated successfully", "client": {...} }
```

If Hydra rejected the change (network failure, schema mismatch, 5xx), the
response was **identical** — only a server log line indicated the failure.
First-time observable symptom was an `invalid_redirect_uri` error during the
next OAuth flow. This is the issue that motivated the change.

### What you see now (≥ 0.3.0) — best-effort + visibility

Every mutation includes a `sync_status` envelope:

```json
{
  "message": "Client updated successfully",
  "client": { "...": "..." },
  "sync_status": { "state": "ok" }
}
```

When Hydra rejects the change, the DB is still updated (best-effort) but
`sync_status` reports the upstream failure:

```json
{
  "message": "Client updated successfully",
  "client": { "...": "..." },
  "sync_status": {
    "state": "failed",
    "error": "hydra: 502 Bad Gateway: connection refused"
  }
}
```

Callers MUST inspect `sync_status.state`. Treat anything other than `"ok"` or
`"skipped"` as drift between Authway and Hydra; either retry the mutation or
trigger a reconciliation via `POST /api/v1/clients/sync-hydra`.

### Finding drift

`GET /api/v1/clients/engine-drift` (operator only) compares every client's
record at the authorization server with the one Authway writes for it and lists
the clients that differ, field by field. An operator's console account sees the
clients of the tenants it is a member of or has opened support access to. It
writes nothing:

```json
{
  "clients": [
    {
      "client_id": "my-app",
      "tenant_id": "6f1c…",
      "fields": [
        { "name": "token_endpoint_auth_method", "authway": "client_secret_post", "engine": "client_secret_basic" }
      ]
    },
    { "client_id": "old-app", "tenant_id": "6f1c…", "missing": true }
  ]
}
```

Every create and update writes the whole record, so the next change to a client
listed here also changes the listed fields, whatever the change asked for —
check before changing such a client, and tell its owner when the authorization
server's value is the one the application relies on. Secrets are not compared;
an absent, empty or false value counts as the same on either side. The call
answers `502` when the authorization server could not be read for every client,
so an empty list always means all were compared.

A client listed with `"deleted": true` was deleted in Authway while the
authorization server could not be reached: the server still holds it, so it
can still be issued tokens, and deleting it again finds nothing.

`POST /api/v1/clients/sync-hydra` writes every client's whole record the same
way and removes deleted clients the server still holds, so it clears every
difference listed here at once — read this list first.
A client the authorization server does not hold is counted as failed, not
created.

### Strict mode — fail loudly

For migration scripts, CI, or anything where silent drift is unacceptable,
add `?strict_sync=true`:

```http
PUT /api/v1/clients/{id}?strict_sync=true
```

When the upstream sync fails:

```http
HTTP/1.1 502 Bad Gateway
Content-Type: application/problem+json

{
  "type": "about:blank",
  "title": "Bad Gateway",
  "status": 502,
  "detail": "Upstream OAuth provider sync failed",
  "code": "upstream_sync_failed",
  "sync_status": { "state": "failed", "error": "..." },
  "hint": "Authway DB was updated but Hydra rejected the change. Retry, or omit ?strict_sync=true to accept best-effort sync (drift visible in sync_status)."
}
```

The DB write is **not rolled back** — the change is in Authway but not in
Hydra. Run the operation again after addressing the underlying issue, or
explicitly accept the drift by re-issuing without `strict_sync`.

### When to use which

| Caller                       | Recommended      |
|------------------------------|------------------|
| Admin Console UI             | best-effort + show `sync_status` warning if drift |
| Programmatic client config edits at runtime | best-effort + monitoring on `state != "ok"` |
| Migration scripts / Terraform | `strict_sync=true` |
| CI smoke tests               | `strict_sync=true` |

Endpoints affected: `PUT /clients/{id}`, `DELETE /clients/{id}`,
`POST /clients/{id}/regenerate-secret`. (`POST /clients` already returns 5xx
on Hydra failure with DB rollback — strict by construction.)

---

## Client config validation

Create/Update reject internally inconsistent client configurations with a
`400 Bad Request` problem details ([Errors](errors.md)): a stable `code`,
the offending `field`, a human `detail`, and an actionable `hint`.

```json
{
  "type": "about:blank",
  "title": "Bad Request",
  "status": 400,
  "detail": "Public clients must not be assigned a client_secret",
  "code": "public_client_with_secret",
  "field": "client_secret",
  "hint": "Either set public=false (confidential, recommended for ASP.NET / Next.js / Blazor Server / any backend), or omit client_secret and use PKCE (recommended for SPA / native / mobile)."
}
```

### Codes

| Code | Trigger | Fix |
|------|---------|-----|
| `public_client_with_secret` | `public=true` and `client_secret` non-empty | Either remove the secret (use PKCE) or set `public=false` |
| `public_client_with_client_credentials` | `public=true` and `grant_types` includes `client_credentials` | M2M clients must be confidential |
| `unsupported_grant_type` | A `grant_types` entry is not one the provider offers — `implicit`, `password` and unknown names are refused | Use `authorization_code` (with `refresh_token`), `client_credentials`, or `urn:ietf:params:oauth:grant-type:device_code` |
| `public_client_missing_allowed_origins` | `public=true` with `authorization_code`, a web redirect URI (`https://…`, or `http://` to a named host such as `localhost`) and no `allowed_origins` | Set `allowed_origins` to the SPA origin(s). A native app needs none — see below |
| `invalid_redirect_uri` | A `redirect_uris` entry is not an absolute URI, or carries a fragment | Use `https://app.example.com/callback`, `http://127.0.0.1/callback` or `com.example.app:/callback` |
| `public_client_has_no_secret` | `POST /clients/{id}/regenerate-secret` on a public client | A public client uses PKCE; register a confidential client if it can keep a secret |
| `invalid_initiate_login_uri`, `invalid_client_uri` | The address is not an absolute `https` URL, or has a fragment | Give the application's own https address |
| `invalid_backchannel_logout_uri` | `backchannel_logout_uri` is not an absolute `https` URL, has a fragment, or points at a local or private address (as written, or by what its host name resolves to) | Give the URL of an endpoint on the application's backend, e.g. `https://app.example.com/backchannel-logout` |
| `invalid_audience` | An `audience` entry is empty, longer than 255 characters, contains whitespace or is repeated | Name each API by one identifier, usually its URL |
| `invalid_client_id` | A chosen `client_id` has the form of a UUID (with or without hyphens) — the form of a user's id, which the client's own token (`sub` = `client_id`) would then read as | Choose a name such as `orders-backend`, or leave `client_id` out |
| `invalid_token_endpoint_auth_method` | `token_endpoint_auth_method` is not one of `client_secret_post`, `client_secret_basic`, `private_key_jwt`, `none`; or does not fit the kind of client (`none` for a confidential one, a secret or a key for a public one); or a `client_secret` is given to a client that authenticates with a key | Leave it out for the default, or see [below](#clients-that-hold-a-key-instead-of-a-secret-private_key_jwt) |
| `invalid_jwks` | A client that authenticates with a key gives neither or both of `jwks` and `jwks_uri`; `jwks` is not a set of 1 to 10 RSA, EC or OKP public keys, or holds a private key; or keys are given to a client that does not authenticate with one | Register the public half only: `{"keys": [{"kty": "RSA", "kid": "…", "n": "…", "e": "AQAB"}]}` |
| `invalid_jwks_uri` | `jwks_uri` is not an absolute `https` URL, has a fragment, or points at a local or private address | Give the public address the key set is served at |
| `token_endpoint_auth_method_is_fixed` | An update names a different `token_endpoint_auth_method` — other than a move between `client_secret_post` and `client_secret_basic` — or would make a client that authenticates with a key public | Register a new client and move the application to it |
| `incomplete_provider_credentials` | A provider is enabled (`google_oauth_enabled` and the like) without all of its credentials — after a change, counting what the change does not name | Give the application's own id and secret (Apple: client id, team id, key id and private key), or set the provider's `*_oauth_enabled` to `false` to use the deployment's |
| `client_has_no_secret` | `POST /clients/{id}/regenerate-secret` on a client that authenticates with a key | Update `jwks` or `jwks_uri` to change its key |

### Application-type matrix

| Stack                       | `public` | `grant_types` example | Notes |
|----------------------------|----------|----------------------|-------|
| ASP.NET Core (server-side) | `false`  | `["authorization_code", "refresh_token"]` | Register with the method the library sends — most send `client_secret_basic` |
| Next.js (auth.js)          | `false`  | `["authorization_code", "refresh_token"]` | Server-side session — confidential |
| Blazor Server              | `false`  | `["authorization_code", "refresh_token"]` | |
| Blazor WebAssembly         | `true`   | `["authorization_code"]` + PKCE | Set `allowed_origins` |
| React / Vue / Angular SPA  | `true`   | `["authorization_code"]` + PKCE | Set `allowed_origins` |
| Desktop / CLI / mobile     | `true`   | `["authorization_code"]` + PKCE | System browser; loopback or private-use scheme redirect, no `allowed_origins` — see below |
| M2M / service-to-service   | `false`  | `["client_credentials"]`         | No user, no redirect_uri |

A public client sends PKCE (`code_challenge` with `code_challenge_method=S256`)
with every authorization request, as RFC 9700 requires: without it the request
ends at the application's redirect with `error=invalid_request`, not a code.
The SDKs do this for you.

### Native apps: desktop, command line, mobile

A native app signs the user in with the system browser and receives the
authorization code in one of two ways ([RFC 8252](https://www.rfc-editor.org/rfc/rfc8252)):

- **Loopback address** — the app listens on a port the operating system picks
  when the sign-in starts. Register the redirect URI **without a port**, on the
  IP literal: `http://127.0.0.1/callback` (and `http://[::1]/callback` for
  IPv6). An authorization request whose `redirect_uri` differs from the
  registered one only in its port is accepted, so
  `http://127.0.0.1:51234/callback` works without registering any port. The
  path must match exactly. `http://localhost/…` does not get this treatment —
  use the IP literal.
- **Private-use URI scheme** — `com.example.app:/oauth2redirect`, registered
  with the operating system by the app.

```json
{
  "name": "Example Desktop",
  "public": true,
  "redirect_uris": ["http://127.0.0.1/callback", "http://[::1]/callback"],
  "grant_types": ["authorization_code", "refresh_token"],
  "scopes": ["openid", "profile", "email"]
}
```

No `allowed_origins` is needed: the token request comes from the app, not from
a page in a browser, so there is no origin to allow. Use PKCE (`S256`) on every
request; a public client has no secret.

### Applications that keep their own session: `backchannel_logout_uri`

An application with a server-side session registers where it wants to be told
that the user's session at the provider has ended:

```json
{ "backchannel_logout_uri": "https://app.example.com/backchannel-logout" }
```

The provider POSTs a logout token there whenever a session of a user signed in
to the application ends. On update, an empty string clears it; leaving the
field out keeps it.

The call is made from inside the deployment, so the address has to be one the
deployment may call on a client's say-so: **`https`, at a public address**.
`localhost`, loopback, private, shared and link-local addresses are refused —
written as such or behind a host name, which is looked up when the client is
saved — and so is plain `http`, which would carry the logout token in the
clear. A deployment whose applications run on its own network, or a developer
with a receiver on their machine, sets `AUTHWAY_ALLOW_PRIVATE_TARGETS=true`;
link-local addresses (cloud metadata endpoints among them) stay refused even
then. What the application does with the token is in
[FEATURES.md](../FEATURES.md#telling-other-applications-about-a-logout).

### Sending people on to the application: `initiate_login_uri`, `client_uri`

A person who accepts an emailed invitation arrives outside any sign-in the
application started. Register where the application starts a sign-in when a
third party asks it to (OpenID Connect Core 1.0 section 4), and its home page:

```json
{ "initiate_login_uri": "https://app.example.com/login", "client_uri": "https://app.example.com/" }
```

Then name the application on the invitation — `POST /api/v1/invitations`
with `"client_id": "<the application's client_id>"`, one of the tenant's
clients (another is `400 unknown_client`). Once the person has accepted it,
the login UI sends them to `initiate_login_uri` with `iss` (the issuer) and
`login_hint` (their address); the application starts an authorization request
there, and the session the acceptance opened usually signs them in without a
form. Without `initiate_login_uri` they go to `client_uri`; without either,
they are told to sign in from the application.

An invitation that names no application goes to the tenant's **only** live,
enabled client that has an `https` `initiate_login_uri` or `client_uri` (the
Account and Console clients Authway keeps itself do not count) — the lookup
`GET /api/v1/invitations/token/{token}` returns it as `invitation.client`.
With none, or more than one, Authway does not guess which application is meant:
registering a second one takes the destination away again, so an invitation
that must always lead somewhere should name its `client_id`. The sender's
`message` is shown on the screen after accepting, as plain text.

The email names who invites when the call says so: send `"inviter_id": "<id>"`,
the id of an active account of the tenant, on `POST /api/v1/invitations` with the
administration key or a service credential. Authway writes the account's own name
(its address when it has none), never a name the caller sends, so nobody is
invited in the name of someone who is not there. Without it the email names
nobody ("You are invited to the Acme workspace."). An id that is not an active
account of the tenant is `400 invalid_request` (`field: inviter_id`), and so is
any `inviter_id` from a signed-in person, who is the inviter.

The invitation email is written in the language **you** name: send
`"locale": "ko"` (or `"en"`; a regional form such as `ko-KR` reads as its
language) on `POST /api/v1/invitations`, and on
`POST /api/v1/invitations/{id}/resend` when the new email should be in a
particular language. Authway does not know the language of the person invited;
you do. Without `locale` the email follows the request's `Accept-Language` —
which a server calling the administration API sends none of, so it is English.
A language Authway has no email in is `400 invalid_request` (`field: locale`),
never answered in another language. The language is not stored: a resend that
names none follows `Accept-Language` again.

### The login screen on the application's own domain: `login_domain`

A tenant can show an application's sign-in, consent and sign-out screens on a host of its
own, such as `login.example.com`, instead of the deployment's.

1. Register the host for the tenant:

   ```http
   POST /api/v1/tenants/{tenant_id}/login-domains
   { "host": "login.example.com" }
   ```

   The answer names a TXT record to publish: `record_name`
   (`_authway-challenge.login.example.com`) holding `record_value`.
2. Publish the record, then ask for it to be read:
   `POST /api/v1/tenants/{tenant_id}/login-domains/login.example.com/verify`
   answers `200` with `proved: true`, or `409 not_proved` while the record is
   not there yet.
3. Serve the login UI at the host — the deployment's own static site with the
   host pointed at it, or your own copy of the build; it calls the API at its
   absolute address either way.
4. Name the host on the client: `PUT /api/v1/clients/{id}` with
   `{ "login_domain": "login.example.com" }`. A host the tenant has not
   registered is `400 login_domain_not_registered`.

From then on the client's sign-in and consent screens, and the sign-out it asks
for, open at `https://login.example.com`. That page may call the login, consent
and logout flow routes without cookies. Passkeys there are the host's own: a
sign-in accepted there may answer `next: passkey_offer` to make one (see
`PasskeyOffer` in the contract), and only those sign in there. A sign-out that names no client,
device codes and pages opened from mail stay on the deployment's screen. A proved host is read again at most
once a day; when its record is gone (or cannot be read for four days), flows go
back to the deployment's screen. Registering a host claims nothing; it belongs
to the tenant that proves it, and proving one while another tenant's record is
still published is `409 host_taken`. IP addresses, single-label
names and the deployment's own hosts are `400 invalid_host`. Deleting a host
(`DELETE …/login-domains/{host}`) clears it from the clients that named it.

### Accepting an invitation with Google

When the invitation's application (the one it names, else the tenant's only
client) allows Google sign-in and has credentials for it, the accept screen
offers **Continue with Google** next to the password form;
`invitation.sign_in_with` of the lookup lists it. The invitation is accepted
only for a Google account that has verified exactly the address it was sent to.
Any other account changes nothing: no account is created or linked and the
invitation stays pending, and the screen says why (`address_mismatch`,
`linked_to_another`, `account_suspended`, …). A suspended account for the
invited address is refused before anything is linked to it.
What the screen shows afterwards is read with
`GET /api/v1/invitations/receipts/{id}` — it lasts ten minutes, since the
accepted invitation can no longer be read by its token. Both are absolute `https`
URLs; an empty string clears one. `client_uri` is also where the
[account screen](account.md#the-account-screen) links back to. In the admin
console they are the application's **Home Page** and **Sign-In Start URL**,
and the invite dialog has an **Application** choice.

### Clients whose tokens go to an API: `audience`

When an application calls an API of yours with the user's access token, the
API has to know the token was issued **for it** — otherwise it accepts the
token of every other application of the same issuer. Name the API on the
client:

```json
{
  "name": "Orders app",
  "public": true,
  "redirect_uris": ["https://orders.example.com/callback"],
  "allowed_origins": ["https://orders.example.com"],
  "grant_types": ["authorization_code", "refresh_token"],
  "scopes": ["openid", "profile", "email"],
  "access_token_strategy": "jwt",
  "audience": ["https://orders-api.example.com"]
}
```

- `audience` is a list of identifiers, each the name an API knows itself by —
  by convention its URL. Authway does not call it.
- The client's access tokens carry them as the `aud` claim, with no change to
  the application's authorization request. A request that names some of them
  (`audience` parameter) gets those only; one it is not registered for is
  never granted.
- The API checks that `aud` contains its own identifier. Every JWT library has
  this as its *audience* setting.
- A client registered for none gets tokens with an empty `aud`, which an API
  that checks its audience refuses.
- `PUT /api/v1/clients/{id}` with `"audience": []` clears it; leaving the field
  out keeps it.

The same holds for a machine-to-machine client (`client_credentials`): its
token is for the resource servers it is registered for, or the ones among them
its token request names (`audience` parameter). That token is about the client,
not a user — `sub` is its `client_id`, and it carries the client's `tenant_id`
(see [the resource server's side](../BACKEND_INTEGRATION.md#a-clients-own-token)).

### Clients that hold a key instead of a secret: `private_key_jwt`

A confidential client is given a secret, and sends it to the token endpoint.
A client that can keep a key need not share anything secret with the
provider: it registers the public half and proves who it is by signing a
short-lived assertion with the private half (RFC 7523). Nothing that would
let someone act as the client is stored by the provider, and the key never
leaves where the client runs.

```json
{
  "name": "Orders gateway",
  "public": false,
  "grant_types": ["client_credentials"],
  "token_endpoint_auth_method": "private_key_jwt",
  "jwks": { "keys": [ { "kty": "RSA", "kid": "2026-10", "use": "sig", "n": "…", "e": "AQAB" } ] }
}
```

- Give `jwks` (the key set itself) or `jwks_uri` (a public https address the
  provider fetches it from), not both. The answer carries no `client_secret`.
- At the token endpoint the client sends, in place of a secret,
  `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer`
  and `client_assertion=<JWT>`. The JWT has `iss` and `sub` equal to the
  `client_id`, `aud` equal to the token endpoint's URL, a `jti` used once and
  an `exp` a few minutes ahead, and names its key in the `kid` header.
- **The algorithm.** The provider checks a client's assertions with one
  algorithm, `token_endpoint_auth_signing_alg` (RS256, RS384, RS512, PS256,
  PS384, PS512, ES256, ES384, ES512). Left out, it is taken from the keys:
  their `alg` when they name one, else RS256 for an RSA key and ES256, ES384
  or ES512 for a P-256, P-384 or P-521 key — so the keys of one client sign
  with one algorithm. With `jwks_uri` it is RS256 unless named, and the keys
  served there carry `"use": "sig"`. Ed25519 keys are not taken.
- **Changing the key:** `PUT /clients/{id}` with a new `jwks` (or
  `jwks_uri`) replaces the set. To change keys without a gap, register the
  new key alongside the old one, move the client to it, then remove the old
  one. An assertion signed with a key no longer registered is refused. The
  algorithm is taken from the new keys again unless
  `token_endpoint_auth_signing_alg` is given beside them (or alone, checked
  against the keys the client has).
- How a client authenticates is decided when it is registered. To move an
  application from a secret to a key, register a new client.
- The method is offered where the provider's discovery document lists
  `private_key_jwt` under `token_endpoint_auth_methods_supported`.
- `POST /api/v1/oauth2/introspect` authenticates its caller with a client
  secret: a client that holds a key cannot call it.

## Turning a client off: `active`

`PUT /api/v1/clients/{id}` with `"active": false` stops a client being used
without deleting it:

- No one signs in to it. A new authorization request is answered with
  `error=unauthorized_client` at the application's redirect URI; a sign-in
  already under way is ended the same way at its login or consent step.
- It gets no token by any grant — authorization code, refresh, client
  credentials or device code. (It is registered with the authorization server
  with no grants while it is off.)
- The tokens it holds end: its access tokens are no longer active (Authway's
  introspection answers them `{"active": false}`), and what its users granted
  it is revoked, which ends their refresh tokens. A resource server that
  verifies a JWT access token itself keeps accepting it until it expires.

`"active": true` turns it on again. Users sign in to it as before; the
sessions it had stay ended.

Turning a tenant off (`PUT /api/v1/tenants/{id}` with `"active": false`)
does the same to every client of the tenant; turned on again, each client is
as its own `active` says.
