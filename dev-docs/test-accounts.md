# Test accounts: signing in as anyone on a development installation

**Question:** how does a coding agent, or a developer, try an application as
people with different permissions, through the application's ordinary sign-in,
without mailboxes, passwords or secrets — and how is that never possible where
real people sign in?
**Level:** L3 · **Baseline:** `663923c` (`apps/central/api/internal/handler`) ·
**Source:** this page; behavior is pinned by the conformance scenario for test
accounts, and the contract is `packages/contract/openapi.yaml`

An installation that is not production may turn on **test accounts**. An
administrator describes each one in a single call — a name, the groups it is in,
the claims its tokens carry — and from then on the login screen offers them by
name. Choosing one signs in; nothing is typed.

```mermaid
sequenceDiagram
  autonumber
  participant A as Agent or developer
  participant App as Application
  participant AS as Authorization server
  participant API as Authway API
  A->>API: PUT /test-accounts/viewer {name, groups, claims}<br/>admin key, once
  A->>App: open, sign in
  App->>AS: /oauth2/authorize (ordinary request)
  AS-->>A: login screen ?flow=…
  A->>API: POST /login-flows/{flow}/test-account {key: viewer}<br/>(the button on the screen, or a program)
  API-->>A: next: redirect, redirect_to
  A->>AS: follows redirect_to
  AS-->>App: code → the tokens a person would have
```

## Where it can be on

```mermaid
flowchart TD
  O{"AUTHWAY_TEST_ACCOUNTS_ENABLED"} -->|not set| N["Off: no endpoints, nothing on the screen,<br/>an existing test account cannot sign in"]
  O -->|true| E{"environment"}
  E -->|development, staging| Y["On: capabilities.test_accounts"]
  E -->|production, any other name, or none said| X["The server does not start"]
```

- It is an installation's option, off by default, not a tenant's setting: no
  administrator of a tenant can turn it on where it is off.
- The environments it may be on in are named, so a new or misspelled name is
  refused rather than let through; so is an installation that does not say which
  environment it is, though the default elsewhere is development.
- The option decides at each step, not only when an account is made. Where a
  database that held test accounts is later served with the option off, none of
  them signs in or finishes a sign-in, their open sessions are not reused, the
  token hook refuses their codes and refresh tokens, and what they delegated is
  not in force. An access token already issued lasts to its end.

## What a test account is

It is an account of its own kind, `account_kind: test`, set when it is made and
never changed. A person's account cannot become one, so choosing from the list
never signs in as a real person: this is not impersonation.

| | Person | Automation | Test |
|---|---|---|---|
| Signs in by | what the person set up | a ticket, once | being chosen, where the option is on |
| Session at the authorization server | yes | no | yes |
| Asked for the tenant's documents, consent | yes | no | yes |
| Tokens say what it is | — | `account_kind` | — (`amr` is `["test"]`) |

It behaves as a person's account everywhere an application can look, because
trying the application as a person is what it is for: single sign-on, sign-out,
back-channel logout and refresh all happen. An application that must tell reads
`amr`.

- **Every other way in is refused** — password, emailed link, provider, passkey,
  ticket — and no mail is sent to its address. A provider account with the same
  address is not linked to it.
- **It cannot change itself**: no password, second factor, passkey, provider or
  deletion from inside. Everyone who chooses it shares it, and one of them would
  shut out the others. Only its description changes it.
- **It does not open the account screen, the people page or the console.** There
  it could invite a real person or change the tenant. A session of a test
  account is not reused for them.

## Describing one

`PUT /api/v1/test-accounts/{key}` with the administration key or a console
administrator of the tenant. The key is a short name (`viewer`, `site-admin`)
that the screen, scripts and tests use.

- The body is the whole description: name, address, whether the address counts
  as verified, a note shown on the screen, group names, claims. What it leaves
  out goes back to its default, so a seeding script can run any number of times
  and always ends in the same state.
- Groups are named, not identified, and one that does not exist is made: a
  script need not know ids that differ per installation.
- Permissions themselves are the application's. Authway gives the account what
  it gives anyone — groups and claims — and the application decides from them.
- A tenant has at most 50. An address another account has is refused.
- Its address, when given, is one nobody can have (`.test`, `.invalid`) or one
  the tenant gives accounts to. One somebody may have counts as verified only
  when the description says so: an application may take a verified address for
  the person who has it.

## What is accepted by turning it on

Whoever can open the login screen can sign in as a test account. That is the
point on a developer's machine; on a staging installation reachable from the
internet it means the applications there are open, as a test account, to anyone
who finds them. So real data does not belong behind an installation that has
the option on. Every sign-in and every change to a test account is audited.

## What it does not do

- No token without a sign-in. A program follows the same authorization request
  with the same redirects, so what it tests is what people use.
- No choice of `amr`, and no second factor: an application that requires `mfa`
  is tried with a person's account.
- No people managers: that flag opens a page a test account may not open.
