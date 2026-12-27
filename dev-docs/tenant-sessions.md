# One session per tenant in a browser

**Question:** how does a person who uses applications of two tenants in one
browser stay signed in to both, and what keeps the two sessions apart?
**Level:** L3 · **Status:** designed, not built · **Baseline:** `a3a1637`
(`apps/central/api/internal/handler/authorize.go`) · **Source:** this page

The authorization server keeps one session per browser, in one cookie on its own
host. Signing in to an application of tenant B replaces the session of tenant A:
the applications of A are told `login_required` at their next `prompt=none`
request, however long A lets a session last. A person who goes back and forth
signs in at every turn, and an application without a server of its own cannot
do anything about it.

## The design

The API already answers the advertised `authorization_endpoint`
(`/oauth2/authorize`) and redirects the browser to the authorization server. It
forwards the request itself instead, and keeps the authorization server's session
cookie under a name of the tenant.

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser
  participant API as Authway API
  participant S as Authorization server
  B->>API: /oauth2/authorize?client_id=… (session cookies of A and B)
  API->>API: the client's tenant is B
  API->>S: the same request, with B's session cookie as the only one
  S-->>API: redirect + session cookie
  API-->>B: the redirect + the cookie, renamed to B's
```

- **The client's registration names the tenant**, never a parameter or a header.
  A client nobody knows is forwarded with no session cookie at all.
- **One session cookie goes in, one comes out.** The request carries the session
  of the client's tenant and of no other; a session cookie in the answer is
  stored for that tenant only. The cookie stays the authorization server's own,
  signed by it: the API moves it and never makes, reads or changes one.
- The cookies that tie one request to the browser pass through as they are.
- An address of the authorization endpoint that comes back from the authorization
  server (after a login or a consent is accepted, and in `restart_to`) is
  translated to the API's, so that the whole request stays at one host.

## What does not work, and why

| Instead | Why not |
|---|---|
| The API remembers the sessions and accepts the login for a returning person | The authorization server takes such an answer for a new sign-in: `auth_time` would say the person proved who they are just now. With `prompt=none` it is not asked at all |
| A host per tenant for the authorization server | One issuer has one address; every application would have to be told a new one |
| Telling applications to keep a longer session themselves | An application in the browser alone has nowhere to keep it |

## Invariants

- A session of one tenant is never sent on a request of another tenant's client.
- `auth_time`, `amr` and `sid` of a tenant's tokens are those of the sign-in made
  in that tenant.
- Signing out of an application ends the session its `id_token_hint` names and
  leaves the other tenants signed in.
- A request that goes to the authorization server's own address is answered as
  it is today, with the one session of that host.

## To settle before building

- **Signing out without a hint** names no client, so it names no tenant. The
  choice is between ending every session of the browser and asking which.
- **Device sign-in** opens at the authorization server and learns its client only
  from the typed code, so it does not share the tenant's session.
- **Moving over**: where the API and the authorization server have different hosts,
  the session a browser holds stays behind, and each person signs in once more.
- **Number of cookies**: a browser sends every tenant's cookie on every request to
  the path, so the count is bounded and the oldest goes first.
- **Forwarding**: response headers, the address of the caller and time limits of
  the forwarded request are reviewed as those of a public endpoint.

An installation with a single tenant has a single session and needs none of this.
