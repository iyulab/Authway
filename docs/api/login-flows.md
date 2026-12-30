# Login, Consent and Logout Flows

How a login screen talks to Authway. The bundled login UI uses exactly this
contract; a custom screen can replace it without knowing anything about the
authorization server behind it.

The machine-readable description — including the email verification,
password reset and invitation endpoints the account screens use — is
[`packages/contract/openapi.yaml`](../../packages/contract/openapi.yaml)
(OpenAPI 3.1). The conformance suite checks every answer against it.

## Flow ids

The authorization server sends the browser to the API, which opens a screen
of the login UI with an opaque **flow id**:

| Authorization server sends the browser to | API opens |
|---|---|
| `GET /login?login_challenge=…` | `<login UI>/login?flow=<id>` |
| `GET /consent?consent_challenge=…` | `<login UI>/consent?flow=<id>` |
| `GET /logout?logout_challenge=…` | `<login UI>/logout?flow=<id>` |
| `GET /device?device_challenge=…` | `<login UI>/device?flow=<id>` (and `user_code`, when the device's link carried it) |

A flow that needs nothing from the user never opens a screen: when the browser
already has a session the client can use, or there is no consent to ask for,
the API settles the flow where the authorization server sent the browser and
sends it straight back. A screen is opened only to show something — and it
still asks first (`GET …-flows/{flow}`), because the answer may have become
"go on" by the time it loads.

A screen treats the flow id as opaque: it only ever passes it back, URL-encoded
in a path segment. Point the authorization server's login, consent and logout
URLs at the API (`URLS_LOGIN=<API>/flows/login`, `URLS_CONSENT=<API>/flows/consent`,
`URLS_LOGOUT=<API>/flows/logout`, `URLS_DEVICE_VERIFICATION=<API>/flows/device`); its error
URL and the page that ends a device sign-in stay on the login UI
(`<login UI>/error`, `URLS_DEVICE_SUCCESS=<login UI>/device/done`,
`URLS_POST_LOGOUT_REDIRECT=<login UI>/signed-out`).

## Answers

Every flow endpoint answers JSON with `next`, which tells the screen what to do:

| `next` | Meaning |
|---|---|
| `form` | Show the screen's form (the answer carries what to show) |
| `redirect` | Navigate the browser to `redirect_to` |
| `mfa` | Ask for the second factor; pass `mfa_challenge` back to the named `flow` |
| `terms` | Ask the user to accept the documents in `terms`; pass `terms_challenge` back to the named `flow` ([Terms](#terms)) |
| `email_sent` | A sign-in link was emailed |

Errors are problem details ([Errors](errors.md)): show `detail`, branch on `code`. An unknown flow id is
`400 invalid_flow`; one that expired or was already completed is
`410 flow_expired`.

A sign-in screen stays up while the browser follows the redirect, and a second
click or a retry on a slow network submits the same flow again. For half an hour
after a flow was signed in, the user it signed in who proves who they are again
gets the same `redirect` answer and no second `user.login` is recorded; a
password for another account is refused as a wrong one is (`401
invalid_credentials`). A screen should still lock its form once it has
the `redirect`, so nothing is submitted while the browser leaves.

Follow a `redirect` with `location.replace()`: the screen then gives its place in
the browser's history to the application, and "back" does not lead to a flow that
is over. Where someone reaches such an address anyway, `410 flow_expired` is no
failure to them — say that the sign-in, or the sign-out, is over and that the way
on is through the application. It does not say which of the two happened: the flow
may have been completed or may have run out.

## Login

### `GET /api/v1/login-flows/{flow}`

```json
{
  "next": "form",
  "flow": "…",
  "client_name": "My App",
  "requested_scope": ["openid", "email"],
  "client": {
    "client_id": "…",
    "sign_in_methods": ["email", "magic_link", "google"]
  },
  "signup_mode": "closed",
  "signup_approval": "auto"
}
```

`signup_mode` is who may make an account in the client's tenant without an
invitation, by a first sign-in that proves their address: `closed` (the
default — no one), `domains` (a holder of an address in the tenant's
`allowed_domains`) or `open` (anyone). `signup_approval` is `admin` where
somebody approves each of them first, and `auto` otherwise. The mode is a
fact about the tenant, the same for every address, so a screen can say so to
someone who cannot sign in — "this service is for invited people" — without
telling anyone which addresses have an account. The answers to a request for
an emailed link carry the same field: `next: email_sent` of a sign-in link,
and the `message` answers of `POST /api/v1/email/forgot-password` and
`POST /api/v1/email/send-verification` when the request names an application
(`client_id`).

`signup_contact` is whom someone without an invitation asks for one, beside
`signup_mode: closed` in each of those answers and only where the tenant names
somebody: one line of text, which a screen shows as text, and may link where
the whole of it is an `https` or an email address.

`signup_domains` lists those domains when the mode is `domains`, so that a
screen can tell a person before they ask for the mail. The console's flows
always say `closed`: access to it is given.

`hints` is what the application's authorization request asked of the screen,
which otherwise only has the flow id: `sign_in_method` (the request's
`connection` — the way of signing in to start with, present only when it is
one of `sign_in_methods`), `login_hint` (the address to expect) and
`ui_locales` (the languages the application prefers, most preferred first).
All are optional and decide nothing; a screen applies them once and lets the
user change the language or the address.

`sign_in_methods` lists what to offer, in order: `email` (the password form),
`magic_link`, then social providers, then `passkey`. It already takes into account what the
client enables and what this deployment can run — show exactly this list.

When the browser already has a session in the client's tenant, the answer is
`{"next": "redirect", "redirect_to": "…"}` and no form is needed. A session
of another tenant is not this client's to use: the form is shown — or, when
the application asked for an answer without a prompt (`prompt=none`), the
answer sends the browser back to it with `login_required`. See
[Sessions](#sessions).

`restart_to` is where the browser starts the application's request over. A
browser can finish only the sign-in it opened last for an application: with the
application in two tabs, the earlier screen takes the right password and the
application is told `request_forbidden`. A login screen of your own should
notice that a later one was opened for the same `client_id` (the tabs share
`localStorage`) and send the browser to `restart_to` when the user comes back to
the earlier one — to a new form, or straight on when they signed in meanwhile.
A provider that can finish either screen leaves the field out. The consent
screen's answer has it too.

### `POST /api/v1/login-flows/{flow}/password`

`{"email": "…", "password": "…", "remember": false}` → `next: redirect`, or
`next: mfa` with `mfa_challenge` and `flow` for a user with a second factor,
or `next: terms` for a user who owes the tenant's documents ([Terms](#terms)).
`remember` is the user's "keep me signed in": it makes the session a longer
one, nothing else ([Sessions](#sessions)). A wrong
email or password is `401 invalid_credentials`; a client that does not allow
password sign-in is `403 sign_in_method_not_allowed`.

### `POST /api/v1/login-flows/{flow}/passkey/begin` and `/finish`

Signing in with a passkey the user registered on the
[account screen](account.md#6-passkeys). `passkey` is in `sign_in_methods` where
the deployment has passkeys and the client offers them: **wherever it offers the
password form (`email`)**, since a passkey is a stronger answer to the same
question, and where it names `passkey` in `enabled_auth_providers`
(for an application that offers passkeys without passwords). A client that
enables only other providers offers none (`403 sign_in_method_not_allowed`);
a deployment without passkeys answers `404 passkeys_unavailable`.

`begin` takes no body and answers `{ "ceremony_id", "options" }`. Nobody has said
who is signing in, so `options` — the
[`PublicKeyCredentialRequestOptions`](https://www.w3.org/TR/webauthn-3/#dictdef-publickeycredentialrequestoptionsjson)
in its JSON form, for `PublicKeyCredential.parseRequestOptionsFromJSON()` and
`navigator.credentials.get()` — names no credential: the device offers the
passkeys it holds for the login screen. To show them in the address field's
autofill, mark the field `autocomplete="username webauthn"` and pass
`mediation: "conditional"` to `get()`. It asks for user verification. A
ceremony lasts five minutes, works once, and only for this flow.

`finish` takes `{ "ceremony_id", "credential", "remember" }`, `credential` being
the result's `toJSON()`, and continues the flow as a password would: `next:
redirect`, or `next: mfa` for a user with a second factor (a passkey is a first
factor — the code is still asked), or `next: terms`. The ID token's `amr` is
`["hwk", "mfa"]` (`["hwk", "mfa", "otp"]` after an authenticator code): the key
proved possession and the device verified the user — as the device reports it,
since no attestation is asked for.

The login screen is one relying party for every tenant, so a device offers a
person all of their passkeys; **a passkey opens only the flow of the tenant it
was registered in.** Any answer the server does not accept — wrong origin or
challenge, a device that did not verify the user, a passkey of another tenant, a
signature counter that went back (a possible copy) — is `401 passkey_rejected`
whatever the reason, and counts toward the rate limit. An unknown, used,
expired or another flow's `ceremony_id` is `400 ceremony_expired`.

### `POST /api/v1/login-flows/{flow}/mfa` and `/mfa/recovery`

`{"mfa_challenge": "…", "code": "123456"}` (a recovery code for `/recovery`)
→ `next: redirect`. The `mfa_challenge` only completes the flow it was issued
for. An authenticator code is accepted once: the one just used, or an earlier
one, is `401 invalid_code` — the user waits for the next.

A user who has a second factor owes it **however they proved who they are
first** — a password, an emailed link, or another identity provider. Each of
those ends in the same step: `next: mfa` naming the `flow`, or, for a provider
sign-in (a page navigation), the browser arriving at
`<login UI>/mfa/verify?flow=…&mfa_challenge=…`. A login UI needs one screen
for the code and reaches it from all three. The ID token's `amr` then lists
both factors (`["email", "otp", "mfa"]`, `["fed", "otp", "mfa"]`).

### `GET /api/v1/login-flows/{flow}/social/{provider}`

A **page navigation**, not an API call: link to it or assign it to
`window.location`. The browser continues to the provider and comes back
through the API to the application — or, for a user with a second factor, to
the login UI's second factor step (above): what the provider asked of the user
does not stand in for it. A provider the client does not offer ends the
authorization request with an OAuth error.

### `POST /api/v1/login-flows/{flow}/magic-link`

`{"email": "…"}` → `next: email_sent` (with the tenant's `signup_mode`) —
whether or not the address may sign in, so the answer reveals nothing about
accounts. The email links to
`<login UI>/magic-link?token=…&code=…` and also shows the code. That page
should:

1. `POST /api/v1/magic-links/inspect` with `{"token": "…"}` — reports
   `valid`, `email` and the `flow` the link signs in to, without using the
   link up (mail scanners open links too);
2. on the user's confirmation, `POST /api/v1/magic-links/redeem` with the
   same body → `next: redirect`, or `next: mfa` with `mfa_challenge` and
   `flow` for a user with a second factor, or `next: approval_awaited`
   ([below](#waiting-for-an-approval)). The page has only the token, so it
   takes the flow from the answer.

The link has to be opened in the browser that started the sign-in: the
authorization server ties the login to that browser. The login UI remembers
the flows it sent a link for; a link opened anywhere else — the email read on
a phone — shows its code instead, to type into the screen that started the
sign-in.

### `POST /api/v1/login-flows/{flow}/sign-up`

Where the flow says `signup_link: true` (`capabilities.signup_link`): a person
the tenant lets sign up by themselves asks for a link, and chooses a password
where it leads. `{"email": "…"}` → `next: email_sent`, the same for every
address. An address that may not sign up is sent nothing; one that has an
account is sent a password reset. The link is
`<login UI>/invitation/accept?token=…`, the page that accepts an invitation:
the invitation it reads carries `self_requested: true`, so that the page speaks
of signing up. With `needs_approval: true` as well, somebody approves each
person: the page asks for a name and no password, and `POST
/api/v1/invitations/accept` answers `202` with `next: approval_awaited` and makes
the [request](#waiting-for-an-approval). `403 signup_closed` where nobody signs up by themselves.

### `POST /api/v1/login-flows/{flow}/magic-link/code`

`{"code": "BCDF-GHJK"}` — the code from the email, typed into the screen that
asked for it — does what redeeming the link does: `next: redirect`, `mfa`,
`terms` or `approval_awaited`. Any case, with or without the hyphen. A wrong, used or expired code
is `400 invalid_code`. A code works once and uses its link up; after five
wrong codes for a sign-in its codes stop working, while its links still
work.

### Waiting for an approval

In a tenant with `signup_approval: admin`, a person without an account who
proved their address has made a request, and somebody has to approve it
([Approving who signs up](../FEATURES.md#approving-who-signs-up)). The answer is
`{"next": "approval_awaited", "flow": "…"}`, and after a sign-in with a provider
the browser arrives at `<login UI>/approval-awaited?flow=…`. The page says that
a mail comes when they are approved — the same for someone who asked before or
was refused — and offers the way back: `POST
/api/v1/login-flows/{flow}/approval-awaited` → `next: redirect`, to the
application with `error=access_denied`. A login screen of your own needs this
page before a tenant turns the setting on.

### `POST /api/v1/login-flows/{flow}/ticket`

A program that needs an access token and no login screen exchanges the ticket
instead: [Access for an agent](agent-access.md#3-an-access-token-of-an-account).

Body `{ "ticket": "…" }`. Signs in the account an administrator created without
mail (`POST /api/v1/users`) with a ticket it asked for
(`POST /api/v1/users/{id}/sign-in-tickets` with `{ "client_id": … }`, admin key
or a tenant service credential with `admin.users:write`).

- A ticket is good once, for two minutes, and only in a flow of the client it
  was issued for. It is returned once and stored only as a hash.
- It goes in this body, never in a URL. Whoever posts it — a program driving a
  browser posts it from outside that browser — the session is the browser's
  that follows `redirect_to`.
- An `automation` account signs in by ticket only and gets no session: its next
  authorization request, from any client, asks for a sign-in again. Its tokens
  carry `account_kind: "automation"`; `amr` is `["ticket"]`. Its tenant must
  allow such accounts (`settings.automation_accounts`).
- A `person` account gets a ticket only until it has a way in of its own (a
  password, a passkey, a provider account or a proved address); the login
  screen takes it under «Have a one-time sign-in code?». From that session the
  account screen adds a passkey or a password.
- Every refusal is `401 invalid_credentials`, as for a wrong password.

An install with no mail relay makes its first account this way: the installer
holds the administration key, creates a `person` account, asks for a ticket and
shows it on its own console.

### `POST /api/v1/login-flows/{flow}/test-account`

Body `{ "key": "…" }`. Signs in as one of the `test_accounts` the login form lists.
Only a development installation that has them on offers it; see
[Test accounts](test-accounts.md).

### Terms

A tenant can name documents its users accept at sign-in — terms of service, a
privacy policy — one current version of each (`PUT /api/v1/tenants/{id}/terms/{kind}`
with `version`, `url` and an optional `title`; the application publishes the
documents, Authway records who accepted which version). When the user has not
accepted every current version, the sign-in stops **after every factor** —
whichever way they signed in — and also when a browser session is reused,
since a document may have been revised since:

```json
{
  "next": "terms",
  "flow": "…",
  "terms_challenge": "…",
  "terms": [
    { "kind": "privacy_policy", "version": "3", "url": "https://example.com/privacy" },
    { "kind": "terms_of_service", "version": "2026-10", "url": "https://example.com/terms", "title": "Terms of Service" }
  ]
}
```

`terms` lists only what the user has not accepted, by kind. A screen shows
each document as a link, asks for each to be accepted, and then:

- `POST /api/v1/login-flows/{flow}/terms` with
  `{"terms_challenge": "…", "accepted": [{"kind": "…", "version": "…"}, …]}`
  — exactly the documents shown → `next: redirect`. If a document was revised
  while it was on screen the answer is `400 terms_mismatch` with `terms`, what
  to show instead; the same `terms_challenge` stays good. (Do not read the
  login flow again for it: the user has not been signed in yet, and the flow
  would offer the sign-in form.)
- `POST /api/v1/login-flows/{flow}/terms/decline` with `{"terms_challenge": "…"}`
  → `next: redirect` back to the application with `error=access_denied`.
  Nothing is recorded and the account is left as it is; the next sign-in asks
  again.

A sign-in through another identity provider is a page navigation: the browser
arrives at `<login UI>/terms?flow=…&terms_challenge=…`, and the page reads what
to show with `GET /api/v1/login-flows/{flow}/terms?terms_challenge=…`. An
unknown or expired `terms_challenge` is `400 invalid_terms_challenge`.

What a user accepted, when and signing in to which client:
`GET /api/v1/users/{id}/terms-acceptances` (admin key, or a tenant service
credential granted `admin.terms:write` — [service-clients.md](service-clients.md)).
Tokens carry no claim for it: a completed sign-in means the current documents
were accepted.

An application that only refreshes tokens does not see a new version until
its next authorization request.

## Consent

- `GET /api/v1/consent-flows/{flow}` → `next: form` with `client_name`,
  `requested_scope` and `user`, or `next: redirect` when there is nothing to
  ask: the user's earlier answer is remembered, or the client is registered
  with `skip_consent` (the tenant's own application). Being signed in already
  is not a reason — a user who arrives at another client on an existing
  session is asked like anyone else. While a client skips the question, the
  answer is remembered (so a request without a prompt is answered); turning
  `skip_consent` off withdraws those answers and the client's refresh tokens,
  and its users are asked at their next sign-in.
- `POST /api/v1/consent-flows/{flow}/accept` with
  `{"grant_scope": [...], "remember": true}` → `next: redirect`. `remember`
  is the user's "do not ask me again for this application"; the answer is
  then kept until the user's consents are revoked (signing out everywhere
  does that).
- `POST /api/v1/consent-flows/{flow}/reject` → `next: redirect` (the
  application receives `access_denied`).

## Logout

`POST /api/v1/logout-flows/{flow}` → `next: redirect`. It ends the session
and revokes the user's tokens. The destination is decided by the
authorization server: the application's `post_logout_redirect_uri`, which must
be one of the client's registered `post_logout_redirect_uris`.

A sign-out that no application asked for with the user's ID token
(`id_token_hint`) is answered `next: confirm`, and nothing has ended: any page
can send a browser to one. Ask the user whether to sign out, then post again
with `{"confirmed": true}`. Such a sign-out, and one of an application that names
no `post_logout_redirect_uri`, ends on `/signed-out`.

## Device sign-in

A device without a usable browser or keyboard — a TV, a console, a
command-line tool — signs in with a code the user enters on another screen
(RFC 8628):

1. The device asks the authorization server's `device_authorization_endpoint`
   (discovery) for a code, with a client registered with the
   `urn:ietf:params:oauth:grant-type:device_code` grant. It shows the user the
   `user_code` and the `verification_uri` (or a QR code of
   `verification_uri_complete`, which carries the code).
2. The user opens the address; the browser reaches the login UI's device page
   with a flow id.
3. `POST /api/v1/device-flows/{flow}` `{"user_code": "…"}` → `next: redirect`.
   The code is read without regard to case, spaces or dashes; a code that is
   not the device's, or whose device request expired, is
   `400 user_code_invalid`.
4. The sign-in goes on like any other: the login screen, then the consent
   screen — which shows the application — and finally the login UI's
   `/device/done` page, which tells the user to go back to the device.
5. Meanwhile the device polls the token endpoint
   (`grant_type=urn:ietf:params:oauth:grant-type:device_code`), answered
   `authorization_pending` until the user approves, then with its tokens
   (with a refresh token when it asked for `offline_access`).

Codes are eight capital letters and live ten minutes. A browser can finish
only the device page it opened last.

## Sessions

Every sign-in — by password, an emailed link or another identity provider —
opens a **session** at the authorization server: until it ends, that browser
is known there. The session is what makes the rest work:

- the user's next application in the same tenant does not ask them to sign in
  again;
- a logout has something to end, and the applications signed in on the session
  are told ([back-channel logout](../FEATURES.md));
- an application can ask whether the user is still signed in without showing
  them anything.

How long it lasts is decided when the user signs in:

| | Session lasts |
|---|---|
| A sign-in | the tenant's `session_timeout` — 60 minutes unless the tenant sets another |
| A sign-in with "keep me signed in" (`remember: true`) | 30 days |

A `session_timeout` longer than 30 days is treated as 30 days. Reusing a
session does not make it longer, unless the tenant sets `sliding_sessions`:
then the length above counts again each time an application signs in on the
session, a silent request (`prompt=none`) included, and the session ends when it
has not been used for that long — or 180 days after the user signed in, used or
not. The setting concerns sessions opened while it is on. A password change, a
suspension or a logout ends a session as before. The end is kept on the server:
a copy of the session's cookie is of no use after it. A session the server has no
record of asks for a sign-in — after a restart, where sign-in state is kept in
the process instead of Redis.

An application that needs the user to have signed in recently says so with
`max_age` on its authorization request.

### Asking without a prompt

An authorization request with `prompt=none` is answered without showing the
user anything, and without loading a page of the login UI — with a code, or
with an error at the application's redirect URI:

| The browser has | Answer |
|---|---|
| a session, and a remembered consent for this client (or the client is registered with `skip_consent`) | `code` |
| a session, but the user would have to be asked for consent | `error=consent_required` |
| a session, but the user owes a document of the tenant ([Terms](#terms)) | `error=interaction_required` |
| no session, one older than the request's `max_age`, or one of another tenant | `error=login_required` |

On either error the application sends the user through an ordinary
authorization request.

## Capabilities

`GET /api/v1/capabilities` describes the deployment:

```json
{
  "multi_tenant": true,
  "providers": ["google"],
  "magic_link": true,
  "passkeys": true,
  "mfa": ["totp"],
  "signup_modes": ["closed", "domains", "open"],
  "signup_approvals": ["auto", "admin"],
  "account_deletion": true,
  "custom_claims": true,
  "backchannel_logout": true,
  "token_introspection": true,
  "device_authorization": true,
  "terms_acceptance": true,
  "token_exchange": true,
  "webhooks": true,
  "client_provider_apps": true,
  "ciba": false
}
```

`providers` are the social providers this deployment has credentials for (a
client may add its own credentials for any of them). `passkeys` is whether users
register passkeys and sign in with them; absent or `false` where they are not set
up. `signup_link` is whether people sign up by a link that asks for a password;
where it is absent, by an emailed sign-in link. `webhooks` is whether administrators register webhooks, and
`client_provider_apps` whether an application carries the credentials of its own
social-provider apps; where either is absent or `false`, its routes answer 404 or
set `400 provider_unavailable` on the member.
