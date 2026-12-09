# Which resource server a token is for

**Question:** how does an application name the API an access token is for, and
what keeps a token from naming an API the application was not registered for?
**Level:** L3 · **Baseline:** `59b898b` (`apps/central/api/internal/handler`) ·
**Source:** this page; behavior is pinned by the conformance scenarios for
resource indicators, and the contract is `packages/contract/openapi.yaml`

An access token's `aud` names the resource servers (APIs) it is for. A client's
registration lists the resource servers its tokens may be for (`audience`); a
token never names one outside that list. An application names the ones it wants
with `resource` (RFC 8707 resource indicators), which MCP clients and other
standard OAuth 2.0 clients send, or with Authway's `audience` parameter.

```mermaid
flowchart LR
  app(["Application"]):::actor
  reg[("Client registration<br/>audience: the closed list")]:::store
  authz["Authorization request<br/>resource / audience"]:::part
  grant["Grant<br/>the resource servers named,<br/>or all registered when none"]:::part
  token["Token request<br/>code · refresh"]:::part
  at["Access token<br/>aud = the grant's"]:::part

  app --> authz
  authz -- "each value in the list?<br/>no → invalid_target" --> reg
  authz --> grant
  app --> token
  token -- "resource names exactly<br/>the grant's? no → invalid_target" --> grant
  token --> at

  classDef actor fill:#fff,stroke:#555
  classDef part fill:#efe,stroke:#575
  classDef store fill:#ffe,stroke:#775
```

## What holds

- **The registration is the closed list.** Every value an application names —
  with `resource` or `audience`, at any step — is one of the client's registered
  audiences, compared as an exact string: `https://api.example` and
  `https://api.example/` are different resource servers. To be named with
  `resource`, a registered audience is an absolute URI (a URN is one) without
  a fragment.
- **Refused, not ignored.** A `resource` value that is not an absolute URI, has a
  fragment or is not registered is answered with `invalid_target`. At the
  authorization request the application receives it at its redirect URI before
  the person is asked to sign in (and, should a sign-in reach the consent step
  without that check, there); at the token endpoint it is the error of the
  token response. (An unregistered `audience` keeps its own answer,
  `invalid_request`.)
- **The grant fixes the audience.** An authorization request that names resource
  servers gets a grant for exactly those (`resource` and `audience` together name
  the union); one that names none gets all the registered ones, as before. Every
  access token of that grant — from the code and from each refresh — has that
  `aud`.
- **The token endpoint does not narrow.** A token request that sends `resource`
  names exactly the grant's resource servers (order and repeats aside); otherwise
  it is refused with `invalid_target` and no token is handed over. A public
  client's refresh token is checked before it is spent and stays usable; a
  client with credentials is judged by what is issued, so that the endpoint
  never tells whoever holds a refresh token, before the client is
  authenticated, whether it is live or what it is for. A token for fewer
  resource servers is asked for at the authorization request. The same holds
  for a device code. This is
  what an MCP client does: it sends the same `resource` at the authorization
  request, the code exchange and every refresh.
- **A client's own token** (client credentials) names resource servers with
  `resource` as it does with `audience`: the token is for those, each registered.
- **Grants that act for someone else do not take `resource`.** A token exchange
  and an approval grant are for the client's own registration; a `resource` sent
  with them is refused with `invalid_target` rather than passed over.

## Why this shape

- **Exact string comparison** is what RFC 8707 asks of a resource indicator and
  what a resource server compares `aud` against; normalizing URIs on one side
  only would let a token through that the API then refuses.
- **No narrowing at the token endpoint**: the authorization server fixes a
  grant's audience when the person consents. Issuing a token for other resource
  servers than the request names, or answering as if the value were honored, is
  what "refused, not ignored" rules out; refusing leaves the application a
  standard way forward (a new authorization request).
- **The registration stays closed** because a resource indicator is chosen by
  the application: the list is what the tenant's administrator agreed the
  application's tokens may reach. Refusing an unknown value instead of dropping
  it is the constitution's «refuse; don't guess» (principle 7), and reading the
  standard parameter is «standards before inventions» (principle 1).
