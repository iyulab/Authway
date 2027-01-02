# Calling another API for the person who is using a service

**Question:** how does a service call another API with what the person using it may
do, and why is a token somebody found no use for that?
**Level:** L3 · **Baseline:** `6fe32d7` (`apps/central/api/pkg/delegation`) · **Source:** this page; how
to use it is in `docs/api/token-exchange.md`

```mermaid
sequenceDiagram
  participant P as Person's application
  participant A as Service A
  participant T as Token endpoint (Authway)
  participant E as Authorization server
  participant B as API B
  P->>A: call, access token for A
  A->>T: exchange it for B, as A's client
  T->>E: is this A's client? whose token is it?
  T->>T: for A? a person's? still signed in?
  T->>E: signed assertion: the person, for A's client
  E->>T: token hook: may it be issued now?
  T-->>E: yes; the actor is A
  E-->>A: access token for B, five minutes
  A->>B: call, access token for B
```

## What always holds

- **The token came to the service.** Its `aud` names a resource server the
  administrator said the client is (`exchanges_tokens_for`). A token for anything
  else exchanges to nothing, whoever presents it. The list is the client's own and
  not taken from the application it belongs to: a service credential may change that
  one.
- **An administrator said so.** The person is not asked, so nobody else can turn it
  on or widen it: not a service credential, not an agent — which changes neither the
  scopes nor the APIs of such a client — and not a metadata document. Turning it on and
  off, and a change of the APIs, is in the audit log. The token
  exchange grant alone stays what it was, for what a person delegated.
- **Never more than the person gave.** Scopes are those the presented token and the
  client both have, one resource server for one token, no refresh token.
- **No chain.** A token that has an actor is not exchanged, so a token cannot be kept
  alive by exchanging it again and again. What is issued lasts five minutes, even
  when the presented token ends before.
- **It ends with the sign-in.** A person who signed out, is suspended or whose
  application was turned off gets no more tokens, also when the presented token was
  missed and still works: the sign-in is looked up, not only the token. What was
  exchanged before ends with its five minutes.
- **A person's, not a program's.** The new token does not say that an account is a
  program's, so those are refused; they have tickets
  ([agent-access.md](agent-access.md)).

The client is authenticated before anything is answered about the token. When the
authorization server is about to issue, everything but whether the presented token
itself still works is asked again. What cannot be read is an error and not a refusal:
the service would take that for the end of the sign-in.

## What the token says

`sub` the person, `act.sub` the client, `tenant_id`. Not when or how the person signed
in: API B would take it for a sign-in of its own. Not their roles or groups: the one
who calls is a program. The account screen's API refuses a token with an actor.

## Left out

Authway.NET does not offer it. An exchange that a person is asked about is
delegation (`docs/api/delegation.md`).
