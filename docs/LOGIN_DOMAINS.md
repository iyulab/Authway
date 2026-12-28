# Your own sign-in address

Show your users the sign-in screen at a domain you own — `login.example.com` —
instead of the Authway deployment's address. Your application's code does not
change: the issuer, the tokens and how your backend validates them stay as
they are. Only the address the browser shows during sign-in, consent and
sign-out moves.

Offered where `GET /api/v1/capabilities` answers `"login_domains": true`. The
design behind it is `dev-docs/login-domains.md`.

## What moves, and what does not

| Screen | Where it opens |
|---|---|
| Sign-in, consent, and a sign-out the application asks for, for a client that names a proved host | `https://<your host>/…?flow=<id>` |
| A sign-out that names no client, device codes (the device's client is known only once its code is typed), the error screen of a request that names no flow | The deployment's address |
| The page an invitation's email links to, when the invitation names a client with a proved host; the page a password reset's email links to, when the reset was asked from that client's sign-in screen; the page an emailed sign-in links to | `https://<your host>/invitation/accept?token=…` · `https://<your host>/reset-password?token=…` · `https://<your host>/magic-link?token=…` |
| The other pages an email links to (verify an address, an invitation that names no client, a reset asked elsewhere), and the last step of an invitation accepted with Google | The deployment's address |

- **Your host has passkeys of its own.** A passkey belongs to the host it was
  made at, so one made on the deployment's screen does not work on yours. Once
  a person signs in on your host's screen itself (a password, an emailed
  link or its code), the screen offers to make a passkey for your host before
  going on to your application; from then on it signs them in there. Only an account that has
  a way in of its own is offered one, and such a passkey is never its only way
  in. It stops working if your host's proof lapses, and is deleted when you
  remove the host or another tenant proves it.
- **Single sign-on is kept.** The sign-in session lives with the authorization
  server, not with the screen, so a person signed in to another application of
  the deployment is still signed in.
- **Nothing in your application changes.** Keep the same issuer, client id,
  redirect URIs and SDK settings.

## Before you start

- You are an **owner** of the tenant your clients belong to. Registering,
  proving and removing hosts is owner-only (`403 insufficient_scope`
  otherwise). A caller that administers every tenant — the deployment's admin
  key — counts as an owner of each, so a backend holding that key can do all
  of it on a tenant's behalf.
- You control the DNS of the host you want to use. Pick a host for sign-in
  alone, such as `login.example.com`. It may not be an IP address, a name
  without a dot, `localhost`, or one of the deployment's own hosts.

## 1. Register the host

**Console:** *Settings → Login domains*. Type the host and choose
**Register**.

**API:**

```http
POST /api/v1/tenants/{tenant_id}/login-domains
Authorization: Bearer <an owner's console token, or the admin key>
Content-Type: application/json

{ "host": "login.example.com" }
```

```json
{
  "host": "login.example.com",
  "proved": false,
  "record_name": "_authway-challenge.login.example.com",
  "record_type": "TXT",
  "record_value": "authway-login-domain=…",
  "created_at": "…"
}
```

Registering claims nothing. Another tenant can register the same host with a
challenge of its own; the host belongs to whichever tenant proves it.

## 2. Prove you control it

Publish the record you were given in the host's DNS:

```text
_authway-challenge.login.example.com.  TXT  "authway-login-domain=…"
```

Then choose **Check proof** in the console, or:

```http
POST /api/v1/tenants/{tenant_id}/login-domains/login.example.com/verify
```

`200` with `"proved": true` means the host is yours. Leave the record in
place:

- The proof is read again at most once a day, when a sign-in is about to use
  the host. When the record is gone, the host stops being proved within a day,
  and sign-ins go back to the deployment's own screen.
- When the DNS cannot be read, the last answer stands for at most four days
  since the record was last read. Sign-ins do not wait for a failing DNS: one
  in five minutes tries it.

## 3. Serve the sign-in screen at the host

