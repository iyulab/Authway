# Clients that bring their own registration

**Question:** how does an OAuth client that was never registered — an MCP client
on someone's machine, say — sign people in to a tenant, and what keeps that from
being an open door?
**Level:** L3 · **Baseline:** `1f97ca1` (`apps/central/api/internal/handler`) ·
**Source:** this page; behavior is pinned by the conformance scenarios for client
ID metadata documents, and the contract is `packages/contract/openapi.yaml`

A client may use an `https` URL as its `client_id`. The URL serves a JSON
document that describes the client — its name and its redirect URIs — the way a
registration would (OAuth Client ID Metadata Document, the registration MCP
clients use). Authway accepts such a client only when a tenant has said it trusts
the URL: each tenant keeps a list of URL prefixes it accepts, empty by default.
An accepted client becomes an ordinary public client of that tenant — its users
sign in, its administrators see it and can turn it off — whose registration
Authway keeps in step with the document.

```mermaid
flowchart LR
  app(["Client<br/>client_id = https URL"]):::actor
  front["Authorization endpoint<br/>(Authway API)"]:::part
  policy[("Tenant lists<br/>URL prefixes it trusts")]:::store
  doc["Metadata document<br/>at the client_id URL"]:::ext
  reg[("Client registration<br/>public · tenant · audience")]:::store
  authz["Authorization server"]:::part

  app --> front
  front -- "1 · which tenant trusts this URL?<br/>none → invalid_client" --> policy
  front -- "2 · read it (https, public address,<br/>no redirect, size and time limits)" --> doc
  front -- "3 · create or bring up to date" --> reg
  front -- "4 · the request, unchanged" --> authz

  classDef actor fill:#fff,stroke:#555
  classDef part fill:#efe,stroke:#575
  classDef store fill:#ffe,stroke:#775
  classDef ext fill:#eef,stroke:#557
```

## The authorization endpoint is Authway's

Discovery names the API's `/oauth2/authorize` as `authorization_endpoint` and says
`client_id_metadata_document_supported: true`. The API answers every
authorization request with a redirect to the authorization server's own
endpoint, the query unchanged (a `POST` is turned into the same `GET`). Only a
request whose `client_id` is a URL is looked at first; any other request passes
as it is, and the checks it meets — the redirect URI, PKCE, `resource` — stay
where they are. A refusal before the redirect URI is known goes to the error
screen, never to the redirect URI the request names. The authorization server
keeps returning from the login and consent steps to its own endpoint, so an
application's sign-in passes the API once.

## What holds

- **A tenant opts in, by URL prefix, and an operator sets it.** A tenant's list
  holds entries with a host and a path, written as client addresses are (a
  lowercase host, no default port): one ending in `/`
  (`https://client.example/oauth/`) covers the addresses under that path, at a
  path boundary; any other is one document's address. Entries are compared as
  text, so a `client_id` in any other spelling — percent-encoding, a backslash,
  parameters, a query, dot segments — is refused. A client whose `client_id` starts with none of them is refused with
  `invalid_client`, before anything is fetched. One URL belongs to at most one
  tenant: a prefix that overlaps one another tenant lists is refused when it is
  set, so the tenant a client signs in to is never a guess. Because a prefix
  claims another publisher's addresses for one tenant across the platform, only
  an operator of the platform sets the list; the tenant's owners read it.
- **The tenant decides what the client may ask for.** The audience, the scopes
  and the access token format of the registration come from the tenant's list,
  never from the document: a client cannot grant itself an API, and a resource
  server that validates tokens itself gets the JWT it needs. Changing the list
  changes the clients it still covers at once.
- **The document is the client's word for itself, checked.** Its `client_id` is
  the URL exactly; it has at least one redirect URI; it asks for no secret
  (`token_endpoint_auth_method` is `none`, a public client with PKCE); its grant
  types are among `authorization_code` and `refresh_token`. Anything else refuses
  the client. The name people see is the document's `client_name` followed by the
  URL's host, so a document cannot pass itself off as another application.
- **Reading the document cannot reach inside.** Only `https`; every address the
  connection goes to is checked when it connects (a private, loopback or
  link-local address is refused, as for webhooks); redirects are not followed; the
  document is at most 5 KB and is read within 5 seconds. The authorization
  requests that name a client by a URL — the only ones that can make the API
  read a document or register a port — are bounded per network address. A document is read again
  once its `Cache-Control` lifetime has passed (at least 5 minutes, at most 24
  hours); when it cannot be reached (no connection, no answer in time, a
  server error), the registration last read serves for up to 24 hours. A
  document that answers and is refused — gone, or no longer valid — refuses the
  client at once; a document put right brings it back.
- **The authorization endpoint answers early; the sign-in decides.** The
  authorization server's own endpoint stays reachable, so the front is not
  what keeps a client out. Whether a client registered from its document may be
  used is asked by every step that issues anything — the sign-in and consent
  steps, the token hook (a refreshed token included) and introspection: its
  tenant still trusts its address, and its document, read last, described it —
  within its lifetime, or within 24 hours of it when the document could not be
  reached since. The name people see carries no control or format characters.
- **Loopback redirect URIs take any port.** A document's redirect URI on
  `localhost`, `127.0.0.1` or `[::1]` without a port matches the same address on
  any port (RFC 8252 section 7.3). The authorization server matches redirect
  URIs on `localhost` exactly (on `127.0.0.1` and `[::1]` it matches any port
  itself), so the registration holds each `localhost` port a client used, for an
  hour after it was last used — longer than a sign-in takes, so a port is never
  taken away while a sign-in that uses it is under way. At most a hundred are
  held, and one network address adds at most ten an hour; past that a new port
  is refused (`temporarily_unavailable`) until older ones lapse, and none is
  pushed out by a newer one. Several addresses together can fill the hundred
  and keep new `localhost` ports out for up to an hour; `127.0.0.1` is
  unaffected.
- **The tenant stays in charge.** Such a client is listed with the tenant's other
  clients, marked as coming from a metadata document. Turning it off refuses it
  at the authorization endpoint and ends its tokens, as for any client; a prefix
  taken off the list turns off the clients it covered.

## What it does not do

- No open registration (RFC 7591): a client whose URL no tenant trusts is
  refused.
- No client authentication by key (`private_key_jwt` with `jwks_uri`) yet: a
  document asking for it is refused.
- One URL, one tenant. A second tenant that wants the same client needs a way to
  pick the tenant from the request (the `resource` it names, say); until then the
  second prefix is refused.

## Implementations

The single-tenant edition (Authway.NET) does not offer it: its capabilities say
`client_metadata_documents: false`, and the conformance scenarios are skipped
there.
