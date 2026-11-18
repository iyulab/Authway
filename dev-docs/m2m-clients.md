# Machine-to-machine clients

**Question:** how does a tenant's own backend give its services and partners
credentials for the tenant's own APIs, and what keeps those credentials from
reaching further than the tenant allowed?
**Level:** L3 · **Baseline:** `d4c010c` (`apps/central/api/pkg/m2m`) · **Source:** this
page; behavior is pinned by the conformance scenarios for the machine-to-machine
policy and clients, and the contract is `packages/contract/openapi.yaml`

A machine-to-machine client is a `client_credentials` client the tenant's service
credential issues for the tenant's APIs. It is not an application's client (a
person edits it, a console lists it) and not a service client (a credential for
Authway's own administration API): it has its own rows and its own routes.

```mermaid
flowchart LR
  admin(["Administrator"]):::actor
  svc["Tenant's service credential<br/>(admin.m2m-clients:write)"]:::consumer
  policy[("m2m policy<br/>audience → scopes<br/>max clients · max life")]:::store
  api["Authway API"]:::part
  hydra["Authorization server<br/>(client store, tokens)"]:::part
  client(["Machine client"]):::actor
  resource["Tenant's own API<br/>(resource server)"]:::consumer

  admin -- "PUT m2m-policy" --> api
  api --> policy
  svc -- "POST /m2m-clients" --> api
  api -- "checks the request<br/>against the policy" --> policy
  api -- "registers client_credentials<br/>client" --> hydra
  client -- "client_credentials" --> api
  api -- "token hook adds tenant_id<br/>and metadata → ext" --> hydra
  hydra -- "opaque access token" --> client
  client -- "token" --> resource
  resource -- "introspect" --> api

  classDef actor fill:#fff,stroke:#555
  classDef consumer fill:#eef,stroke:#557
  classDef part fill:#efe,stroke:#575
  classDef store fill:#ffe,stroke:#775
```

## What holds

- **Closed until registered.** A tenant issues nothing until an administrator
  registers the APIs (audiences) it may issue for, each with the scopes allowed
  on it. Only an administrator writes the registration; the credential it limits
  never reads or changes it.
- **A request stays inside the registration.** Each audience named is registered;
  each scope asked for is allowed by **every** audience named. A token carries one
  list of scopes and all its audiences, so a scope one API allows must not ride on
  a token that is also for another — a union rule would leave that hole open.
- **The tenant is the boundary.** A credential acts in its own tenant; a client of
  another tenant is answered as one that does not exist. The same audience may be
  registered by several tenants, because every token carries `tenant_id` and the
  API that receives it tells them apart by it.
- **Counted and ended.** The tenant holds at most its limit (its own, or the
  server's default) and the count and the insert are one step, so concurrent
  requests cannot both take the last place. A client ends at its `expires_at`,
  which is the tenant's longest lifetime when it has one and the request names
  none.
- **Metadata is the issuer's to carry, not the holder's to choose.** It is fixed
  at issue, flat, small, and cannot name a claim the token's issuer sets; it reaches
  the token under `ext` through the token hook.
- **Revocation is at once, and so is narrowing.** Revoking records it first and
  deletes the authorization server's copy after; the hook refuses a client that
  is revoked, ended, or no longer covered by the registration, and introspection
  answers `active: false` for the tokens such a client already holds. The
  authorization server also drops a deleted client's tokens (measured), so the
  second check matters for ended clients, narrowed registrations and an
  authorization server that could not be reached at revoke.
- **Opaque tokens.** A machine client's token is opaque and checked by
  introspection; a resource server that wants offline verification asks for it
  as a separate decision, with the longer revocation delay it brings.

## Where it lives

| Part | Where |
|---|---|
| Registration and limits | `pkg/m2m` — `Service` (`GET`/`PUT /api/v1/tenants/{id}/m2m-policy`) over `tenant_m2m_resources` and `tenant_m2m_policy` |
| Issued clients | `pkg/m2m` — `Issuer` (`/api/v1/m2m-clients`) over `m2m_clients`, registered with the authorization server as `client_credentials` clients |
| What a token carries | the token hook (`internal/handler/token_endpoint.go`): `tenant_id` and the client's metadata |
| Whether a held token is good | the introspection endpoint (`internal/handler/introspection.go`), which answers for a tenant's machine clients as for its applications' |
| The scope that grants it | `admin.m2m-clients:write` among a service credential's scopes (`pkg/serviceclient`) |
| Not deleting a tenant under it | `pkg/tenant` — a tenant with a client that is not revoked is refused (`tenant_has_m2m_clients`) |

The .NET server offers neither the registration nor the clients: it has no
tenants and no service credentials, and `capabilities.m2m_clients` is absent
there, which conformance reads as not offered.
