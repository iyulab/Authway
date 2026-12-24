# Test accounts

An application looks different to someone who may only read and to someone who
administers it. On a development installation you say once who those people are,
and from then on the login screen offers them by name: choosing one signs in, with
no mailbox and no password. A coding agent can do all of it with a few requests.

**Never on a production installation.** Anyone who reaches the login screen can
sign in as a test account, so keep nothing real where they are on.

## 1. Turn them on

```bash
AUTHWAY_TEST_ACCOUNTS_ENABLED=true     # default: off
AUTHWAY_APP_ENVIRONMENT=development    # or staging; with any other name, or none, the server does not start
```

Authway.NET reads the same from its own settings: `Authway__TestAccounts__Enabled=true`
with `ASPNETCORE_ENVIRONMENT` set to `Development` or `Staging`.

`GET /api/v1/capabilities` then says `test_accounts: true`. Where it does not, the
calls below answer 404.

## 2. Describe the accounts

With the admin key, in the tenant of the application:

```bash
curl -X PUT http://localhost:8080/api/v1/test-accounts/viewer \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" -H "X-Tenant-ID: <tenant-id>" \
  -H "Content-Type: application/json" \
  -d '{"name": "Vera Viewer", "note": "Reads only", "claims": {"role": "viewer"}}'

curl -X PUT http://localhost:8080/api/v1/test-accounts/admin \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" -H "X-Tenant-ID: <tenant-id>" \
  -H "Content-Type: application/json" \
  -d '{"name": "Ada Admin", "groups": ["Site admins"], "claims": {"role": "admin"}}'
```

| Member | Left out |
|---|---|
| `name` | required |
| `email` | `<key>@test-accounts.invalid`, an address that never resolves. Another is one under `.test` or `.invalid`, or one the tenant may invite. No mail is sent to any test account |
| `email_verified` | `true` for an address under `.test` or `.invalid`, `false` for one somebody may have |
| `note` | nothing; shown with the account on the login screen |
| `groups` | none. [Groups](groups.md) by name; one the tenant does not have is made |
| `claims` | none. The [claims](claims.md) stored for the account. Authway.NET stores none for anyone (`capabilities.custom_claims` is `false`) and refuses them here: tell the accounts apart by `groups` |

The body is the whole description: send it as often as you like, and what it leaves
out goes back to the default. Keep the calls in the script that prepares your
installation. `GET /api/v1/test-accounts` lists them;
`DELETE /api/v1/test-accounts/{key}` deletes one with its sessions. A tenant has
at most 50.

## 3. Sign in

**In a browser** — start the application's ordinary sign-in and press the account's
button on the login screen. A program finds it by its name or by its key:

```js
await page.goto('http://localhost:5173')
await page.getByRole('button', { name: 'Sign in' }).click()   // your application's button
await page.locator('[data-test-account="viewer"]').click()
await page.waitForURL('http://localhost:5173/**')
```

**By request** — the login screen's address ends in `?flow=…`. Post the key there
and take the browser to the answer's `redirect_to`:

```bash
curl -X POST http://localhost:8080/api/v1/login-flows/<flow>/test-account \
  -H "Content-Type: application/json" -d '{"key": "viewer"}'
# {"next":"redirect","redirect_to":"…"}
```

To change to another account, sign out of the application, or start its sign-in
with `prompt=login`.

## What it is like

- The application receives the tokens a person would have, with `amr`
  `["test"]`. The session, consent and the tenant's terms are as for a person.
- A test account is signed in to by being chosen, and in no other way: no
  password, mail link, provider or ticket.
- It never opens the account screen, the people page or the console.
- It cannot change itself: setting a password, a second factor, a passkey or a
  provider, and deleting the account, answer 403 `test_account_not_allowed`.
- Turning the option off ends the login screen's offer. The sessions, refresh
  tokens and delegations of test accounts are not used again; an access token
  already issued lasts until it expires.
