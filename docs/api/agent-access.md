# Access for an agent

A coding agent or a pipeline that builds your application needs accounts to sign
in as, access tokens to call your API with, and a registered application. A
person allows that once, on the console, for one tenant and for a time. From then
on the agent does it alone, on a production installation too.

`GET /api/v1/capabilities` says `agent_access: true` where it can ask, and
`ticket_exchange: true` where it can get an access token in one call.

| An agent can | It cannot |
|---|---|
| create, change and delete **automation accounts**, and sign in as them | sign in as a person, or see or change a person's account |
| give those accounts groups and claims | create groups, or change who else is in one |
| get an access token of such an account, good for five minutes | get a token that lasts, or a refresh token this way |
| register applications and change those it registered | change others, unless that was allowed as well |
| work in the tenant it was allowed in | reach another tenant, its settings, or the console |

> **Choose the tenant with care.** An agent may give its accounts any group and any
> claim. Whatever your applications allow an administrator group, the agent can do
> in them. For a tenant whose applications hold real data, that is a decision.

## With the command

`authway` is a Node program (22 or later) with no dependencies: install it with
`npm install --global @authway/cli`, or put `npx @authway/cli` where the examples
say `authway`.

```bash
authway connect --url https://api.example.com --name "Build agent"
```

It prints an address and a code and waits. Open the address, compare the code,
pick the tenant and allow. The credential is kept in `~/.authway/credentials.json`
for you alone, and the agent goes on:

```bash
authway account create bot@example.com --group Admins --claim plan=trial
authway api POST /api/v1/clients '{"name":"My app","public":true,"redirect_uris":["http://localhost:5173/callback"],"allowed_origins":["http://localhost:5173"],"grant_types":["authorization_code","refresh_token"],"scopes":["openid","profile","groups"],"access_token_strategy":"jwt"}'
authway token --client <client_id> --account bot@example.com --scope "openid groups"
authway login "<address of the open login screen>" --client <client_id> --account bot@example.com
```

`login` prints the address to send the browser to: the one that opened the login
screen, and no other. A pipeline is given the credential in `AUTHWAY_URL`,
`AUTHWAY_CLIENT_ID` and `AUTHWAY_CLIENT_SECRET`.

## With requests

### 1. Ask

```bash
curl -X POST https://api.example.com/api/v1/agent-access-requests -H "Content-Type: application/json" \
  -d '{"name":"Build agent","permissions":["agent.accounts","agent.clients"],"days":90}'
```

```json
{
  "request_secret": "…",
  "user_code": "BCDF-GHJK",
  "approve_url": "https://console.example.com/agent-access/…",
  "expires_in": 600,
  "interval": 5
}
```

Show the person `approve_url` and `user_code`, and keep `request_secret` to
yourself.

| Permission | |
|---|---|
| `agent.accounts` | Automation accounts: `POST /users` (kind `automation`), `GET`, `PUT` and `DELETE /users/{id}`, their claims, their place in groups, their sign-in tickets. Allowing it turns the tenant's `automation_accounts` setting on |
| `agent.clients` | `POST /clients`, and `GET`, `PUT` and `DELETE` for the ones it registered. An agent sets the name and description, the addresses, the grants of a sign-in, scopes, an `audience` that an application of the tenant already has, and `access_token_strategy` |
| `agent.clients:all` | `GET` and `PUT` for every application of the tenant: name, description, scopes, `audience`, and addresses on localhost for development. Any other address, the grants, the token format and the secret of an application it did not register stay an administrator's |

The owner may allow less than was asked, and for fewer days.

### 2. Collect

```bash
curl -X POST https://api.example.com/api/v1/agent-access-requests/collect -H "Content-Type: application/json" \
  -d '{"request_secret":"…"}'
```

`{"status":"waiting"}` until the person decides, then `refused`, or `approved` with
`credential` — once. It is a [service client](service-clients.md) with an end: get
a token with `client_credentials` as described there, naming the permissions as
its scopes.

### 3. An access token of an account

```bash
# a ticket: single use, two minutes, for one application
curl -X POST https://api.example.com/api/v1/users/<account id>/sign-in-tickets \
  -H "Authorization: Bearer $AGENT_TOKEN" -H "Content-Type: application/json" -d '{"client_id":"<client_id>"}'

# exchanged by that application (a confidential one adds its secret)
curl -X POST https://api.example.com/oauth2/token \
  -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \
  -d subject_token_type=urn:authway:params:oauth:token-type:sign-in-ticket \
  -d subject_token=<ticket> -d client_id=<client_id> -d scope="openid groups"
```

The token says whose it is in its claims — `sub`, and `account_kind: "automation"`,
so an API that must not serve programs can tell. Read them from the token, for an
application registered with `access_token_strategy: jwt`, or by
[introspection](m2m-clients.md); `userinfo` belongs to a sign-in and does not
name the account for this one. To go through the login screen instead, post the ticket to its
flow ([login flows](login-flows.md)).

An application registered before the installation was upgraded to a version with
`ticket_exchange` answers `unauthorized_client` until its registration is brought
up to date ([client management](client-management.md)).

## Ending it

An owner sees the tenant's agents in the console's settings and ends one there, or
with `DELETE /api/v1/tenants/{tenant_id}/service-clients/{id}`. It counts at the
next call, and the accounts it signed in as get no more tokens, refreshed ones
included, until an administrator or another agent asks for a ticket of them. An
access token already issued runs out by itself. The accounts and applications it
made stay. The tenant's audit log has
what each agent did.

Authway.NET has the exchange of step 3 (`ticket_exchange`) and not the approval
(`agent_access`): there the administration key asks for the tickets.
