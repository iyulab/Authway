# Machine-to-machine clients

A **machine-to-machine client** is a `client_credentials` OAuth2 client that a
tenant's own backend issues for its own APIs: a workspace's API key, an agent's
access, a partner integration. The backend asks Authway for a `client_id` and
`client_secret`; whoever holds them gets tokens for the API the client was
issued for, in the standard way, and the API checks them as it checks any token.
Authway keeps the issuing, the secret, the lifetime and the revocation, so the
backend does not build an API-key table of its own.

This is not a [service client](service-clients.md). A service client is a
credential for calling Authway's **administration API**. A machine-to-machine
client is a credential for calling **your API**. A service client with the scope
`admin.m2m-clients:write` is what issues them.

Offered when `capabilities.m2m_clients` is `true`.

## What the tenant allows

A tenant issues nothing until an administrator registers what it may issue. The
registration is one document, set with the admin API key (or a console account)
and never with a service client:

```http
PUT /api/v1/tenants/{tenant_id}/m2m-policy
Authorization: Bearer <AUTHWAY_ADMIN_API_KEY or a console account's token>
Content-Type: application/json

{
  "resources": [
    { "audience": "https://api.example.com/law",    "scopes": ["law.read", "law.write"] },
    { "audience": "https://api.example.com/models", "scopes": ["models.use"] }
  ],
  "max_clients": 500,
  "max_lifetime_seconds": 31536000
}
```

- `resources` are the APIs (audiences) the tenant may issue for, with the scopes
  allowed on each. An audience is 1 to 255 characters without whitespace and is
  registered once per tenant; a scope is 1 to 255 printable characters without a
  space, a double quote or a backslash. At most 100 APIs, 50 scopes each.
- `max_clients` is how many clients the tenant may hold at once. `null` is the
  server's default (`AUTHWAY_LIMITS_M2M_CLIENTS_PER_TENANT`, 1000).
- `max_lifetime_seconds` is the longest a client may live. `null` is no limit.

`PUT` replaces the whole document: an API left out stops being allowed, and a
limit left `null` goes back to its default. `GET` on the same path reads it; a
tenant that registered nothing answers an empty `resources` and two `null`s.

Two tenants may register the same audience. The tokens carry `tenant_id`, and
the API that receives one tells the tenants apart by it.

## Issuing a client

```http
POST /api/v1/m2m-clients
Authorization: Bearer <service credential's access token>
Content-Type: application/json

{
  "name": "workspace 42",
  "audience": ["https://api.example.com/law"],
  "scopes": ["law.read"],
  "metadata": { "workspace_id": "w-42", "layer": 2 },
  "expires_in": 7776000
}
```

The credential acts in its own tenant. An administrator calls the same routes
and names the tenant with the `X-Tenant-ID` header. Response (`201 Created`):

```json
{
  "client": {
    "id": "5b0f…", "client_id": "authway_m2m_…", "name": "workspace 42",
    "audience": ["https://api.example.com/law"], "scopes": ["law.read"],
    "metadata": { "workspace_id": "w-42", "layer": 2 },
    "issued_by": "9c1e…", "expires_at": "2027-02-16T00:00:00Z",
    "revoked_at": null, "created_at": "2026-11-18T00:00:00Z"
  },
  "credentials": { "client_id": "authway_m2m_…", "client_secret": "…" }
}
```

`client_secret` is in this answer only. Authway keeps no copy, and there is no
way to read it again.

**The rules a request is held to**

- Every audience must be one the tenant registered.
- Every scope must be allowed by **every** audience the request names. A token
  carries one list of scopes and all of its audiences, so a scope one API allows
  must not ride on a token that is also for another. Name one audience and the
  rule is "the scopes that API allows".
- `metadata` is a flat object of strings (256 characters at most), numbers and
  booleans, up to 16 keys and 2 KiB as JSON. A key is 1 to 64 of `a-z 0-9 . _ -`
  and is not a name the token's issuer sets (`sub`, `aud`, `scope`, `tenant_id`,
  `email`, `ext`, …, or anything starting with `_`). It is fixed once the client
  exists.
- `expires_in` is the client's life in seconds, at least 60 and at most the
  tenant's `max_lifetime_seconds`. When the tenant has a limit and the request
  names none, the client lives for the limit.
- One service credential may ask for 60 clients an hour (`AUTHWAY_LIMITS_M2M_ISSUE_PER_HOUR`; an administrator, by network address);
  past it the answer is `429 too_many_requests`.
- The tenant may hold `max_clients` at once (a revoked or ended client does not
  count). Past it the answer is `409` with the code `m2m_client_limit`.

A request outside the registration is `403` with the code `not_allowed`; a
malformed one is `400`. A credential without the scope is `403
insufficient_scope`.

## Getting a token

The client uses the standard `client_credentials` grant at the token endpoint
that discovery names, sending its secret the way it was issued for —
`token_endpoint_auth_method` in the issue request: in the body
(`client_secret_post`, the default) or as HTTP Basic credentials
(`client_secret_basic`, each half form-urlencoded); the other way is refused.
In the body:

```http
POST {token_endpoint}
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials&client_id=authway_m2m_…&client_secret=…
```

A request that names no `audience` gets the client's, and one that names no
`scope` gets the scopes the client was issued with. The access token is for those
audiences, carries `tenant_id`, and carries the client's `metadata` under `ext`.
Read the endpoint from discovery: `/oauth2/token` put behind the issuer is not
always the same endpoint, and where it is not, a request that names no
`audience` is refused there with `403`.
It is **opaque**: the API receiving it asks whether it is good (below). Tokens
live for the authorization server's access-token lifetime, one hour by default.

## Checking a token

The API that receives a token introspects it (RFC 7662,
`POST /api/v1/oauth2/introspect`), authenticating as a confidential client of
the same tenant. An active answer carries `sub` (the machine client's
`client_id`), `aud`, `scope`, `tenant_id` and `ext`. Whether the audience is the
API's own and whether the scope covers the operation are the API's to check.

## Listing and revoking

```http
GET    /api/v1/m2m-clients?limit=20&offset=0
GET    /api/v1/m2m-clients/{id}
DELETE /api/v1/m2m-clients/{id}
```

Lists are newest first and include revoked and ended clients. A client of another
tenant answers `404`, as one that does not exist. `DELETE` answers `204`, and
again `204` for a client already revoked.

**What revoking does.** The client gets no new token from that moment, and a
token it already holds is answered `active: false` at its next introspection. The
same happens to a client whose life has ended, and to a client the tenant's
registration no longer covers — remove an audience from the policy, or a scope
from it, and the clients issued for it stop at their next token and their next
introspection. Turning the tenant off stops all of its clients the same way, and
issues none (`403 not_allowed`) until it is on again. A tenant is not deleted while it holds a client that is not
revoked (`409 tenant_has_m2m_clients`).

**Replacing a secret.** Issue a new client and revoke the old one once its
holders have moved over. A client's secret and metadata do not change.

## Errors

| Status | Code | Meaning |
|---|---|---|
| 400 | `invalid_request` | The request is malformed: a name, audience, scope, metadata or `expires_in` the rules above refuse |
| 403 | `not_allowed` | The request asks for what the tenant did not register, or a longer life than it allows |
| 403 | `insufficient_scope` | The service credential lacks `admin.m2m-clients:write` |
| 404 | `not_found` | The client, or the tenant, does not exist for this caller |
| 409 | `m2m_client_limit` | The tenant already holds the most it may |
| 409 | `tenant_has_m2m_clients` | Deleting a tenant that still holds clients that are not revoked |
