# Accounts an administrator creates, and sign-in tickets

**Question:** how does an account come to exist without an invitation mail — an
account a program operates, or the first account of an install with no mail —
and how does it sign in through an application's ordinary authorization-code
flow without anyone typing a secret someone had to invent?
**Level:** L3 · **Baseline:** `fe441df` (`apps/central/api/internal/handler`), `apps/dotnet` `c3c8033` · **Source:** this page;
behavior is pinned by the conformance scenarios for created accounts and sign-in
tickets, and the contract is `packages/contract/openapi.yaml`

Accounts start from an invitation (see accounts.md, rule 5). Two kinds of
account cannot: one that a program operates — a coding agent driving a real
browser, a scheduled probe — which has no mailbox to read; and the first account
of an install that has no mail relay. Both are created by an administrator
directly, and both sign in once with a **sign-in ticket**: a single-use,
short-lived secret an administrator (or the tenant's service credential) asks
for, presented to the login screen in a request body.

```mermaid
sequenceDiagram
  autonumber
  participant Op as Program / installer
  participant API as Authway API
  participant B as Browser
  participant App as Application
  participant AS as Authorization server
  Op->>API: POST /users (kind automation, or person)<br/>admin key or service credential
  Op->>API: POST /users/{id}/sign-in-tickets {client_id}
  API-->>Op: ticket (once; stored as a hash)
  B->>App: sign in
  App->>AS: /oauth2/authorize (ordinary request)
  AS-->>B: login screen ?flow=…
  Op->>API: POST /login-flows/{flow}/ticket {ticket}
  API->>AS: accept login (amr: ticket)
  API-->>Op: next: redirect, redirect_to
  B->>AS: follows redirect_to (its own cookies)
  AS-->>App: code → tokens (automation claim)
```

## Creating an account without mail

`POST /api/v1/users` creates an account in a tenant. It is an administrator's
act, of the same weight as an invitation: the platform's administration key, a
console owner or admin of the tenant, or a tenant service credential with
`admin.users:write`. The body names the address, a name, and the kind:

| Kind | For | What it can have |
|---|---|---|
| `automation` | A program operates it | Sign-in tickets only; every other way in is refused (below). Tickets are not issued for the account screen or the console, so it cannot add a way in or take a console role. |
| `person` | A person, when there is no mail to invite them | Everything any account has. Its first way in is a ticket the person pastes into the login screen; from that session the account screen adds a passkey or a password. |

The address is the administrator's assertion, so it is stored unverified
(`email_verified: false`); an invitation later sent to the same address is
refused as for any existing account. The kind is set at creation and never
changes: an `automation` account cannot become a person's account, so a ticket
can never become a way into a person's account.

A tenant turns automation accounts on (`automation_accounts` in its settings,
off by default). While it is off, creating one and asking for its tickets are
refused, and an existing one cannot sign in.

## Sign-in tickets

`POST /api/v1/users/{id}/sign-in-tickets` with `{ "client_id": … }` returns a
ticket. The same callers may ask as may create the account.

- A ticket is 32 random bytes, returned once, stored only as a hash.
- It lives two minutes and is used once: it is consumed in the same statement
  that checks it, so two presentations race to one winner.
- It is bound to the account and to one client: it is refused in a login flow
  for another client.
- An `automation` account may ask for one any time; a `person` account only
  until it has a way in of its own.
- Asking for one and using one are each audited; the ticket itself is never
  logged.

The ticket is presented to `POST /api/v1/login-flows/{flow}/ticket` in a JSON
body — never in a URL, so it is not in browser history or access logs. The
answer is the same as for a password: `next: redirect` with `redirect_to`, which
the browser that started the flow follows (the authorization server's cookies
tie the flow to that browser). Whoever posts the ticket, the session is the
browser's.

## Recovering a lost passkey

A person who signs in with a passkey only, on an install without mail, has no
way to reset anything when the device is lost. The recovery is the
administrator's: `GET /api/v1/users/{id}/passkeys` lists the account's passkeys
(as the account screen shows them), and
`DELETE /api/v1/users/{id}/passkeys/{passkey}` removes the lost one.

- Unlike the account's own removal, this one may take the last way in. The
  account then has no way in of its own, so it may be given a ticket again, and
  the person enrolls a new passkey from that session.
- It takes the admin key only. A credential scoped to the tenant may ask for
  tickets; if it could also remove passkeys, removing one and asking for a
  ticket would hand it any person's account.
- It is audited as `user.passkey_revoked`, and the account is told by mail where
  it has a proved address, as when it removes a passkey itself.
- The account's sessions end first: whoever holds the lost device may be signed
  in with it. When they cannot be ended, nothing is removed.

```mermaid
sequenceDiagram
  participant Op as Administrator
  participant API as Authway
  participant P as Person
  Op->>API: GET /users/{id}/passkeys
  Op->>API: DELETE /users/{id}/passkeys/{passkey}
  API-->>Op: 204 (audited user.passkey_revoked)
  Op->>API: POST /users/{id}/sign-in-tickets
  API-->>Op: ticket (the account has no way in again)
  Op-->>P: ticket, out of band
  P->>API: sign in by ticket, then enroll a passkey on the account screen
```

## Signing in by ticket, and only by ticket

- An `automation` account signs in by ticket only. Every other way in — a
  password set later, an emailed link or code, a provider account with the same
  address, a passkey — is refused at the step where any sign-in completes, with
  the answer a wrong password gets. Its address being the administrator's
  assertion, nobody who reads that mailbox gets in.
- An `automation` sign-in leaves no session at the authorization server: the
  next authorization request, from any client, asks for a sign-in again, so a
  ticket opens one client once and never becomes single sign-on to the others.
- A tenant's documents are not asked of an `automation` account (it cannot
  agree to anything).
- A `person` ticket is refused once the account has a way in of its own: a
  password, a passkey, a provider account or a proved address (an emailed link
  needs no stored credential). Until then the administrator who created it
  holds it, and a ticket is its only way back in; the person ends that by
  adding a passkey or a password.

## What the application sees

- `amr` is `["ticket"]`.
- An `automation` account's tokens carry `account_kind: "automation"`, so an
  application can refuse or label it. A `person` account's tokens carry nothing
  new.
- Suspending and deleting it are the same as for any account; a suspended
  account's tickets are refused.

## What it does not do

- No long-lived secret of the account: there is nothing to type into a form, and
  nothing to steal from the program but the credential that asks for tickets.
- No ticket in a URL, and no sign-in outside the ordinary authorization-code
  flow.
- No ticket for a person who already has a way to sign in: tickets are not a
  recovery path that bypasses the person. Recovery goes through an
  administrator removing what was lost (above), which is audited.

## Installs

The on-premises bundle creates its first account the same way: the installer
holds the deployment's administration key, creates a `person` account and asks
for a ticket, and shows it on its own console. Nothing needs mail or the
internet. The single-tenant edition offers the same calls. It keeps
`automation_accounts` as its one tenant setting. Its account screen enrolls
passkeys where the screens' host is a domain name (not an IP address), so a
person signs in by ticket once and adds a passkey or a password from that
session; at an install reached by IP address there are no passkeys, and a
person's account keeps signing in by a ticket the installer asks for each time,
until the person sets a password.
