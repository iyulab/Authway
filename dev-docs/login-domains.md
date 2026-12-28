# An application's own sign-in address

**Question:** how does an application show its users the login screen on its own
domain (`login.example.com`) instead of the deployment's, and what keeps a tenant
from taking a domain it does not hold?
**Level:** L3 · **Baseline:** `29393c1` (`apps/central/api/internal/handler`) ·
**Source:** this page; behavior is pinned by the conformance scenarios for login
domains, and the contract is `packages/contract/openapi.yaml`

A tenant registers a host it controls and proves it with a DNS record. A client
of the tenant then names that host as its login domain. When the authorization
server sends a browser to sign in, to consent or to sign out for that client, Authway sends
it to the login screen at the client's host rather than the deployment's own. The screen is the same login UI, served at the host; it calls the API from
there.

```mermaid
flowchart LR
  admin(["Tenant administrator"]):::actor
  dns[("DNS of the host<br/>_authway-challenge TXT")]:::ext
  reg[("Login domains<br/>host · tenant · proved")]:::store
  client[("Client<br/>login_domain")]:::store
  entry["Flow entry<br/>(Authway API)"]:::part
  screen["Login UI<br/>at the client's host"]:::part
  own["Login UI<br/>at the deployment's host"]:::part

  admin -- "1 · register host → challenge" --> reg
  admin -- "2 · publish the challenge" --> dns
  admin -- "3 · verify" --> reg
  reg -. "reads" .-> dns
  admin -- "4 · name it on a client" --> client
  entry -- "flow of that client,<br/>host proved" --> screen
  entry -- "any other flow,<br/>or proof lapsed" --> own

  classDef actor fill:#fff,stroke:#555
  classDef part fill:#eef,stroke:#447
  classDef store fill:#efe,stroke:#474
  classDef ext fill:#fee,stroke:#744
```

## Proving a host

- A host is registered under a tenant
  (`POST /api/v1/tenants/{id}/login-domains`). The answer carries the record to
  publish: a TXT record at `_authway-challenge.<host>` whose value is a random
  challenge for this registration.
- `POST /api/v1/tenants/{id}/login-domains/{host}/verify` reads that record and
  marks the host proved when the value is there.
- A host belongs to the tenant that proves it. Registering claims nothing: any
  tenant may register any host, each with its own challenge, so registering a
  host first cannot keep its owner out, and a domain's new owner can register
  it while the old owner's proof still stands. Only one tenant's proof of a host
  holds at a time: proving a host while another tenant's record is still
  published is refused (`host_taken`); once that record is gone, the new proof
  ends the old one.
- Refused outright: an IP address, a host without a dot, `localhost`, and the
  deployment's own hosts — the login UI's, the API's and the issuer's.
- Proof lapses. A proved host is read again at most once a day, when a flow is
  about to use it (or, where Authway manages the hosting, whether one does or
  not); when the record is gone the host is no longer proved and
  flows go to the deployment's own screen. A domain that changed hands therefore
  stops receiving sign-ins within a day. When the record cannot be read (the
  DNS fails), the last answer stands, but not for more than four days since the
  proof was last read: after that the host is no longer proved, and its page is
  no longer admitted to the API either. Meanwhile one flow in five minutes tries
  the DNS again and the others do not wait for it.

## Using it

- A client names a host its tenant has registered: `login_domain` on the client.
  Several clients of a tenant may share one.
- Flow entry — the address the authorization server sends a browser to for a
  login, a consent or a sign-out — looks up the flow's client and sends the browser to
  `https://<host>/<screen>?flow=<id>` when the host is proved, otherwise to the
  deployment's screen. The address comes from the client's registration, never
  from the request.
- A sign-out opens at the login domain of the client that asked for it (the
  logout request names it); one that names no client stays on the deployment's.