A proof says the host is yours. It does not yet put a screen there: the host
has to serve the login screen. The login screen is one static build that
reaches the API at an absolute address, so the same build works at any host.
There are two ways:

- **The deployment's hosting.** A deployment that manages its login screen's
  hosting begins to serve your host once it is proved. The host's `hosting` (in
  the answer above, and in the console) names the `target` to point a `CNAME`
  at; its `status` is `pending` until the record is found and the certificate
  issued, then `active`, or `elsewhere` when your host already shows the login
  screen from another place, and nothing is left to do. When the proof ends, so does the hosting. There is room
  for so many hosts, of one tenant and in all: `409 login_domains_full`. Where
  there is no `hosting`, ask the deployment's operator to add your host; they
  give you the target.
- **Your own copy.** Build the login screen (`apps/branding/auth-ui`) and
  serve it at the host over HTTPS, answering every path with `index.html`.
  Point it at the deployment's API with `/config.js`:

  ```js
  window.__AUTHWAY_CONFIG__ = { apiUrl: 'https://<the deployment's API>' }
  ```

  The API answers your host's page once the host is proved. It answers the
  sign-in, consent and sign-out flow calls and the password-reset request, without
  cookies; the flow id is what the page holds. It answers the accept and reset
  pages too, for the links sent to your host: the link's token is what the
  page holds, and it is redeemed only while your host is proved. The account screen, the console and the admin
  API stay closed to it.

Check it before the next step: `https://login.example.com/` answers with the
login screen.

## 4. Choose it for a client

**Console:** open the client, and under *Login domain* choose the host. A host
that is still waiting for its proof can be chosen; the client's screens stay
at the deployment's address until it is proved.

**API:** set `login_domain` on the client:

```http
PUT /api/v1/clients/{id}
Content-Type: application/json

{ "login_domain": "login.example.com" }
```

An empty string goes back to the deployment's screen. Several clients of the
tenant may share one host.

## 5. Try it

Start a sign-in from your application as usual. The browser goes to
`https://login.example.com/login?flow=…`, the person signs in there, and your
redirect URI receives the code as before.

If the browser lands on the deployment's screen instead, the host is not
proved (any more), or the client does not name it. Check the host's state
under *Settings → Login domains* (`GET /api/v1/tenants/{id}/login-domains`).

## Removing a host

**Remove** in the console, or
`DELETE /api/v1/tenants/{tenant_id}/login-domains/{host}`. The clients that
named it open the deployment's screen again.

## Refusals

| Status · `code` | When | What to do |
|---|---|---|
| `400 invalid_host` | An IP address, a name without a dot, `localhost`, a deployment host, or a scheme or port in the name | Register a plain DNS name you own |
| `409 not_proved` | The TXT record does not hold the value (a host proved before stops being proved) | Publish the record exactly as given, wait for DNS to spread, try again |
| `409 host_taken` | Another tenant proved the host and its record is still published | That record has to go first; once it is gone, your proof ends theirs |
| `502 lookup_failed` | The host's DNS could not be read | Try again later |
| `400 login_domain_not_registered` | A client names a host its tenant has not registered | Register the host first |
| `403 insufficient_scope` | The caller is not an owner of the tenant — or, for the tenant whose accounts sign in to the console, not an operator | Ask an owner, or an operator |
| `403 link_lapsed` | An invitation, reset or sign-in link sent to your host after the host stopped being proved (its record is gone, or another tenant proved it) | Prove the host again, or send a new link |
| `403 origin_not_allowed` | An accept, reset or emailed sign-in page that is neither at the host the link was sent to nor on the deployment | Open the link from the mail |

## Other installations

- **The on-premises bundle** runs the same API and offers login domains where
  its DNS reaches the hosts.
- **The single-tenant edition** has one sign-in screen for the whole
  installation. Serve it at the address you want, and set the screens'
  address (`Authway:Ui:BaseUrl`) to that address; it offers no
  `login_domains`.
