# The user's own account

An application acts for its signed-in user with the **user's access token** —
the one it received from the authorization server — as a bearer token. These
calls need no admin key. An application that would rather not build these
screens links its users to [the account screen](#the-account-screen) instead. [`packages/contract/openapi.yaml`](../../packages/contract/openapi.yaml)
describes the profile calls (sections 1 and 2) and the two-factor calls
(section 3) under the `account` tag; the sign-out call (section 4) is not part
of that contract.

---

## 1. Reading the profile

```http
GET /api/v1/profile/me
Authorization: Bearer <the user's access token>
```

answers `{ "id", "email", "name", "email_verified", "has_password",
"created_at", "updated_at" }`. `id` is the `sub` of the user's tokens;
`has_password` is false for an account that signs in only by an emailed link
or another provider.

What the answer says about the person follows the scopes the token was granted,
as `userinfo` does: `email` and `email_verified` come with the `email` scope,
`name` with the `profile` scope. A token granted `openid` alone gets the id and
the account facts, not the address or the name.

---

## 2. Deleting the account

```http
DELETE /api/v1/profile/me
Authorization: Bearer <the user's access token>
```

On `200` the account is gone:

- the user's sign-in sessions, consents and every token issued under them are
  ended at the authorization server — the access token used for this call
  stops working, as does any refresh token;
- the account is removed, with what hangs on it — its custom claims,
  accepted terms, delegations and unused email links (what the tenant's audit
  log keeps about it is listed in [What Authway keeps about a user](../data-facts.md#when-an-account-is-deleted));
- [`user.deleted`](webhooks.md#events) is sent, with the user as both
  `resource` and `actor`, so services that keep data about the user can remove
  it. The event carries the user's id (their `sub`) and nothing else.

A deployment offers this when `GET /api/v1/capabilities` answers
`"account_deletion": true`.

### The user must have signed in recently

Deleting an account cannot be undone, so a token from a session that has been
open for days — or a token someone else got hold of — is not enough. The user
must have **signed in within the last 10 minutes**.

Access tokens carry `auth_time`: when the user of the session the token came
from last signed in. Refreshing a token, or getting a new one from a session
that is still open, does not change it; only signing in does.

When it is too old (or unknown), the answer is the step-up challenge of
[RFC 9470](https://www.rfc-editor.org/rfc/rfc9470):

```http
HTTP/1.1 401 Unauthorized
WWW-Authenticate: Bearer error="insufficient_user_authentication", error_description="A more recent sign-in is required", max_age="600"

{ "type": "about:blank", "title": "Unauthorized", "status": 401, "detail": "Sign in again to delete your account.", "code": "insufficient_user_authentication", "max_age": 600 }
```

Send the user through authorization again with that `max_age` — the
authorization server asks them to sign in if their last sign-in is older —
and retry with the token you get back:

```
GET <authorization_endpoint>?client_id=…&response_type=code&scope=openid&max_age=600&…
```

A typical "delete my account" button therefore does:

1. `DELETE /api/v1/profile/me`.
2. On `401 insufficient_user_authentication`: start authorization with
   `max_age` from the answer, exchange the code, then repeat step 1 with the
   new access token.
3. On `200`: discard the tokens you hold and show the signed-out state.

### Other answers

| Status | `code` | Meaning |
|--------|--------|---------|
| `401` | `unauthorized` | No token, or one that is no longer valid |
| `404` | `not_found` | The account no longer exists |
| `409` | `last_operator` | A console account that is the only operator in force; they invite another first |
| `409` | `last_people_manager` | The account is the tenant's only active [people manager](#the-people-page); they name another first |
| `502` | `authorization_server_unavailable` | The sessions could not be ended; **nothing was deleted** — try again |

An administrator deleting a user (`DELETE /api/v1/users/{id}`) ends that
user's sessions and tokens in the same way.

An administrator can also **suspend** a user instead of deleting them
(`PUT /api/v1/users/{id}` with `"active": false`): their sessions end the same
way, and signing in is refused with `403 account_suspended` — after the user
has given the right password or otherwise proved who they are — until the
suspension is lifted (`"active": true`). The account, its connections and
second factor are kept. Access tokens already issued are refused at once by
everything that asks the provider about them — Authway's own endpoints,
userinfo and token introspection; only an API that verifies a JWT access token
itself keeps accepting it until it expires. While suspended, the account is sent
no password reset, sign-in link or verification mail; those requests answer as
they do for an address with no account. A reset link sent before the suspension
is refused with `403 account_suspended` and leaves the password as it was.

When someone else may be signed in to an account, an administrator can **end its
sessions** and leave the account as it is (`DELETE /api/v1/users/{id}/sessions`,
`204`; the console's user list and [the people page](#the-people-page) offer it
as «Sign out everywhere»). Everything a suspension ends has ended, a sign-in on
its way starts over, and the person can sign in again at once. So can whoever
knows the password: when it got out, have it changed as well. What a client may
do while the person is away ([delegation](delegation.md)) is not a session and
goes on until it is revoked. `502 upstream_unavailable` means the sessions may
still be open: ask again.

---

## 3. Two-factor authentication

A user adds an authenticator app (TOTP) as a second factor with the calls
below. A deployment offers them when `GET /api/v1/capabilities` lists `"totp"`
under `mfa`. Each call takes the user's access token and acts on that user
only.

### Turning it on

```http
POST /api/v1/users/mfa/setup
Authorization: Bearer <the user's access token>
```

answers `{ "secret", "otpauth_uri", "qr_image", "issuer", "account_name" }`.
`secret` is the TOTP secret (base32), for typing into an authenticator by
hand; `otpauth_uri` is the same secret as an `otpauth://` URI — show it as a
QR code, or show `qr_image`, the same URI already drawn as a PNG `data:` URL
for an `<img>`. `account_name` is the user's email address. Nothing is turned on yet,
and until it is, each call issues a new secret in place of the previous one.
Once the second factor is on, `setup` answers `409` (`mfa_already_enabled`):
the factor in use is not replaced by a call that needs only the user's token.
To change authenticators, turn it off first.

```http
POST /api/v1/users/mfa/verify
Authorization: Bearer <the user's access token>
Content-Type: application/json

{ "code": "123456" }
```

`code` is the current 6-digit code from the authenticator. On `200` the second
factor is on — every sign-in now asks the user for a code, whether it starts
with a password, an emailed link or another identity provider (`next: mfa`
in the [login flow](login-flows.md#login)) — and the answer is
`{ "recovery_codes": ["ABCD-EFGH-IJKL", …], "message", "sessions_ended" }`:
eight single-use recovery codes. They are shown only here; have the user save
them.

Turning the factor on **ends the user's other sessions**, and the tokens
issued in them: they were opened on one factor, and whoever held one would
otherwise keep the account past the second. Applications signed in on those
sessions are told (back-channel logout). The session of the request stays —
its user has just given a code and is looking at the recovery codes.
`sessions_ended` says what happened:

| `sessions_ended` | |
|---|---|
| `others` | Every other session of the user has ended; the token used here still works |
| `all` | Every session has ended, **this one too**: the access token did not say which session it came from (it was issued before sessions were named in tokens). Show the recovery codes from this answer, then send the user to sign in again |
| `none` | The factor is on, but the sessions could not be ended (the authorization server did not answer). The user can sign out everywhere themselves |

A refusal is problem details with a `code`, like every other call ([Errors](errors.md)):

| `code` | Status | When |
|---|---|---|
| `mfa_already_enabled` | 409 | `setup` or `verify` while the factor is on |
| `mfa_not_set_up` | 409 | `verify` before `setup` |
| `invalid_code` | 400 | `verify` with a code that is not current, or already used |
| `mfa_code_required` | 403 | Turning the factor off or regenerating recovery codes without proof |
| `mfa_not_enabled` | 409 | Turning off or regenerating while the factor is off |

### Status

```http
GET /api/v1/users/mfa/status
Authorization: Bearer <the user's access token>
```

answers `{ "enabled", "enabled_at", "recovery_codes_left" }`. `enabled_at` is
left out while the second factor is off.

### Recovery codes

```http
POST /api/v1/users/mfa/recovery/regenerate
Authorization: Bearer <the user's access token>
Content-Type: application/json

{ "code": "123456" }
```

replaces the user's recovery codes with eight new ones and answers
`{ "recovery_codes": […], "message" }`. The earlier codes stop working.
`code` is proof of the second factor: a current code from the authenticator,
or an unused recovery code (which is used up). Without it the answer is `403`
(`mfa_code_required`).

### Turning it off

```http
DELETE /api/v1/users/mfa
Authorization: Bearer <the user's access token>
Content-Type: application/json

{ "code": "123456" }
```

`code` is proof of the second factor, as for regenerating recovery codes: a
current authenticator code or an unused recovery code. The user's token alone
is not enough — it is one factor, and must not be able to remove the other.
Without valid proof the answer is `403` (`mfa_code_required`), and repeated
wrong codes are rate limited like failed sign-ins.

On `200` (`{ "message" }`) the second factor is off, and the secret and the
recovery codes are removed. To turn it on again, start from `setup`.

### When the authenticator and the recovery codes are lost

```http
DELETE /api/v1/users/{id}/mfa
Authorization: Bearer <the admin key>
```

An administrator turns the second factor off — in the console, on the user's
row. Nothing proves here that the person asking is the owner of the account, so
make sure of it another way first. The account's sessions end (whoever has the
lost phone may be signed in on it), its owner is told by email at a verified
address unless the account is suspended, and it signs in
with its first factor alone until they set up another authenticator.

| Status | `code` | Meaning |
|--------|--------|---------|
| `204` | | Turned off |
| `409` | `mfa_not_enabled` | The account has no second factor |
| `502` | `upstream_unavailable` | The sessions could not be ended, so nothing was turned off; try again |

It takes the admin key or a console account; a service
credential cannot make this call.

### Other answers

| Status | `code` | Meaning |
|--------|--------|---------|
| `400` | `invalid_request` | The body could not be read as JSON |
| `401` | `unauthorized` | No token, or one that is no longer valid |
| `500` | `internal_error` | The call failed for a reason the caller cannot act on |

---

## 4. Changing the password

```http
POST /api/v1/users/password
Authorization: Bearer <the user's access token>
Content-Type: application/json

{ "current_password": "…", "new_password": "…" }
```

An account with a password proves it with `current_password` — a token alone
does not change it. An account without one (`has_password: false`) leaves
`current_password` out and sets its first password; for that the user must
have signed in recently, as for [deleting the account](#the-user-must-have-signed-in-recently),
and the token must have been issued to the [account screen](#the-account-screen)
(`403 account_application_required` for any other application's): a first
password is a new way to sign in, and an application that holds a token for the
user must not choose one for them. The new password follows the tenant's rule.

On `200` the answer is `{ "message", "sessions_ended" }`: the user's other
sessions — every device, every application — have ended, with the tokens
issued in them, and applications that registered a `backchannel_logout_uri`
are told. `sessions_ended` is `others` (this session stays), `all` (the token
named no session, so this one ended too — sign the user in again) or `none`
(they could not be ended; the password is changed all the same). The webhook
event is `user.password_changed`.

| Status | `code` | Meaning |
|--------|--------|---------|
| `400` | `invalid_current_password` | The current password is not correct. Repeated ones are limited like failed sign-ins (`429`) |
| `400` | `password_too_short` / `password_too_long` | The new password breaks the tenant's rule; `min_length` says the least |
| `400` | `password_breached` | The new password is in a known data breach — only where `capabilities.breached_password_check` is true; ask for a different one |
| `400` | `invalid_request` | No `new_password` |
| `401` | `insufficient_user_authentication` | Setting a first password needs a recent sign-in — sign in again with `max_age` and retry |
| `403` | `account_application_required` | Setting a first password with a token that was not issued to the account screen |
| `401` | `unauthorized` | No token, or one that is no longer valid |

The [account screen](#the-account-screen) offers this.

---

## 5. Connected sign-in providers

```http
GET /api/v1/users/connections
DELETE /api/v1/users/connections/{connection}
Authorization: Bearer <the user's access token>
```

`GET` answers `{ "connections": [ { "id", "provider", "email", "linked_at" }, … ] }`
— the provider accounts that sign in to this one, oldest first, one entry for
each (an account may sign in with several, at one provider or at several;
`email` is the address the provider reported when it was linked). `DELETE`
ends a link: that provider account then reaches an account only as a new one
would, by an address the provider has verified. `{connection}` is the `id`
from the list or, when the account signs in with one account at a provider,
that provider's name. It is the way out of a link the user did not mean, and
of the refusal "linked to another account" when they sign in with a different
account at that provider.

| Status | `code` | Meaning |
|--------|--------|---------|
| `401` | `insufficient_user_authentication` | Removing a link needs a recent sign-in — sign in again with `max_age` and retry |
| `404` | `not_connected` | The account has no such link, or is not linked to that provider |
| `409` | `several_connections` | A provider's name was given and the account signs in with several accounts there — name the one by its `id` |
| `409` | `last_sign_in_method` | It is the account's only way to sign in (no password, no other link) — set a password first |

The [account screen](#the-account-screen) offers this.

### Adding another provider account

```http
GET  /api/v1/users/connections/available
POST /api/v1/users/connections/{provider}/link
GET  /api/v1/users/connections/link/{ticket}          (a page navigation)
POST /api/v1/users/connections/link/complete
```

A signed-in user adds a provider account — a second Google account, say, or a
GitHub one — to their own account, whatever address it has. `available` lists
the providers the user's client offers. `POST …/{provider}/link` (a recent
sign-in is needed) answers a one-time `url` that the browser **navigates** to:
it goes to the provider and, when the provider has answered, back to the
account screen with `?link=<result>`. The screen then sends
`{ "result": "<result>" }` to `…/link/complete` with the user's token, and that
is when the account is linked. A result works once, for ten minutes, and only
for the user it was started for — a link begun from someone else's address and
followed in this browser is refused (`403 forbidden`). When it did not work the
screen is returned with `?link_error=<reason>` (`invalid_request`,
`provider_unavailable`, `provider_failed`, `server_error`).

| Status | `code` | Meaning |
|--------|--------|---------|
| `401` | `insufficient_user_authentication` | Needs a recent sign-in — sign in again with `max_age` and retry (at the start and at the end) |
| `404` | `provider_unavailable` | The user's client does not offer that provider |
| `400` | `invalid_request` | The result is missing, expired or already used |
| `403` | `forbidden` | The result was started for another account |
| `409` | `linked_to_another` | That provider account already signs in to another account in the tenant — remove it there first |

The address the provider reports is kept with the link (`email` in the list);
the account's own address and its verification stay as they are.

---

## 6. Passkeys

```http
GET    /api/v1/users/passkeys
POST   /api/v1/users/passkeys/register/begin
POST   /api/v1/users/passkeys/register/finish
DELETE /api/v1/users/passkeys/{id}
Authorization: Bearer <the user's access token>
```

A passkey lets the user sign in with the fingerprint, face or screen lock of a
device instead of a password ([sign-in](login-flows.md#post-apiv1login-flowsflowpasskeybegin-and-finish)).
It is a key pair the device keeps; Authway keeps the public half. An account
may have several, and a user of several tenants registers one in each: a
passkey signs in to the tenant it was registered in and no other.

**These calls take a token issued to the [account screen](#the-account-screen)
only** (`403 account_application_required` for any other application's): a
passkey is a way to sign in, and an application that holds a token for the user
must not be able to add one — a program can write the browser's answer itself,
which the browser is what prevents on the account screen.

`GET` answers `{ "passkeys": [ { "id", "name", "created_at", "last_used_at",
"synced" } , … ] }`, oldest first. `synced` is whether the device backs the
passkey up to the user's other devices. The credential itself is not shown.

Registering takes two calls and the browser between them:

1. `POST …/register/begin` (a recent sign-in is needed) answers
   `{ "ceremony_id", "options" }`. `options` is the
   [`PublicKeyCredentialCreationOptions`](https://www.w3.org/TR/webauthn-3/#dictdef-publickeycredentialcreationoptionsjson)
   in its JSON form: pass it to `PublicKeyCredential.parseCreationOptionsFromJSON()`
   and then to `navigator.credentials.create()`. It asks for a discoverable
   credential with user verification, and names the account's passkeys so a
   device that holds one is not offered a second.
2. `POST …/register/finish` with `{ "ceremony_id", "name", "credential" }`,
   `credential` being the result's `toJSON()`. `name` is what the user calls it
   (at most 100 characters; "Passkey" when empty). A ceremony lasts five
   minutes, works once, and only for the user it began for.

`DELETE` removes a passkey (a recent sign-in is needed).

| Status | `code` | Meaning |
|--------|--------|---------|
| `403` | `account_application_required` | The token was not issued to the account screen |
| `404` | `passkeys_unavailable` | This deployment has no passkeys — the login screen's address is an IP address, or the relying party id does not cover it ([configuration](../../CONFIGURATION.md#passkeys)) |
| `401` | `insufficient_user_authentication` | Needs a recent sign-in — sign in again with `max_age` and retry |
| `400` | `ceremony_expired` | The ceremony is unknown, used, expired or another user's — start again |
| `400` | `passkey_rejected` | The answer was not accepted (wrong origin, challenge or relying party, or the device did not verify the user) |
| `409` | `passkey_already_registered` | That credential is already registered in the tenant |
| `409` | `last_sign_in_method` | It is the account's only way to sign in (no password, no linked provider account, no other passkey) — set a password first |
| `404` | `not_found` | The account has no such passkey |

The [account screen](#the-account-screen) offers this.

---

## 7. Signing out everywhere

```http
POST /api/v1/logout
Authorization: Bearer <the user's access token>
```

ends every session of the user at the authorization server — on every device
and for every application — together with their remembered consents and the
tokens issued under them. The access token used for this call stops working,
as does any refresh token. Applications that registered a
`backchannel_logout_uri` are
[told](../FEATURES.md#telling-other-applications-about-a-logout).

On `200` the answer is `{ "success": true, "message" }`; discard the tokens
you hold. The user is always the one the token belongs to — the body cannot
name another.

This is an API call, not a browser redirect: it takes no body, answers JSON
and sends the browser nowhere — where the application goes next is its own to
decide. To sign the user out through the browser instead, send it to the
authorization server's `end_session_endpoint`
([logout flow](login-flows.md#logout)), which checks the address it returns to
against the client's registered `post_logout_redirect_uris`.

| Status | Meaning |
|--------|---------|
| `401` | No token, or one that is no longer valid |
| `500` | `internal_server_error` — the sessions could not be ended; try again ([problem details](errors.md)) |

The [account screen](#the-account-screen) offers this.

### Where the user is signed in

```http
GET /api/v1/users/signed-in-devices
Authorization: Bearer <the account screen's access token>
```

```json
{ "devices": [
  { "browser": "Chrome", "system": "Windows", "signed_in_at": "2027-01-02T09:30:00Z", "current": true },
  { "browser": "Safari", "system": "iPhone", "signed_in_at": "2026-12-20T22:10:00Z", "current": false }
] }
```

Each browser once, for as long as something given there still works: this one first,
then the latest sign-in. An application installed on a device is listed by the
browser it opened to sign in, and stays when that browser signs out, as the
application does. `browser` and `system` are empty, and `signed_in_at`
is absent, where they are not known. There is no IP address and no place: a list
that names them is read as more exact than it is. One entry cannot be ended by
itself; signing out everywhere ends them all.

It is offered where `GET /api/v1/capabilities` says `signed_in_devices: true`, and
to the account screen only (`403 account_application_required`): an
application has no need to know what else its user is signed in on.

---

## 8. Changing the address

A person moves their account to another email address on the account screen. The
account stays the same one: `sub`, passkeys, linked providers, groups and claims
are untouched, and `email` changes. Offered where `GET /api/v1/capabilities` says
`email_change: true` **and** the tenant's setting `email_change` is `on` (it is
`off` until a tenant owner turns it on: an application that finds people by
`email` would take the person for a new one).

| Call | What it does |
|------|--------------|
| `GET /api/v1/users/email-change` | `{ "email", "allowed", "proposed", "pending" }`: whether the person may choose an address, the one [an administrator proposes](#an-administrator-proposes-the-address) and the change that waits for its code (each `null` when there is none) |
| `POST /api/v1/users/email-change` with `{ "email" }` | Mails a code to the new address: `{ "email", "expires_at" }`. The code works for 15 minutes and five tries |
| `POST /api/v1/users/email-change/confirm` with `{ "code" }` | Moves the account: `{ "email", "sessions_ended" }`, as for [a password](#4-changing-the-password) |
| `DELETE /api/v1/users/email-change` | Withdraws the change that waits: `204` |

They take a token issued to the [account screen](#the-account-screen) only, and
sending a code needs a [recent sign-in](#the-user-must-have-signed-in-recently).
The answer is the same when another account has the new address; its owner is told
by mail, which carries no code.

For seven days nobody else can have the old address, by invitation, sign-up or
otherwise (`409 address_held`). It gets a mail with a link to
`{login screens}/undo-email-change?token=…`. The page asks first, then calls
`POST /api/v1/email-changes/undo` with `{ "token" }`: the account has the old
address again, every session is over, the password and what was added since the
week before the change (passkeys, linked providers, a second factor, delegations)
are removed, and a password reset is mailed. The answer is
`{ "email", "reset_mailed", "sessions_ended" }`; `sessions_ended` is `none` when a
session opened in that moment may go on.

| Status | `code` | Meaning |
|--------|--------|---------|
| `400` | `address_unchanged` | The account has this address already |
| `400` | `address_not_allowed` | The tenant would let nobody have an account with it |
| `400` | `invalid_code` | The code is wrong, or had five wrong tries |
| `400` | `invalid_token` | The link to undo was used, or the change is more than a week old |
| `401` | `insufficient_user_authentication` | Sign in again with `max_age` and retry |
| `403` | `email_change_off` | The tenant does not let people change it, and no administrator proposed this address |
| `403` | `account_application_required` | The token was not issued to the account screen |
| `409` | `no_email_change` | No change waits in this session |
| `409` | `address_held` | The account moved away from this address within the week: use the link its mail has |
| `409` | `address_unproved` | Nobody has proved the address the account has: its mailbox may be someone else's. Signing in once with an emailed link proves it |
| `409` | `address_taken` | Another account took the address while the code was on its way |
| `429` | `too_many_requests` | Five codes in 15 minutes |

The webhook event is `user.email_changed`, for the change and for its undoing.

### An administrator proposes the address

For a person whose address the company changed, or whose old mailbox is gone. It
does not depend on the tenant's setting. An administrator starts the change and
cannot finish it, because whoever can move an account alone can take it: the
person finds the address on the account screen for seven days, and sends and
enters the code as above. The console has it in the dialog that edits a user.

| Call | What it does |
|------|--------------|
| `GET /api/v1/users/{id}/email-change` | `{ "email", "email_verified", "proposed", "held" }`: the address, the one proposed (`null` when none is) and those the account left that are still held |
| `POST /api/v1/users/{id}/email-change` with `{ "email" }` | Proposes the address in the place of one proposed before, and answers as `GET` does |
| `DELETE /api/v1/users/{id}/email-change` | Withdraws what is proposed: `204` |
| `DELETE /api/v1/users/{id}/held-addresses/{held}` | Frees a held address before its seven days are over: `204` |

They take the admin key or a console account, no service
credential. As both agreed, the mail to the old address has no link to undo the
change, and only such an address can be freed (`undoable: false`); one a person
left by themselves is `409 address_undoable`.

An `automation` account has nobody to ask: `POST` gives it the address at once,
unverified as at its creation, and its sessions end. The address of a test account
is part of its description (`403 not_allowed`).

Besides the codes above, `POST` answers `409 address_taken` when another account
has the address, `409 address_held` while it is held for any account, and `409
address_unproved` for a person whose own address nobody has proved: delete that
account and invite the person at the new address.

---

## The account screen

Authway hosts a page where a signed-in user manages their own sign-in —
turning two-step verification on and off, renewing recovery codes,
changing (or setting a first) password, changing their email address where the
tenant allows it, adding and removing passkeys,
removing the link to a sign-in provider, seeing where they are signed in and
signing out of every device. Link to it from your application:

```
{login screens}/account?client_id=<your application's client_id>
```

The page signs the user in to their tenant's **account screen client**, a
public client Authway registers for the tenant the first time one of its
users arrives (no consent screen; a user with a session signs in without
seeing anything). It offers a way back to your application — the
`client_uri` you registered for it. Behind the page is
`GET /api/v1/account-entry?client_id=…`, which answers with that client and
your application's name and `client_uri`.

The administration API lists the account screen client with `system: true`
and refuses to change or delete it (`409 system_client`); it is removed with
the tenant.

---

## The people page

A page for the person in a company who looks after its people: they invite,
suspend and delete the tenant's other people, sign them out everywhere, send a password reset, and choose
who else may. Link to it from your application:

```
{login screens}/people?client_id=<your application's client_id>
```

Who may use it is a mark on the account, a **people manager**. It gives no
access to the console and says nothing about what the person may do in your
application. An administrator names the first one, in the console or with
`PUT /api/v1/users/{id}` and `"people_manager": true`; managers name others on
the page. The claim `people_manager: true` in the ID token and at `userinfo`,
present only for a manager, tells your application whether to show the link.

- The page signs in as the account screen does. Its API (`/api/v1/people`) takes
  the account screen's token only: a manager's token your application holds is
  `403 account_application_required`.
- Everything is held to the manager's own tenant. Accounts programs operate are
  not listed.
- The last active manager stays: suspending, deleting or unmarking them there,
  or deleting their own account, is `409 last_people_manager` until another is
  named. An administrator is not held to this.
- Deleting a person, changing who manages people and putting someone in a group need a recent sign-in.
- People who [asked for an account](../FEATURES.md#approving-who-signs-up) come
  first in the list; the manager approves or refuses each.
- Each act is in the tenant's audit log with the manager as the actor.
- The page shows the [groups](groups.md) a person is in. A manager changes them
  only where the tenant's setting `people_managers_edit_groups` is on (console:
  Settings); it is off by default, since an application may give a group a great
  deal. A group that carries a [role of an application](application-roles.md) is
  not for them to add to (`403 group_carries_roles`): giving roles is an
  administrator's, who can [open such a group](application-roles.md#3-giving-a-role)
  to them.
- An installation that sends no mail shows the manager the invitation's link
  once, to hand over. An account made from such a link has
  `email_verified: false`: nobody proved the address.
- In an installation with administrators (next section) an administrator uses the
  page too, and their account is out of a manager's reach (`403
  administrators_account`).

## The settings of an installation

A company that installed Authway.NET decides for itself, on a page, what its
organization is called, where its mail goes out, how new people get in, and who
may decide it:

```
{login screens}/settings?client_id=<your application's client_id>
```

Offered when `capabilities.installation_settings` is true. In the central edition
these are settings of a tenant, changed in the console.

Who may use it is a mark of its own on the account, an **administrator**, apart
from the mark of a people manager: whoever decides where mail goes out could read
a password reset on its way. Whoever holds the server names the first one with the
administration key, and one more should none be able to sign in:

```http
PUT /api/v1/users/{id}
Authorization: Bearer <admin key>

{ "administrator": true }
```

Administrators name others on the page. The last active one cannot be suspended,
deleted or removed (`409 last_administrator`). An administrator looks after the
people as well, and carries the claim `people_manager: true`.

- **Mail** goes out through the connection the server is configured with, through
  a mail server the administrator enters, or not at all; what the page chose wins
  over the server's configuration. Saving sends a test message to the
  administrator's own address, and when the mail server does not take it nothing
  changes. A stored password is never shown again, and is asked for anew when the
  server, the port, the encryption or the user changes.
- **How new people get in** is the tenant's sign-up policy: invited people only,
  or the company's domains, at once or after a manager's approval. Without mail
  nobody can prove an address, so there are invitations only.
- **A recovery link** lets someone back in who forgot their password where no mail
  is sent. An administrator makes it on the people page
  (`POST /api/v1/people/{id}/recovery-link`) and hands it over. It works once, for
  24 hours, and ends sooner when whoever made it stops being an active
  administrator or the installation begins to send mail. Using it removes the password, the passkeys and the second factor,
  ends every session and leaves the address unproved
  (`email_verified: false`). The person sees on the account screen who made it and
  whether it was used.
- Mail, administrators and recovery links need a recent sign-in. Every change is
  in the audit log by the names of the settings, without their values.

The API is `/api/v1/installation`, for the account screen's token only.
