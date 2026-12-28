# Console accounts

The administration API takes two kinds of credential:

| Credential | Administers |
|---|---|
| The deployment's admin key (`AUTHWAY_ADMIN_API_KEY`) | every tenant |
| A **console account's** access token | what its memberships say |

A tenant's service credential (see [Service clients](service-clients.md)) is a
third, for the few routes that take one, and administers its own tenant.

## What a console account is

A console account is an ordinary user of one tenant, the **system tenant**.
It signs in the way any user does — password, second factor, providers,
invitation, suspension all apply — through an application registered in the
system tenant with the audience `urn:authway:console`
(`access_token_strategy: jwt` is recommended). The administration API takes
the access token that application receives:

```
Authorization: Bearer <the console account's access token>
```

A token is taken only when all of these hold; otherwise it is answered as any
token the API does not know (`401`):

- the authorization server says it is active, and it was issued to a user,
  not to a client for itself;
- its audience includes `urn:authway:console` — a token the same account holds
  for another application of the system tenant administers nothing;
- its `tenant_id` is the system tenant.

A token a client holds to act for the user (it names the client in `act`) is
refused with `403 delegated_token`. An account with no membership is refused
with `403 no_console_access`.

## Memberships

| Role | Tenant | May |
|---|---|---|
| `operator` | none | the platform's actions on every tenant — creating, turning off and on, deleting, its settings, who administers it — and a tenant's contents through [support access](#support-access) |
| `owner` | one | everything in the tenant, its settings (`PUT /api/v1/tenants/{id}` — except turning it off or on), its service credentials, its audit-log purge, and who administers it |
| `admin` | one | the tenant's applications, users, invitations, webhooks, delegations, documents, claims and audit records |

One role per account and tenant; giving another replaces it. The system
tenant itself takes no `owner` or `admin`: its users are the console
accounts, and whoever could change them could take an operator's account —
only operators administer it.

```
PUT /api/v1/console/memberships
{ "user_id": "<a user of the system tenant>", "tenant_id": "<tenant>", "role": "admin" }
```

`tenant_id` is left out for the operator role. An operator gives any role; an
owner gives roles in its tenant. `GET /api/v1/console/memberships` lists the
memberships of the tenants the caller administers (`?tenant_id=` narrows it),
each with its account's address, name and whether it is in force (`account`);
`DELETE /api/v1/console/memberships/{id}` removes one, at once. A console
account cannot remove the last operator in force, nor suspend or delete that
account, its own included (`409 last_operator`), nor can a service credential of
the system tenant; the admin key can. `GET
/api/v1/console/me` answers who the caller is and its memberships — what a
console offers to pick from.

## Which tenant a call is about

The server decides, not the caller:

- A tenant outside what the caller administers is answered as one that does
  not exist — `404 not_found` — wherever the request names it: the
  `X-Tenant-ID` header, the `tenant_id` query parameter, a path, or a request
  body.
- A caller that administers one tenant and names none acts on that tenant.
  A caller that administers several names one on a call about a tenant (a
  list, a creation), or the call is refused with `400 tenant_required`; a
  call about one resource (`/api/v1/clients/{id}`, …) needs no tenant named —
  the resource's own tenant must be one the caller administers. Only a caller
  that administers every tenant may name none on a list call and see every
  tenant's rows.
- Creating or deleting a tenant, turning one off or on, choosing the system
  tenant and synchronising every client with the authorization server are an
  operator's: anyone else gets `403 insufficient_scope`. So are an owner's
  operations for an `admin`.
- `GET /api/v1/tenants` lists the tenants the caller administers — every
  tenant for an operator.

## Support access

An operator's account does not reach into a tenant as a matter of course. A
call about a tenant's contents — its users, applications, invitations,
webhooks, audit log, service credentials and the rest — is answered
`403 support_access_required` unless the operator holds open **support
access** to that tenant. A tenant role the operator's account also holds does
not count: giving roles is the platform's own, and an operator could give
itself one.

```
POST /api/v1/console/support-access
{ "tenant_id": "<tenant>", "reason": "ticket 1234 — sign-in fails for one user" }
→ 201 { "support_access": { "id", "tenant_id", "reason", "started_at", "expires_at", … } }
```

- It lasts an hour. Starting again opens a new entry with its own reason —
  an entry is not extended.
- The tenant's audit log records `support_access.started` (who, the reason,
  when it ends), `support_access.ended` (`ended_by`: `operator`, or
  `expired` within a quarter hour of its end), and on everything the operator
  changes meanwhile the `support_access_id`. Its administrators see who
  entered, when and why.
- `GET /api/v1/console/support-access` lists the caller's open entries;
  `DELETE /api/v1/console/support-access/{id}` ends one.
- Signing out of the console ends what the account holds open.
- Only an operator's console account opens it. The admin key reaches every
  tenant without it, and gets `403 console_account_required`.

## Setting it up

1. Give the deployment the console's address, `AUTHWAY_APP_CONSOLE_URL`
   (for example `https://admin.example.com`, or `https://auth.example.com/console`
   where the console is served under a path). It takes several, separated by
   commas, when the console is served at more than one address: a sign-in
   returns to the address it began at, and each address's origin is admitted
   to the API as one of the deployment's own. At a login domain the system
   tenant has proved, the console's sign-in screen opens at that domain
   (see [Login domains](../LOGIN_DOMAINS.md)). The console's application is
   then Authway's own: the first time the console asks
   (`GET /api/v1/console/entry`), Authway registers a public client in the
   system tenant — sign-in returns to `<console>/callback`, no consent screen,
   access tokens for the audience `urn:authway:console`, no refresh token —
   and keeps its addresses at the configured ones. Like the account screen's
   client it cannot be changed or deleted through the administration API
   (`409 system_client`). Without the address nobody signs in to a console.
2. Invite the first operator, with the admin key:

   ```
   POST /api/v1/console/invitations
   { "email": "you@example.com", "role": "operator" }
   ```

   The first call makes the system tenant ("Authway console", slug `console`)
   where none was chosen; to have another, choose it before with
   `PUT /api/v1/console/system-tenant` and `{ "tenant_id": "…" }`. The system
   tenant can be replaced only while no account of it holds a membership
   (`409 system_tenant_in_use`), and it cannot be turned off or deleted
   (`409 system_tenant`).
3. Everyone else the same way, by the admin key or an operator: with `owner` or
   `admin` and a `tenant_id`, whoever is invited administers that tenant.

Accepting the invitation — with a password, a provider or a sign-in link —
makes the account and gives it the role. An address that has an account already
is given the role at once (`200` with the membership), if the account is a
person's, in force, and has proved the address (`409 account_not_eligible`
otherwise). Asking again replaces an invitation that is still open, so ask again
when a mail did not arrive. An invitation an operator sent gives no role once
that operator is suspended or an operator no more; the account it made then
administers nothing until it is given one.

`GET /api/v1/console/invitations` lists the open invitations that would still
give their role, `POST /api/v1/console/invitations/{id}/resend` mails one again
and `DELETE /api/v1/console/invitations/{id}` takes it back; all are the
platform's, with no support access to the system tenant. The console does all of
this on its page «Who administers» (`/administrators`), linked from the list of
tenants; an owner finds the administrators of their tenants there.

When no operator can sign in, the admin key is the way back in: invite again,
another address if need be. The system tenant's own rule about who may be
invited (`invite_scope`) applies to these invitations too.

Changes to memberships and the system tenant are recorded in the audit log
(`console.membership_set`, `console.membership_removed`,
`console.system_tenant_set`), with the console account as the actor of what
it does.
