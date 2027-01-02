# Service Clients

A **service client** is a tenant-scoped, revocable machine-to-machine (M2M)
credential that lets a consumer application's backend call a limited part of
the admin API for its own tenant — without holding the long-lived
`AUTHWAY_ADMIN_API_KEY` or a console account.

Under the hood a service client is a Hydra `client_credentials` OAuth2Client
paired with an Authway-side row that records which tenant it belongs to and
which scopes it was granted. Hydra is the credential store (`client_id` /
`client_secret`); Authway only tracks the tenant + scope mapping and whether
the credential has been revoked.

A service client can be granted these scopes, each authorizing one set of
endpoints, always for the credential's own tenant. A call that names another
tenant (`X-Tenant-ID`, the `tenant_id` query) is answered as for one that does
not exist (`404 not_found`); a call that names none acts in the credential's
tenant.

| Scope | What it allows |
|---|---|
| `admin.clients:write` | Creating OAuth clients in its tenant via `POST /api/v1/clients`, with a reduced set of fields (section 3). |
| `admin.claims:write` | Reading and writing the claims stored for its tenant's users via `GET` and `PATCH /api/v1/users/{id}/claims` — see [claims.md](claims.md). A user of another tenant answers `404`. |
| `admin.terms:write` | Publishing and retiring the documents its tenant's users accept at sign-in, and reading what a user accepted: `GET /api/v1/tenants/{id}/terms`, `PUT`/`DELETE /api/v1/tenants/{id}/terms/{kind}`, `GET /api/v1/users/{id}/terms-acceptances`. Another tenant, or a user of one, answers `404`. |
| `admin.users:read` | Listing its tenant's users (`GET /api/v1/users`), reading one (`GET /api/v1/users/{id}`) and finding them by email address, compared without regard to case: `POST /api/v1/users/search` with `{"email": "…"}` — in the body, so the address stays out of URLs and their logs. What a product's own support console needs to answer its users. |
| `admin.users:write` | Changing its tenant's users with `PUT /api/v1/users/{id}`: suspending (`{"active": false}` — the account's sessions end and signing in is refused) and reactivating them, their name and picture. Also ending their sessions without suspending them: `DELETE /api/v1/users/{id}/sessions`. Deleting an account stays with the admin API. |
| `admin.audit:read` | Reading its tenant's audit log: `GET /api/v1/audit/logs` (and `/{id}`; `user_id` narrows it to what an account did and what happened to it), `/audit/users/{userId}/activity`, `/audit/security`, `/audit/summary`, `/audit/actions`. It tells the email addresses of the accounts in it (`actor_email`, `resource_email`), without `admin.users:read`. Purging it stays with the admin API. |
| `admin.m2m-clients:write` | Issuing, listing and revoking machine-to-machine clients for its tenant's own APIs — the credentials that call the tenant's own services, not Authway: `POST`, `GET` and `DELETE` on `/api/v1/m2m-clients`. Only within what an administrator registered for the tenant; see [m2m-clients.md](m2m-clients.md). |
| `admin.invitations:write` | Inviting people into its tenant — what an application that admits its own users needs, without the administration key in its runtime: `POST /api/v1/invitations` (a `client_id` may name only one of the tenant's own applications, otherwise `400 unknown_client`), and `GET`, `DELETE` and `POST …/resend` on `/api/v1/invitations` and `/api/v1/invitations/{id}`. The invitation names no inviter unless `inviter_id` says which account of the tenant invites; creating, resending and revoking are recorded in the audit log (`invitation.created`, `invitation.resent`, `invitation.revoked`) with the credential as actor. One credential may send or resend 100 invitations an hour (`AUTHWAY_LIMITS_INVITATIONS_PER_HOUR`), then `429`. Also reading and answering [sign-up requests](../FEATURES.md#approving-who-signs-up) (`/api/v1/signup-requests`); an approval counts as an invitation |
| `admin.groups:read` | Reading its tenant's groups, the ids of who is in them, and the groups an account is in — see [groups.md](groups.md). |
| `admin.groups:write` | Creating, renaming and deleting its tenant's groups, and adding and removing their members. `admin.users:write` does not reach groups, nor the reverse. Adding someone to a group that carries a role of an application takes `admin.role-assignments:write` as well. |
| `admin.applications:read` | Reading its tenant's applications, their roles, and who has them: see [application-roles.md](application-roles.md). |
| `admin.applications:write` | Creating, changing and deleting its tenant's applications, saying which clients are theirs, and declaring their roles. As strong as giving roles. |
| `admin.role-assignments:write` | Giving the roles of its tenant's applications to people and groups, and taking them away. |

### Holding a credential to one application

Send `"application_id": "<id>"` when the credential is made, and its scopes about
applications and roles reach that application alone. An application that lets its
own administrators change who has which role should use one:

- other applications are not there for it (`404 not_found`), and lists leave them out;
- it gives and takes only this application's roles;
- with `admin.groups:write`, it adds people to a group only when every role the
  group carries is this application's (`403 group_carries_roles`).

The other scopes stay as wide as they are. `admin.groups:write` still creates,
renames and deletes any group of the tenant; `admin.audit:read` shows the role
changes of every application; and `admin.users:write` can issue a [sign-in
ticket](login-flows.md) for any application of the tenant. Leave out what the
application does not need. `application_id` needs
`admin.role-assignments:write` or `admin.applications:read`, and is refused beside
`admin.applications:write`. It is not changed later; make another credential and
revoke this one. When the application is deleted, the credential reaches none.

A version of Authway from before this knows nothing of `application_id`: there the
credential reaches every application. Revoke such credentials before going back to one.

A credential an owner approved for an [agent](agent-access.md) is a service client
as well, of `kind` `agent`: it has an end (`expires_at`), and none of these scopes.

The scopes that count are the ones granted when the service client was
provisioned (section 1). A valid credential calling an endpoint whose scope
it was not granted is answered `403` with code `insufficient_scope`.

---

## 1. Provisioning a service client

```http
POST /api/v1/tenants/{tenant_id}/service-clients
Authorization: Bearer <AUTHWAY_ADMIN_API_KEY or a console account's token>
Content-Type: application/json

{
  "name": "my-app-provisioner",
  "scopes": ["admin.clients:write"]
}
```

This endpoint is **admin-only** — it mints a new M2M credential, so it
requires the same authentication as other tenant management routes (the
admin API key or a console account's token), never a service client's own
credential.

Response (`201 Created`):

```json
{
  "message": "Service client created successfully",
  "service_client": {
    "id": "b6e2b6b0-....",
    "tenant_id": "1c2b3a4d-....",
    "hydra_client_id": "authway_svc_....",
    "name": "my-app-provisioner",
    "granted_scopes": ["admin.clients:write"],
    "revoked_at": null,
    "created_at": "2026-08-21T00:00:00Z"
  },
  "credentials": {
    "client_id": "authway_svc_....",
    "client_secret": "..."
  }
}
```

`credentials.client_secret` is shown **exactly once**, in this response. It
is generated with `crypto/rand`, handed to Hydra at registration time, and
never stored by Authway — there is no "reveal secret" endpoint and no
recovery path. If it is lost, revoke the service client (below) and
provision a new one.

---

## 2. Getting an access token

Use the standard OAuth2 `client_credentials` grant at the token endpoint that
discovery names (`token_endpoint` in
`{issuer}/.well-known/openid-configuration`):

```http
POST {token_endpoint}
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials
&client_id=authway_svc_....
&client_secret=...
&scope=admin.clients:write
```

`token_endpoint` is the Authway API's `/oauth2/token` (`http://localhost:8080/oauth2/token`
in local setups), which passes the grant on to the authorization server. Read
it from discovery rather than writing it down. The service client was
registered in Hydra with `token_endpoint_auth_method: client_secret_post`
(provisioning step 1), so `client_id`/`client_secret` go in the form body as
shown above — not as an HTTP Basic `Authorization` header. Hydra returns a
standard token response; the `access_token` is the bearer token used in the
next step.

---

## 3. Using the token to create a client

```http
POST /api/v1/clients
Authorization: Bearer <access_token>
Content-Type: application/json

{
  "name": "my-app",
  "public": false,
  "redirect_uris": ["https://my-app.example/callback"],
  "grant_types": ["authorization_code", "refresh_token"],
  "scopes": ["openid", "profile", "email"],
  "allowed_origins": []
}
```

Authway detects that the bearer token belongs to a service client (via Hydra
token introspection) and routes the request through a reduced code path.
Compared to an admin-authenticated `POST /clients`, this path:

- Accepts **exactly seven** body fields: `name`, `public`, `redirect_uris`,
  `grant_types`, `scopes`, `allowed_origins` and `backchannel_logout_uri`
  (where the application's backend is told of a logout — a public `https`
  address, by the same rule as for an administrator). Every other admin-only field
  (Google/GitHub/Microsoft/Apple provider secrets, MFA settings, logout
  redirect policy, a caller-supplied `client_id`/`client_secret`, …) is
  unavailable on this path — even if included in the body, it is ignored.
- Restricts `grant_types` to `authorization_code`, `refresh_token` and
  `urn:ietf:params:oauth:grant-type:device_code`. `client_credentials` and
  `implicit` are rejected — a service client must never be able to mint
  another M2M credential.
- Ignores any `tenant_id` in the body. The new client is always created in
  the tenant the service client was provisioned for (from step 1), regardless
  of what the request body says.

The response shape matches a normal client-creation response (`client` +
`credentials`, with the new client's own one-time secret).

Authentication for this route is layered cheap-to-expensive: it first tries
the admin API key, then a console account's token, and only if both miss does
it fall back to Hydra token introspection for a service client credential —
so admin callers pay no extra cost. A token that fails all three, or whose
service client has been revoked, or whose granted scopes don't include
`admin.clients:write`, is rejected with `401` and code `unauthorized` (or
`403` and code `insufficient_scope` for a valid-but-under-scoped credential).

---

## 4. Revoking a service client

```http
DELETE /api/v1/tenants/{tenant_id}/service-clients/{service_client_id}
Authorization: Bearer <AUTHWAY_ADMIN_API_KEY or a console account's token>
```

Admin-only, for the same reason as provisioning. Revocation is immediate:

- The service client's Authway-side record is marked revoked. Every
  subsequent request authenticated with that credential — including one
  using an access token minted before the revoke — is rejected on its very
  next request, because the auth path checks revocation status on every
  introspection rather than trusting Hydra token validity alone.
- The underlying Hydra OAuth2Client is deleted (best-effort — if the Hydra
  call itself fails, the Authway-side revocation above still blocks the
  credential; a warning is logged so the orphaned Hydra client can be
  cleaned up separately). Once deleted, Hydra can no longer mint any new
  access token for that `client_id` at all.

Response (`200 OK`):

```json
{ "message": "Service client revoked successfully" }
```