- A mail link opens where the person signs in to the application it is about:
  an invitation that names a client links to the accept page at the client's
  proved host, and a reset asked from a client's sign-in screen links to the
  reset page there. The host is read from what the server holds (the
  invitation's client, the client the request names, in whose tenant the
  account was found), never from the page, and only while the proof holds
  when the mail is sent. The invitation or reset remembers it. An emailed
  sign-in link opens at the host its sign-in is at, by the same rule.
- What stays on the deployment's screen: device codes (a device's client is
  known only once its code is typed there), the error screen for a request that
  names no flow, the other pages a mail link opens (verify an address, an
  invitation that names no client, a reset asked without
  one), and the end of an invitation accepted with a provider, which the
  provider returns to the deployment's screen.
- Removing a host clears it from the clients that named it.
- The console offers all of it to the tenant's owners: *Settings → Login
  domains* registers a host, shows the record to publish and proves it, and a
  client's form chooses its login domain among the tenant's hosts. The guide
  for applications is `docs/LOGIN_DOMAINS.md`.
- The system tenant — the one whose accounts sign in to the console — may have
  login domains for its ordinary applications, as when an organization's staff
  use the same accounts for its own applications. Its accounts include
  operators, and whoever controls a host's DNS can show them a password screen
  and receives their reset links there; so only an operator or the admin key
  registers, proves or removes its hosts. The account screen never opens at
  one, and neither the account screen's nor the console's client names a login
  domain.
- The console may be served at such a host too, under a path
  (`https://<host>/console`), when the operator configures that address besides
  its own. A sign-in to the console that returns to a host the system tenant
  proves opens at that host; one that returns to the console's other address
  opens at the deployment's screen. The host is read from the redirect of the
  authorization request, which the authorization server has already matched
  against the console's registered addresses. Only the operator's
  configuration makes the host one of the console's: proving it does not.

## What the host may do

- On a sign-in, consent or sign-out screen the login UI calls the flow routes
  (`/api/v1/login-flows/…`, `/api/v1/consent-flows/…`,
  `/api/v1/logout-flows/…`), the reset request the
  login screen links to, and the public documents. A proved host is admitted to
  those, from a browser, without cookies — the flow id is the credential, as it
  is from the deployment's own screen, which sends none either.
- On the accept, reset and emailed sign-in pages a mail link opened it calls
  the routes that read and redeem the link's token. A token is redeemed only while its tenant
  still proves the host its link was sent to, whoever presents it: the host
  holds the token, so a host whose proof lapsed, or that another tenant took,
  redeems nothing even without a browser. A browser page redeems it only
  from that host or the deployment's own origins. Accounts belong to one
  tenant, so a tenant's host sees no token it could not already have asked its
  own users for.
- Proving it never makes it one of the deployment's own origins: the admin API, the console's
  routes and the account screen's stay closed to it. A tenant controls its
  host's DNS and can point it anywhere, so the host is trusted with no more than
  its own flows.
- A passkey works only at the host it was made for (below).

## Passkeys at a login domain

A passkey is bound to its relying party id, and a browser offers it only on a
page at that domain. A passkey made on the deployment's screen therefore never
works at a client's host, and one host's passkey never works at another. So a
host gets passkeys of its own: the relying party id of a ceremony is the host
whose screen runs it.

```mermaid
stateDiagram-v2
  [*] --> SignedIn: sign-in at the host, every step done, login accepted
  SignedIn --> Offer: passkeys offered, host proved, account has its own way in, none for this host
  SignedIn --> App: otherwise
  Offer --> App: made one (relying party id = host)
  Offer --> App: skipped
  App --> [*]
```

- **Made there, at the end of a sign-in.** The account screen is the
  deployment's and stays closed to the host, so a passkey for the host is made
  on the host's own sign-in screen: once a sign-in there has done every step and
  is accepted, the screen offers to make one before it moves on to the
  application. Only a sign-in the host's own page finished is offered one: a
  provider returns through the server, which cannot run a ceremony for the
  host. The answer carries a single-use offer, valid for minutes and
  bound to that flow, account and host; it is the only thing that lets the page
  make a passkey, and the sign-in does not wait on it. The person may skip; the
  next sign-in at the host offers again.
