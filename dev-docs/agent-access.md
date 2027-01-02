# Agents: one approval, then on their own

**Question:** how does a program that builds or tests an application — a coding
agent, a pipeline — get accounts, sign-ins and access tokens on a production
installation without a person at every step, and without the administration key?
**Level:** L3 · **Baseline:** `f994a39` (`apps/central/api`) · **Source:** this page; behavior is pinned by the conformance
scenarios for agent access and ticket exchange, and the contract is
`packages/contract/openapi.yaml`

Accounts a program operates and the tickets they sign in with exist already (see
accounts-without-mail.md). What needed a person was everything around them: the
credential that asks for tickets, the tenant's setting, the application's
registration, and a browser flow to turn a ticket into a token. An administrator
now decides once, on one screen, what an agent may do in one tenant and until
when. The rest the agent does itself.

```mermaid
sequenceDiagram
  autonumber
  participant A as Agent
  participant API as Authway API
  participant P as Administrator (console)
  participant AS as Token endpoint
  A->>API: POST /agent-access-requests {name, permissions, days}
  API-->>A: request_secret, user_code, approve_url
  A-->>P: approve_url and user_code
  P->>API: approves: tenant, permissions, end date
  A->>API: POST /agent-access-requests/collect {request_secret}
  API-->>A: client_id, client_secret (once)
  Note over A,API: from here no person is needed
  A->>AS: client_credentials
  A->>API: POST /users {account_kind: automation}
  A->>API: POST /users/{id}/sign-in-tickets {client_id}
  A->>AS: token exchange (subject_token = ticket)
  AS-->>A: access token of the account, at most 5 minutes
```

## The credential

What the administrator grants is a service credential of the tenant (the same
thing `POST /tenants/{id}/service-clients` makes), of the kind `agent`: it has
an end date, it says who approved it, and it reaches less.

| Permission | Lets the agent | Never |
|---|---|---|
| `agent.accounts` | create accounts of the kind `automation`, suspend and delete them, set their claims and groups, ask for their tickets | see or change a person's account |
| `agent.clients` | register applications, and change or remove the ones it registered | touch an application someone else registered |
| `agent.clients:all` | change the name, scopes and audience of any of the tenant's applications (not the system's), and add or remove addresses on localhost | remove one it did not register, replace its secret, change where its people's sign-ins go, or change the scopes and audience of one that exchanges people's tokens ([token-exchange.md](token-exchange.md)) |

- One tenant, chosen by the person who approves among those they own.
- 90 days unless the approval says otherwise, 1 to 365.
- Approving `agent.accounts` turns the tenant's `automation_accounts` on; the
  screen says so.
- Nothing it holds makes another credential: no service credentials, no
  machine-to-machine clients, no console roles, no tenant settings.
- Its end and its revocation are read on every call, so both count at once and
  not when a token runs out.
- Whoever can change where an application's sign-ins return to can receive them.
  So of an application it did not register, whatever it is granted, an agent
  adds and removes only http(s) addresses on localhost, which lead to the machine
  the browser runs on. Any other address is an administrator's to add.
- An automation account keeps which agent made it or last asked for its ticket.
  Once that access ends, the account gets no more tokens, refreshed ones
  included, until an administrator or another agent asks for a ticket of it. An
  access token already issued runs out by itself.
- An agent can find out whether an address has an account in the tenant: creating
  one for it is refused.

`agent.accounts` includes giving its accounts any group and any claim. Whatever
the tenant's applications allow such a group or claim, the agent can then do in
them; the approval screen says so. A tenant whose applications hold what an agent
must not reach is not the tenant to approve it in.

A person's account stays out of reach whatever is granted. An agent that has to
act for a person is given that by the person (delegation), and the token says
who acted.

## The request

Anyone may ask; asking gives nothing. A request lives ten minutes, is kept as
hashes, and is counted per address.

- The approver compares the code on the screen with the one the agent shows, as
  with a device sign-in: a link that arrives unasked shows a code nobody is
  waiting for.
- The request does not name a tenant that has to exist: the answer never tells
  whether one does.
- The approver may take permissions away and shorten the time, and cannot add to
  what was asked.
- Approving takes an owner of the tenant, refusing an owner of any. The administration key
  approves as well, for installations with no console accounts.
- The credential is collected once, with the request's secret. It is made when it
  is collected, so a secret nobody collected was never made.

## A ticket for a token

The token endpoint takes a sign-in ticket as the `subject_token` of a token
exchange (RFC 8693), with the type
`urn:authway:params:oauth:token-type:sign-in-ticket`. The client is the one the
ticket was issued for, and authenticates as it does for any grant; a public
client names itself.

- The answer is an access token of the account for that client, with the claims
  an access token of an ordinary sign-in has, `account_kind: "automation"`
  among them. It lasts at most five minutes. There is no refresh token and no ID token.
- Only for accounts of the kind `automation`. A person's ticket opens a login
  screen and nothing else.
- The scopes are the client's, narrowed by `scope`; `offline_access` and
  `delegation` are never among them. Audiences are those registered.
- The token names the account, in a JWT (`access_token_strategy: jwt`, which an agent
  may ask for of an application it registers) or by introspection. `userinfo` answers
  from the session of a sign-in, which this token has none of.
- Suspending the account, turning the client, the tenant or `automation_accounts`
  off refuses the exchange.
- Nobody is asked for consent: there is no person whose consent it would be.

## The single-tenant edition

Authway.NET takes a ticket for a token as described above. It does not offer the
request and its approval (`agent_access: false`): an installation is one tenant
with one administration key and no other administration credentials, so whoever
runs a program against it gives it that key, and there is nothing narrower to
approve. Automation accounts are still off until an administrator turns them on.

## What is recorded

Approving, collecting, revoking, and everything the credential does — each
account, ticket and exchange — are in the tenant's audit log, with the credential
that did it. A request nobody approved names no tenant, so it is in none's log.

## What it does not do

- No agent signs in as a person, and no ticket for a person becomes a token.
- No secret that does not end.
- No production counterpart of test accounts: nothing on a login screen lets
  anyone choose an account.
