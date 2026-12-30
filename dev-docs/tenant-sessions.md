# One session per tenant in a browser

**Question:** how does a person who uses applications of two tenants in one
browser stay signed in to both, and what keeps the two sessions apart?
**Level:** L3 · **Status:** built; in force where the issuer's address is routed
to it · **Source:** this page and `apps/central/api/internal/handler/session_front.go`

The authorization server keeps one session per browser, in one cookie on its own
host. By itself, signing in to an application of tenant B replaces the session of
tenant A: the applications of A are told `login_required` at their next
`prompt=none` request, however long A lets a session last. A person who goes back
and forth signs in at every turn, and an application without a server of its own
cannot do anything about it.

## The design

The deployment routes three paths of the **issuer's** host to the API, which asks
the authorization server itself, at an address inside the deployment:
`/oauth2/auth`, `/oauth2/device/verify` and `/oauth2/sessions/logout`. The API
keeps the authorization server's session cookie under a name of the tenant.

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser
  participant API as Authway API<br/>at the issuer's host
  participant S as Authorization server
  B->>API: /oauth2/auth?client_id=… (session cookies of A and B)
  API->>API: the client's tenant is B
  API->>S: the same request, with B's session as the only one
  S-->>API: redirect + session cookie
  API-->>B: the redirect + the cookie, under B's name
```

- **The client's registration names the tenant**, never another parameter or a
  header. A client nobody knows is sent on with no session. When the tenant
  cannot be read, the answer is `temporarily_unavailable`, not "nobody is signed
  in".
- **One session cookie goes in, one comes out.** The cookie stays the
  authorization server's own, signed by it: the API moves it and never makes,
  reads or changes one, and keeps the lifetime it was given.
- **The host does not change.** The authorization server builds the addresses a
  browser returns to from its configured address, so they lead back here, and the
  cookies that tie a request to the browser stay on one host. An application sees
  no difference and changes nothing.
- **Undoing it is taking the routes away.** The API's part is inert without them.

## What does not work, and why

| Instead | Why not |
|---|---|
| Forwarding at the API's own host | The authorization server cannot tell such a request from one an application sent to it directly, and would return both to its own host, without the cookies of one of them |
| The API remembers the sessions and accepts the login for a returning person | The authorization server takes such an answer for a new sign-in: `auth_time` would say the person proved who they are just now. With `prompt=none` it is not asked at all |
| A host per tenant for the authorization server | One issuer has one address; every application would have to be told a new one |
| Telling applications to keep a longer session themselves | An application in the browser alone has nowhere to keep it |

## Invariants

- A session of one tenant is never sent on a request of another tenant's client.
- `auth_time`, `amr` and `sid` of a tenant's tokens are those of the sign-in made
  in that tenant.
- **No tenant can end or replace another's session.** The page that signs a person
  in sees the address the browser goes to next, and could put another tenant's
  client in it. So the step that ends a sign-in or a consent is sent with no
  session at all, and a new session is stored only when the authorization server
  goes on to ask for consent: by then it has checked that the request is still the
  client's that started it. The check that a session's user belongs to the
  client's tenant stays where it was, behind this one.
- **A neighbouring subdomain cannot plant a session.** The names begin with
  `__Host-`, and a name that comes twice counts as none.
- A posted authorization request is answered with a redirect to the same request
  as a `GET`: a request posted from another site carries no cookies, the next one
  does.
- A request is sent on once. It may carry a verifier that works once.

## Signing out

- **A sign-out that names a token** (`id_token_hint`) ends the session the token
  names, and leaves the other tenants signed in.
- **A sign-out that names nothing** means this browser. The sign-out screen asks
  first, as any page can send a browser there; the backend does not go on without
  the answer. The browser keeps which sign-out it was asked about, and the others
  end only when the authorization server says that very one went through: the
  address of the last step proves nothing. After that one confirmation, every tenant's session in it ends, with the tokens of the person
  signed in there: whoever leaves a shared computer expects no less.
- **What a sign-out ends is what was given in the browser.** That is the session
  it ends and the person's earlier ones there: signing in again, because an
  application asked for it or the session had run out, opens a new session and
  leaves the tokens of the last. Another browser, another device, goes on. An application
  installed on the device (a public client whose every redirect URI stays on the
  device: loopback, `localhost`, a scheme of its own) goes on too: it borrowed the
  browser to sign in and keeps its tokens itself. The one exception is the
  application that asks for the sign-out. OpenID Connect Back-Channel Logout 1.0
  (section 2.7) draws the line by `offline_access`; here web applications ask for
  that scope as well, to renew their tokens, so the line is where the application
  runs.
- **Everything ends** with `POST /api/v1/logout`, a password that is reset, a
  suspension, or an administrator ending the person's sessions; a password the
  person changes ends every session but the one it was changed in.

The authorization server ends the tokens of a consent named by its id, but lists
only the consents a person was asked for. One it remembered — every sign-in after
the first, for an application that does not ask — is on no list, nor is a session
that has no other. So the token hook writes down each grant with its session as
its tokens are issued (`session_grants`), before it judges whether the session
still stands: a session that ends meanwhile either finds the grant or is found to
have ended. A grant made before that table existed is written down when its tokens
are next refreshed.

The authorization server does not say which session a new one replaces either. The
start of a login flow gives the browser an id of its own in a cookie
(`authway_browser_id`, `HttpOnly`, `__Host-` over https) and notes which session is
in it; the grant keeps that id. It identifies nobody: only a person's own grants
are looked for by it.

A session that ended is remembered for as long as one can last, and what was given
in it is not refreshed. This is the net for tokens the sign-out missed: those of a
grant not written down yet, or a moment when the authorization server could not be
reached.

## Limits

- A browser keeps ten sessions; the eleventh tenant lets go of the oldest. What is
  let go only leaves the browser, and ends when it was to end.
- The session a browser held before the routes existed says nothing of its tenant
  and is not used: each person signs in once more. A sign-out that names nothing
  ends it too.
- Where an edge does the routing and lets requests past when it is over its limit,
  those requests meet the authorization server's own single session: people sign
  in, and the tenants are not kept apart for that long.

An installation with a single tenant has a single session and needs none of this.