- **Offered only to an account that has a way in of its own.** A passkey for a
  host is a convenience at that host, never an account's way in: it does not
  count where Authway asks whether an account can still sign in (the last way
  in an account may not remove, and whether a sign-in ticket may be issued).
  An account signed in by a ticket is not offered one, so a ticket never turns
  into a lasting credential through a host.
- **Accepted only where it belongs.** An answer is accepted when the flow's
  screen is at the host the passkey was made for, that host is the flow
  client's login domain and is proved by the client's tenant now, the passkey
  belongs to that tenant, and the page's origin is exactly `https://<host>`.
  Any other answer is the same refusal as a wrong passkey.
- **While the proof lapses** a host's passkeys stay and are not offered; they
  work again when the host is proved again by the same tenant. **When the host
  is removed**, or proved by another tenant, its passkeys are deleted with it.
- **Seen and removed on the account screen** with the host they belong to, as
  any other passkey; a person is told by mail when one is added or removed, as
  for any change to how the account signs in.

Rejected: one passkey for the deployment and every host through related
origins (`/.well-known/webauthn` at the deployment), because browsers promise
only five registrable domains to one relying party id, so it stops at the
fifth host; and running the passkey step on the deployment's screen, because
it shows the deployment's address at the one step the host exists to avoid,
and sends the browser between two hosts in the middle of a sign-in.

## Installs

The on-premises bundle runs the same API and offers login domains where its DNS
reaches the hosts. The single-tenant edition does not offer them; its
capabilities say so (`login_domains` absent).

## Hosting the screen

The login UI is one static build that calls the API at an absolute address, so
the same build works at any host. Serving it at a host is the tenant's choice:
a host pointed at the deployment's own static site (with the certificate that
site's hosting issues for it), or the tenant's own copy of the build.

Authway can have the deployment's static site serve the hosts, when it is given
the site (a Cloudflare Pages project and a token that may edit it). The proof
decides what the site serves:

```mermaid
flowchart LR
  reg[("Login domains<br/>host · proved")]:::store
  rec["Hosting<br/>(Authway API)"]:::part
  kept[("Hosted hosts<br/>host · managed · status")]:::store
  site["Static site<br/>of the login UI"]:::ext

  reg -- "proved: serve · ended: stop" --> rec
  rec -- "add, look, retry, remove" --> site
  rec -- "what was added, how it stands" --> kept

  classDef part fill:#eef,stroke:#447
  classDef store fill:#efe,stroke:#474
  classDef ext fill:#fee,stroke:#744
```

- A host is added when it is proved and taken off when its proof ends or it is
  removed. The request that changes the proof does it at once; an hourly pass
  makes good what failed, and reads each proof again daily, so that a host no
  flow uses does not keep its place.
- Only a host Authway added is taken off. One found at the site already is an
  operator's; it is shown and left alone.
- The tenant sees the target for its `CNAME` and how the host stands (`hosting`:
  `pending`, `active`, `elsewhere`, `failed`). A site that does not answer changes neither.
- The site has room for a limited number of hosts. Proving one more is refused
  (`login_domains_full`) when the deployment's room, or one tenant's part of it,
  is used up, so no tenant can take the others' places.
- A host still opens the login screen of its clients as soon as it is proved,
  served or not: the tenant may serve its own copy.
- A host the site does not serve is looked at over HTTPS. When the login screen
  is there (its page title says so), the host is served from `elsewhere`:
  nothing is left to do, and it keeps its place, so that changing the `CNAME`
  moves it without a gap. The look goes only where the deployment may call
  (no private addresses) and follows no redirect. A tenant that built a screen
  of its own is not recognised, and stays `pending`.

Without a site to manage, an operator adds the hosts by hand. Authway issues no
certificates itself.
