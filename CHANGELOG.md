## [Unreleased]

### Added

- **The OpenID Foundation's conformance suite is run against both editions** —
  [docs/CONFORMANCE.md](docs/CONFORMANCE.md) has what it found, side by side, and the
  one command that repeats the run. It is a run of our own, not a certification.
- **An invitation can say who invites** — an application that invites with a service
  credential, or a script with the administration key, sends `inviter_id`, the id of an
  account of the tenant, and the mail says that account's name. The name is never taken
  from the caller. Both editions.
- **A service credential can be held to one application's roles** — `application_id`,
  when it is made. An application that lets its own administrators give roles no longer
  needs a credential that could give those of the tenant's other applications.
  (Migration 084, additive.)

- **People managers can be let into a group that gives a role** — `managers_may_add` on
  the role given to the group, in the console beside the group and in
  `PUT /api/v1/applications/{id}/roles/{role}/groups/{group_id}`. Off for every role
  unless it is switched on, and a role given to the group later starts closed. Both
  editions. (Migration 085, additive.)
- **A service calls another API for the person who is using it** — it exchanges the
  access token it was sent for one of the other API: `sub` is the person, `act` the
  service, for at most five minutes. An administrator lets a client do so with
  `exchanges_tokens_for`; no client does before that, with the token exchange grant or
  without. `capabilities.access_token_exchange`, `docs/api/token-exchange.md`.
  (Migration 086, additive.)
- **A person sees where they are signed in** — the account screen lists the browsers,
  by name and with the time of the sign-in, above the button that signs out of all of
  them. No address and no place. `GET /api/v1/users/signed-in-devices`,
  `capabilities.signed_in_devices`. Both editions; Authway.NET lists the sign-ins
  made since it was updated by name and time, and those from before without.

### Changed

- **A deployment is one command, in the order that keeps sign-ins working** —
  `deploy-all.ps1` puts the screens up first, then the API, stops at the first failure
  and then walks the deployment as an application does
  (`scripts/deploy/verify/verify-deployment.mjs`, no database access needed).
  `-ImageTag` deploys an image that was already checked; `-SkipBuild` is gone. The
  authorization server and the landing page are deployed when named.
- **Authway.NET asks PKCE of public clients only**, as Authway does — every client had
  to send it, so an application with a secret whose library does not was refused.
  A client that sends a challenge is still held to it, and the clients that are
  registered already follow when the server starts.
- **The login screens and the console sign in with `@authway/client` 0.8.0.**
- **The ID token and `userinfo` say of a person what the application asked for** —
  Authway put the address and the name in both whatever the scopes were. `email` and
  `email_verified` now need the scope `email`, `name` the scope `profile`, as on
  Authway.NET. An application that reads them and does not ask has to add the scope.
  Access tokens are as they were.
- **Request objects are refused in so many words** — Authway announced
  `request_parameter_supported: true`, and a request with one ended on an error
  screen. Discovery now says `false`, and the application is told
  `request_not_supported` or `request_uri_not_supported` at its redirect URI. A
  client that authenticates with a signed assertion could send a signed request
  object until now: send the parameters themselves.

### Fixed

- **An invitation nobody is named on no longer comes from "system"** — the mail said
  "system invited you"; it now says "You are invited to the Acme workspace." The API
  still answers `inviter_name: "system"`, now on Authway.NET too, which said `Authway`.
- **A client known by its metadata document is let in again after an hour** — the
  localhost port it was first let in with stayed among its sign-out addresses after it
  had left the redirect URIs, and from then on every sign-in with a new port ended on
  `temporarily_unavailable`. Registrations kept that way are put right at the next sign-in.
- **A metadata document that names more grants than Authway has is taken** — it was
  refused; the grants other than `authorization_code` and `refresh_token` are now left
  out of the registration.
- **An application hears what is wrong with its request** (Authway.NET) — a scope it
  may not ask for, a missing challenge or a missing response type left the user on an
  error page that could tell them nothing useful. The error now goes to the redirect URI, with the
  `state`, when that address is registered.
- **A sign-out goes back to an application only when it is that application's**
  (Authway.NET) — with an `id_token_hint` the server did not sign, the user was still
  sent to the application; that is now an error. With neither `id_token_hint` nor
  `client_id`, the user is signed out and stays at "You are signed out".
- **A sign-out with a `state` and nothing else signs the user out** — it ended on an
  error screen with the user still signed in.
- **Search engines no longer list the sign-in, account and administration screens** —
  both pages now carry `noindex`.
- **Signing out of a page that requires a sign-in signs out** (`@authway/react`) —
  on a page wrapped in `withAuthRequired`, `logout()` was called off: the page sent
  the browser to sign in while it was leaving to sign out, and the user was back,
  signed in. `isLoading` is now true until the browser has left. Applications that
  redirect to a sign-in by themselves when `isAuthenticated` is false should wait
  for `isLoading` too.
- **A sign-in that is over shows** (`@authway/react`) — `isAuthenticated` stayed
  true, with the user of before, when the provider refused to renew the sign-in,
  when a token ran out with nothing to renew it, and after another tab signed out.
  The state now follows, and `withAuthRequired` sends the user to sign in. New in
  `@authway/client`: `onSessionEnded(listener)`, and `logout()` resolves `true` when
  the browser is on its way to the provider.

## [0.22.0] - 2027-01-02

> Minor. The company that runs an installation of Authway.NET changes its name,
> mail, sign-up and administrators on a page of its own, and lets somebody back in
> where no mail is sent. The account screen of Authway.NET, which signed in again
> without end in 0.21.0, opens. Authway.NET adds its columns by itself when it
> starts; the central edition has no migration. Breaking before 1.0: mail servers
> that take only NTLM or Kerberos sign-ins, see «Changed».

### Added

- **A company changes the settings of its installation by itself** — everything
  about an installation of Authway.NET was set on the server, so a company that
  changed its mail password needed whoever had installed it. Administrators of the
  company now have a page, `/settings`: the organization's name, the mail server
  (or the one set on the server, or none), how new people get in, and who the
  administrators are. Saving a mail connection sends a test message first, and a
  refused one leaves the earlier connection in use. Name the first administrator
  with the administration key: `PUT /api/v1/users/{id}` with
  `"administrator": true`. New: `/api/v1/installation`, `administrator` on users and
  people, `capabilities.installation_settings`. Authway.NET only; in the central
  edition these are settings of a tenant.
- **A way back where no mail is sent** — someone who forgot their password in an
  installation without mail had none. An administrator now makes a recovery link
  on the people page and hands it over. It works once, for 24 hours; using it
  removes the password, the passkeys and the second factor and ends every session,
  and the person sees on the account screen who made it. New:
  `POST /api/v1/people/{id}/recovery-link`. Authway.NET only.

### Changed

- **Authway.NET talks to mail servers by itself** — encryption from the first byte
  (port 465) now works: `Authway:Mail:Smtp:Tls` = `true` with port 465 means that, and
  STARTTLS with any other port. A server that takes only NTLM or Kerberos sign-ins is no longer supported; enter a
  user of a server that takes `PLAIN` or `LOGIN`.

- **The login screens and the console check who a sign-in is for** — both use
  `@authway/client` 0.7.0, so an ID token whose issuer, audience, lifetime or
  nonce is not that of the request is refused before anything is stored.

### Fixed

- **The account screen opens on Authway.NET** — it signed in again without end: two
  lists it asks for, linked sign-ins and access given to applications, are not
  kept by Authway.NET, which answered as if the sign-in were not valid. They are
  now answered `404 not_found`. The screen renews a refused sign-in once a minute
  at most, and leaves out the two-step section where the server has no second
  factor (`capabilities.mfa`).
- **Authway.NET removes the records of ended tokens** — records of tokens that
  had expired or been revoked, and of grants that had ended, stayed in the
  database for good. They are now removed once a day, 14 days after they were
  made at the earliest.

## [0.21.0] - 2026-12-31

> Minor. The people of a company are looked after on a page of their own, by
> somebody of that company, in both editions: invitations, sign-up and its
> approval, groups, lost second factors and changed addresses. Applications may
> leave their roles to Authway. A tenant's own login domains are served without
> an operator. An agent or a pipeline gets access that a person approves once.
> The console has invited accounts only; its shared password is gone. The images
> carry the licenses of what is in them. Migrations 069 to 083 — 082 drops the
> table of the shared password's sessions. Breaking before 1.0: see «Changed»
> and «Removed».

### Added

- **The images say what they are licensed under** — none of the three carried
  Authway's license or those of the software in it. `/licenses` now holds both:
  `LICENSE`, and one `third-party-….txt` for the server and for each screen,
  written from what is in the image when it is built. The screens' builds have
  theirs as `third-party-licenses.txt` too.
- **Invite somebody to administer in one call** — making a person an operator took
  four, the last of them after they had accepted. `POST /api/v1/console/invitations`
  takes an address and a role, and accepting the invitation gives the role; the
  first call also makes the tenant that holds console accounts. Migration 080 adds
  three columns to `invitations`. Authway.NET has no console accounts.

- **Who administers, in the console** — giving somebody the right to administer,
  or taking it back, took the API and the admin key. The console has a page for
  it, «Who administers»: operators invite, send again and take back invitations,
  and change or take away roles; an owner does the latter for their own tenants.
  New: `GET /api/v1/console/invitations`, `DELETE /api/v1/console/invitations/{id}`,
  `POST /api/v1/console/invitations/{id}/resend`, and `account` (address, name, in
  force or not) on each listed membership. The console also links to the page
  where a console account keeps its own password, second factor and connected
  providers, and says what to do when a sign-in is refused.

- **An application may leave its roles to Authway** — each application that asks
  "who is an editor here" kept a table of its own, one more place to change when
  a person moves or leaves. An application may now declare its roles, the tenant's
  administrators give them to people and groups, and the application reads them in
  the claim `roles` (scope `roles`), read again at every refresh, or asks whether a
  person may do something at `POST /access/v1/evaluation` (OpenID AuthZEN
  Authorization API 1.0). A permission may need a recent sign-in, a second factor
  or an account of a person. It is optional; rules that need an application's own
  data stay in the application. New: `/api/v1/applications`,
  `PUT /api/v1/application/roles`, `GET /api/v1/users/{id}/roles` and
  `/groups/{id}/roles`, the scopes `admin.applications:read`,
  `admin.applications:write` and `admin.role-assignments:write`, the events
  `application.*` and `role.*`, `capabilities.application_roles` and
  `access_evaluation`. Adding someone to a group that carries a role takes the
  right to give roles. See `docs/api/application-roles.md`. Migration 079 adds five
  tables. The console's new page «Application roles» shows an application's roles,
  who has them and its clients; a group's page and the user dialog show the roles
  they give or have. Authway.NET has it too, but for the events, the service
  credentials and the console, which it does not have. The authorization
  server's configuration has a new scope and new claims (`configs/hydra.shared.env`),
  so it is deployed as well.

- **Access tokens say how the user signed in** — `amr` was in the ID token only, so
  an API could not tell whether a second factor was used. Access tokens and
  introspection now carry it.

- **An administrator signs an account out everywhere** — when someone else might
  be signed in to an account, the only way to end that was to suspend it, which
  shut its owner out too. The console's user list and the people page now end every
  session of an account and leave the rest as it is. New:
  `DELETE /api/v1/users/{id}/sessions` (also for a service credential with
  `admin.users:write`) and `DELETE /api/v1/people/{id}/sessions`; the audit log
  records `user.sessions_ended`. Authway.NET has both.

- **The records of one account** — the audit log showed who a refused sign-in was
  aimed at only as an id, and had no way to ask for one person's entries. The
  console's user list now opens the audit log at an account: what it did and what
  happened to it. `GET /api/v1/audit/logs` takes `user_id`, and entries about an
  account carry its address in `resource_email` while the account exists.
  Entries that name the account in `details.user_id`, as when it joins a group, are
  among them. Authway.NET has both. The console's log also says who acted when it has no
  address (an unidentified person was shown as the system), shows result and IP
  address without scrolling sideways, and goes back to the first page when a
  filter changes.

- **People change the address of their account** — a person whose address changed
  had to be invited again, as someone new to every application. With the tenant's
  new setting `email_change` on (it is off by default; the console's settings have
  it), the account screen moves the account to another address with a code mailed
  there. `sub` stays, `email` changes, and the other sessions end. The old address
  is mailed a link that takes the account back, and nobody else can have it for
  seven days. Before turning it on, check that no application finds people by
  `email`. New: `/api/v1/users/email-change`, `POST /api/v1/email-changes/undo`,
  the event `user.email_changed`, `capabilities.email_change`, and the login UI's
  page `/undo-email-change`. Migration 077 adds the table `held_addresses`.

- **An administrator proposes a new address** — for a person whose company
  changed their address or whose old mailbox is gone, whether or not the tenant
  lets people change it themselves. The console's user dialog proposes the
  address; the person finds it on the account screen and finishes the change with
  the code sent there. An administrator cannot finish it: whoever can move an
  account alone can take it. As both agreed, the old address is told but cannot
  undo the change, and an administrator can free it before its seven days are
  over. An automation account has nobody to ask and has the address at once. New:
  `/api/v1/users/{id}/email-change` and
  `DELETE /api/v1/users/{id}/held-addresses/{held}`. `GET
  /api/v1/users/email-change` answers `proposed` too. Migration 078 adds the table
  `proposed_addresses`.

- **Authway.NET changes addresses too** — both of the above, with the same API,
  setting and mails, where the installation sends mail
  (`capabilities.email_change`). The change ends every session, the one that made
  it as well. The server adds its two tables when it starts.

- **One browser, signed in to several tenants** — signing in to an application of
  one tenant ended the session of another, so a person going back and forth
  signed in at every turn, whatever session length the tenants set. A browser now
  keeps one session per tenant, each with its own `sid`, `auth_time` and length.
  Applications change nothing. It takes effect where the deployment routes the
  issuer's browser endpoints to the API (`docs/DEPLOYMENT.md`, "One session per
  tenant"); the on-premises bundle does. A sign-out without `id_token_hint` ends
  every session of the browser.

- **Signing out asks first when no application vouches for it** — any page could
  send a browser to a sign-out without `id_token_hint` and end the session of
  whoever was signed in. The sign-out screen now asks. **Breaking for a login
  screen of your own**: `POST /api/v1/logout-flows/{flow}` answers `next: confirm`
  for such a sign-out; ask, then post `{"confirmed": true}`. Signing out from an
  application that sends `id_token_hint`, as `@authway/client` does, is as before.

- **A page for having signed out** — a sign-out that no application sent the
  browser back from ended on a page of the authorization server, in English and
  written for administrators. The login UI has `/signed-out` for it. A deployment
  of your own sets `URLS_POST_LOGOUT_REDIRECT=<login UI>/signed-out` at the
  authorization server; the on-premises bundle does.

- **Turning off a second factor its owner has lost** — a person without their
  authenticator and recovery codes could only be deleted and invited again, as
  someone new to every application. An administrator can turn the factor off, on
  the console's user list or with `DELETE /api/v1/users/{id}/mfa`. The account's
  sessions end first, its owner is told by email, and the audit log records
  `user.mfa_reset` (event `user.mfa_disabled`). A sign-in that was waiting for a
  code when the factor went is told to start over, not that the code is wrong.

- **Signing out of every device, on the account screen** — only an application
  could ask for it (`POST /api/v1/logout`), so a person who lost a phone had to
  change their password, and one without a password had no way. The account
  screen now offers it. An account screen whose session ended elsewhere
  asks to sign in again, where it stopped at an error.

- **Whom to ask for an invitation** — the sign-in screens of a tenant that takes
  invited people only said so, and left whoever had no invitation there. With
  `signup_contact` in the tenant's settings (a line of text, or an email or
  `https` address, which becomes a link) they say whom to ask. The flow answers
  carry it as `signup_contact`, for a login screen of your own.

- **Authway.NET: the keys in the database under a certificate** — the keys
  tokens are signed with were readable by whoever could read the database or a
  backup of it. With `Authway:Keys:Certificate` (a file, or a certificate of the
  machine's store) they are encrypted for it, those already stored included, and
  nobody is signed out. Without the setting nothing changes.

- **Access for an agent, approved once** — a coding agent or a pipeline that
  builds an application needed a person at every step, or the administration
  key. It can now ask for access of its own (`POST
  /api/v1/agent-access-requests`): an owner of the tenant compares a code on the
  console, chooses what it may do and for how many days (90 unless they say
  otherwise), and the agent collects a credential. With it the agent creates
  automation accounts, gives them groups and claims, signs in as them, and
  registers applications — in that tenant, never as or about a person, and with
  every act in the audit log. The console's settings list a tenant's agents and
  end one at once. `@authway/cli` does it from a command line.
  `capabilities.agent_access`. See `docs/api/agent-access.md`.

- **An access token for a sign-in ticket, with no browser** — the token endpoint
  takes an automation account's ticket as the subject of a token exchange and
  answers an access token of the account, good for five minutes, with no refresh
  token. `capabilities.ticket_exchange`. Applications registered before the upgrade
  need their registration at the authorization server brought up to date:
  `POST /api/v1/clients/sync-hydra`.

- **Approving who signs up** — a tenant could let people sign up or not, and
  one that wanted to look at each person first had to invite them all. With
  `signup_approval: admin` a person who may sign up proves their address and
  then waits; an administrator in the console, a people manager on the people
  page or a backend with `admin.invitations:write` approves or refuses.
  Approving sends an invitation, so nothing changes in how accounts are made;
  the application is told `access_denied` while the person waits. New:
  `/api/v1/signup-requests`, the state `waiting` in `GET /api/v1/people`, the
  webhook event `signup.requested`, `capabilities.signup_approvals`. The default
  is `auto`: nothing changes for a tenant that does not set it. A login screen of
  your own needs the `/approval-awaited` page first (`docs/api/login-flows.md`),
  and where it offers signing up by link, a form for `needs_approval`. See
  `docs/FEATURES.md`.

- **Test accounts** — trying an application as people with different
  permissions took a mailbox and a password for each. A development installation
  can now turn on accounts that are signed in to by being chosen on the login
  screen: an administrator describes each with one call (`PUT
  /api/v1/test-accounts/{key}`: name, groups, claims), and a person presses its
  button or a program posts its key to the login flow. The application gets the
  tokens a person would have, with `amr` `["test"]`. Off by default, and the
  server does not start with `AUTHWAY_TEST_ACCOUNTS_ENABLED=true` unless its
  environment is `development` or `staging`. An account's `account_kind` may now
  be `test`. See `docs/api/test-accounts.md`.

- **A provider sign-in can prove the account's address on the way** — an
  account whose address nobody had proved is not linked to a provider account
  (0.20.0), and the sign-in ended at the application with `access_denied` and
  no way on. The login screen now offers to email the account's address a link
  (`/confirm-address`, `POST /api/v1/login-flows/{flow}/address-proof`), and
  the person continues the same sign-in. An account that already has a password
  is sent a password reset, since whoever set it had not proved the address.
  Sessions open on the account end first. An account that already signs in with
  a passkey or another provider account is not offered this.
  A login screen of your own needs the `/confirm-address` page.
  `docs/FEATURES.md` says how to count the accounts it can concern.

- **A page for the person who looks after a company's people** — a tenant that
  takes people in by invitation needed an administrator for every arrival and
  departure. An account marked as a *people manager* now does it on the login
  screens' `/people` page: invite, resend and cancel, suspend, delete, send a
  password reset, and name other managers — within their own tenant, and with no
  access to the console. The last active manager cannot be removed there. Name
  the first in the console, or with `"people_manager": true` at
  `PUT /api/v1/users/{id}`; an application learns it from the claim
  `people_manager` and links to the page. See `docs/api/account.md`.
  `people_manager` is a reserved claim now: a stored claim of that name is no
  longer issued.
- **Authway.NET** answers `last_login_at` for an account (it was always `null`)
  and records invitations in the audit log.

- **Sessions that go on while they are used** — a browser application that
  signs in silently sent its user to the sign-in screen 30 days after they
  signed in, however often they used it. A tenant that sets `sliding_sessions`
  (console: Settings) has a session's length counted from its last use, up to
  180 days after the sign-in. Off by default; sessions opened before it is
  turned on are unaffected.
- **Login domains served without an operator** — a tenant proved its own host
  and then had to ask an operator to add it to the login screen's hosting. Given
  the Cloudflare Pages project of the login screen (`AUTHWAY_LOGIN_HOSTING_ACCOUNT_ID`,
  `_PROJECT`, `_API_TOKEN`), the API adds a host when it is proved, takes it off
  when the proof ends, and shows the tenant its `CNAME` target and how it stands
  (`hosting`). At most 95 hosts, 10 of one tenant, unless configured otherwise;
  past that, `409 login_domains_full`. Off without a token.
- **A way to sign up on the login screen** — a tenant with `signup_mode: open`
  created an account at the first emailed sign-in, but nothing on the screen
  said so. The screen now links to `/sign-up`, which names the domains an
  address may be in (`signup_domains` in the login form's answer, from the
  tenant's `allowed_domains`). A login screen of your own needs nothing: the
  field is an addition.
- **Groups in the console** — a page lists a tenant's groups, and a group's page
  adds people found by name or address, removes them (with an undo), and renames
  or deletes the group. `GET /api/v1/groups` takes `q`, some of a name.
- **Groups on the people page** — a people manager sees the groups each person is
  in and, where the tenant sets `people_managers_edit_groups` (console:
  Settings; off by default), puts people in them and takes them out
  (`/api/v1/people/{id}/groups/{group}`). An application may give a group a
  great deal, so being a people manager alone does not allow it, and putting
  someone in one needs a recent sign-in.
- **Users are searched, not just looked up** — `POST /api/v1/users/search`
  takes `text`, some of a name or an address, in pages, as well as a whole
  `email`; its answer says how many there are (`total`). The console's user list
  used to search only the page it showed.
- **Groups of a tenant's people** — two applications of one tenant each kept
  the same team, and the one that was not told went on showing what it should
  not. A tenant's backend (`admin.groups:read`, `admin.groups:write`) or an
  administrator now keeps groups at `/api/v1/groups`; an application whose
  client has the scope `groups` gets the ids of a person's in the tokens, at
  most 50 (`groups_overage` past that); and `group.*` webhook events say when
  one changes. See `docs/api/groups.md`. `groups` and `groups_overage` are
  reserved claims now: a stored claim of either name is no longer issued. The
  authorization server's settings change (`configs/hydra.shared.env`): publish
  it too.
- **The console at more than one address** — `AUTHWAY_APP_CONSOLE_URL` takes
  several addresses, separated by commas, and a sign-in returns to the one it
  began at. At a login domain the system tenant has proved, it opens on that
  domain's screen. `deploy/cloudflare/console/` serves the console under
  `/console` of another host.

- **Authway.NET has groups and test accounts** — the same API, scope, claim and
  screens as above, kept with the administrator key as that edition has no
  service credentials and no webhooks. Test accounts are turned on with
  `Authway__TestAccounts__Enabled=true` where `ASPNETCORE_ENVIRONMENT` is
  `Development` or `Staging`, and take no `claims`, since the edition stores
  none for anyone.
- **Authway.NET: a company's own people sign up by themselves** — name the
  company's email domains (`Authway:Signup:Domains`) and a person with such an
  address asks for a link at the sign-in screen, proves the address by opening
  it and chooses a password. Nobody approves it; everyone else is invited by an
  administrator. The settings `allowed_domains`, `signup_mode` and
  `invite_scope` can be changed in the console. Contract:
  `POST /api/v1/login-flows/{flow}/sign-up`, `signup_link` in the login flow
  and in the capabilities, `self_requested` on an invitation. The sign-in
  screens have to be of this version.

### Changed

- **A sign-out in a browser ends what was given in that browser, not on every
  device** — signing out of any web application ended the tokens of all the
  person's devices, so command-line tools and desktop apps elsewhere lost their
  sign-in without a word. A sign-out through the logout endpoint now ends what was
  given in that browser, on every web application and however often the person
  signed in there. Other devices go on, and so does an application installed on
  the device that signed in with the browser (a public client whose every redirect
  URI is a loopback address, `localhost` or a scheme of its own), unless it is the
  one that signs out. `POST /api/v1/logout` still ends everything: **if your
  application's sign-out is meant to do that, call it**.
  - The `user.logout` audit entry says how far a sign-out went (`scope`: `session`
    or `everywhere`) and which application asked (`client_id`).
  - Browsers get a cookie that tells one from another (`authway_browser_id`) and
    says nothing about who uses it.
  - Upgrading: what was given before the upgrade in an earlier session of the same
    browser is not known to belong to it, and goes on until `POST /api/v1/logout`.
    In Authway.NET that holds for everything given before the person signs in again;
    until they do, their sign-out ends everything, as it did.
  - Migration 083 adds the table `session_grants`, which the token hook fills: a
    deployment without one (`AUTHWAY_HYDRA_TOKEN_HOOK_KEY`) ends only the consents
    people were asked for.
- **A refreshed token says the groups of now** — `groups` kept what was so at the
  sign-in for as long as an application refreshed, so somebody taken out of a
  group stayed in it there until they signed in again. The groups are now read
  whenever a token is issued, as roles are and as Authway.NET does.
- A console account can no longer take away the last operator in force, nor
  suspend or delete that account, its own included (`409 last_operator`); the
  admin key still can.
- **`roles` is a claim of Authway's own** (breaking) — a backend can no longer store
  a claim of that name for a user (`400 reserved_claim`), and one stored before is
  no longer issued. Use another name for it, or
  [roles of the application](docs/api/application-roles.md).
- The sign-in screens show sooner: telemetry (Application Insights) is loaded
  after the page instead of with it, a fifth less to download first, and the
  browser connects to the API while the app is still downloading. The console
  loads its telemetry the same way.
- **The sign-in screen no longer lists scopes** — it showed the names an
  application had asked for (`openid, profile, email`), which mean nothing to the
  person reading them. What an application is given is asked on the consent
  screen, in words. `requested_scope` stays in the flow answer.

- **Who may sign up and who may be invited are two settings** — `allowed_domains`
  held both, so a company that let its own domain in could not invite a partner
  from outside it. A tenant's `signup_mode` is now `closed`, `domains` or
  `open`, and `invite_scope` is `domains` or `any`. Existing tenants go on as
  they were (migration 073). Breaking: the value `invite_only` is `closed`, in
  the settings, the login flow, the mail requests and
  `capabilities.signup_modes`; `open` with `allowed_domains` is refused, being
  `domains` now; and an unknown value is refused rather than read as invitation
  only. A login screen of your own that reads `signup_mode` has to know the new
  values: deploy it with the API. After a rollback, set a tenant that is
  `domains` back to `open`.
- **An invitation link handed over does not prove the address.** An Authway.NET
  installation that sends no mail answers an invitation with its link; the
  account made from such a link now has `email_verified: false`. An application
  there that insists on a verified address must stop doing so.
- **The system tenant may have login domains** — the tenant whose accounts sign
  in to the console was refused them (`403 not_allowed`), although an
  organization may use the same accounts for its own applications. An operator
  or the admin key registers, proves and removes them; the account screen
  stays on the deployment's own, and so does a console served nowhere else.
- **An emailed sign-in link opens at the login domain** — it opened on the
  deployment's screen even when the sign-in had begun at the client's own host.
  It now opens at that host while its proof holds, and is redeemed only while it
  does (`403 link_lapsed`). A login screen of your own copy at the host needs the
  `/magic-link` page, which the login UI has.

### Removed

- **`@authway/client`: the options `useDPoP` and `maxAge`** — neither did what it
  said. `useDPoP` sent a proof that the authorization server does not bind tokens
  to, and took the ordinary bearer token that came back without a word: **tokens
  of an application that set it were never bound to a key**. `maxAge` was read by
  nothing. Leave both out of the configuration; what the application does stays
  the same.
- **`@authway/client`: the clean-up of what versions before 0.5.0 left** — those
  kept tokens in `localStorage` under keys that named no client. An application
  that ran one within the lifetime of its refresh tokens (30 days unless set
  otherwise) moves to 0.6.1 first, which removes them.
- **`@authway/client`: handing a popup's answer over through `localStorage`** — it
  was meant for a popup cut off from the page that opened it, and never ran there.
  Where that happens, sign in with a redirect.
- **The console's shared password** — whoever knew it administered every tenant,
  and no record said who that was. People sign in to the console with an account
  of their own; `POST /admin/login`, `/admin/logout`, `/admin/validate`,
  `/admin/info` and the setting `AUTHWAY_ADMIN_PASSWORD` are gone, and the actor
  type `admin_session` and the actions `admin.login_success` and `admin.logout`
  appear in earlier records only. **Before upgrading** a
  deployment that signs in with the password, set `AUTHWAY_APP_CONSOLE_URL`;
  after it, invite the first operator with the admin key (below; on premises
  `sh first-operator.sh you@example.com`). Take the setting out of your
  configuration. Migration 082 drops the table `admin_sessions`: after it, an
  image from before this version does not work with the database.

### Fixed

- **"Back" after signing in or out showed an error** — the sign-in and sign-out
  screens stayed in the browser's history with a request that was over, so going
  back ended on "an error occurred" although all had gone well. They give their
  place to the application now. At such an address, and on a form the browser
  brings back after the sign-in was finished at a provider, the screen says that
  the sign-in or sign-out is over. `GET /api/v1/login-flows/{flow}` answers
  `410 flow_expired` for a flow somebody signed in to, as documented; it offered
  the form again, and a second sign-in there failed at the application. A screen
  of your own: follow `redirect_to` with
  `location.replace()` ([login flows](docs/api/login-flows.md#answers)).
- **Authway.NET's image holds no Windows files** — it was published for every
  platform at once, and so brought native libraries for Windows that nothing in
  it can load, under terms of their own. It is built for its own platform now;
  PostgreSQL and SQL Server are connected to as before.
- **`@authway/client`: a sign-in that is over is given up** — when the provider
  refused a renewal for good (`invalid_grant`, `access_denied`), `getAccessToken()`
  threw `ApiError` and sent the same refresh token at every call. It forgets the
  tokens and throws `LoginRequiredError`; a provider that does not answer is an
  `ApiError` as before.
- **`@authway/client`: tabs that share `localStorage`** — a tab that found another
  user's tokens there went on with them while showing the first user; it now throws
  `LoginRequiredError`. A tab that found tokens which had run out handed them out;
  it renews them.
- **`@authway/client`: a window opened by another page can sign in by redirect** —
  its answer was taken for a popup's: it was sent towards the page that opened the
  window, and the window closed. A window keeps the answer to its own request.
- **`@authway/client`: importing the package runs nothing** — it handled a popup's
  answer on import, which only `@authway/client/popup-callback` is meant to do.
  An application that signs in with a popup and relied on this calls
  `AuthwayClient.handlePopupCallback()` when it starts, as the guide says;
  `@authway/react` does it itself.
- **Registering an application again after the authorization server did not answer**
  — `POST /api/v1/clients` answered `500`, and when the server had finished the
  registration after all, the same `client_id` could not be registered any more.
  It is now `503 temporarily_unavailable`, and the same request may be sent again;
  what the first try left at the server is removed then, or by
  `POST /api/v1/clients/sync-hydra`. A `client_id` that a machine-to-machine
  client or a service credential has is refused with `409 client_id_taken`.

- **A login domain served from elsewhere looked unfinished** — a host that shows the
  login screen without pointing at the deployment's own hosting stayed `pending`
  for ever, and the console asked for a `CNAME` record nobody needed. It is
  `elsewhere` now: Authway looks at the host and finds the login screen there.
  Migration 081 allows the status.

- **Signing out of the console left support access open** — the tenants an operator
  had entered stayed open to the account until the hour was over. Signing out now
  ends them, and the tenant's audit log says so.

- **An operator who made a tenant was sent back by it** — the console opened the new
  tenant without support access and got `403`. It now asks for the reason, as for
  any other tenant.

- **An invitation accepted at the same moment as it was revoked or sent again** was
  marked revoked or open afterwards. The change is made only while the invitation is
  open; otherwise the answer is `409`.

- **A new development copy starts from the documents alone** — the Quick Start
  left both UIs without their dependencies, and the setup guide read an
  invitation's token from a column that does not exist and called the
  administrator API without its key. It now installs everything, says where the key
  and the tenant's id come from, and takes a new copy to its first user, a
  registered application and a sign-in.

- **`start-dev.ps1` and `stop-dev.ps1` stop only Authway's own servers** — starting
  force-stopped whatever program held port 3000, 3001 or 8080, and stopping left
  the API running. Another program on one of those ports is now named and left alone.

- **Authway.NET: suspending again finishes a suspension** — when a suspension was
  saved but the account's sessions could not be ended, repeating the call answered
  200 and left them. It ends them now. Audit entries about an account are recorded
  under one spelling of its id, however the caller writes it.

- **Ending every session ends the sign-ins on their way too** — a sign-in that had
  passed every factor and waited for the tenant's documents, or whose answer the
  browser had not followed yet, could still be finished after the person signed
  out everywhere or an administrator removed a lost passkey, and opened a new
  session. It now starts over.

- **Events about the second factor name the account as a `user`** — the audit
  entries and `user.mfa_enabled`/`user.mfa_disabled` events said
  `resource.type: user_mfa`, a type no document lists, so a receiver that keeps to
  the documented ones dropped them.

- **Telemetry carried the tokens of emailed links** — where Application
  Insights was configured, the screens reported their own address and the
  requests they made as they were: the token of an invitation or a password
  reset, an authorization code, a flow id. Queries, fragments and values in paths are
  now taken out before anything is sent.

- **A machine-to-machine token for nobody** — a client that put `/oauth2/token`
  behind the issuer instead of reading `token_endpoint` from discovery reached the
  authorization server's own endpoint, and without an `audience` in the request got
  a token for no resource server, answered `200` and refused by every API. Where
  the issuer's address is routed to the API (the edge rule in
  `deploy/cloudflare/discovery` now covers that path) the answer is the same as at
  the named endpoint; elsewhere the request is refused. An `audience` or `scope`
  sent without a value counts as omitted. When upgrading, put the route up first.

- **Discovery named an endpoint Authway does not offer** — the document listed the
  authorization server's draft of verifiable credentials
  (`credentials_endpoint_draft_00`). It no longer does.

- **Asking for another mail from a link that has expired** — the page of an
  expired address-confirmation or password-reset link asks for the address and
  says a new mail is on its way. For an address with an account in more than one
  tenant none was sent, because the page did not know which account was meant.
  The links now name the application they were asked from, and the page asks
  with it. A login screen of your own that opens these links can do the same with
  the link's `client_id`.

- **Signing in with the application open in two tabs** — a browser can finish
  only the sign-in it opened last for an application, so on the screen opened
  earlier the right password ended in `request_forbidden` at the application.
  The login and consent screens now start such a request over when the user
  comes back to it, and go straight on if they signed in in the other tab. The
  answers of `GET /api/v1/login-flows/{flow}` and `/consent-flows/{flow}` carry
  the address, `restart_to`; a login screen of your own should do the same
  (`docs/api/login-flows.md`).

- **A failing DNS no longer slows every sign-in at a login domain** — once a
  day's proof was due to be read again and the DNS did not answer, each sign-in
  waited up to five seconds for it. One in five minutes tries now.

- **An invited person who comes in another way has accepted** — someone invited
  who signed in with an emailed link or a provider, without opening the
  invitation, got their account while the invitation stayed `pending` until it
  expired. It is now `accepted`, by them.

- **A session ends on the server too** — the authorization server leaves the
  end of a session to the browser, which drops its cookie; a copy of the cookie
  went on signing in after the tenant's `session_timeout`, for up to 30 days.
  Authway now keeps the end of each session and asks for a sign-in after it.
  Sessions opened before the upgrade end after 30 days at the latest. A session
  Authway has no record of asks for a sign-in: a deployment that keeps sign-in
  state in the process instead of Redis signs its users in again after a restart.
- **A deleted tenant's login domains go with it** — they stayed registered and
  proved.
- **A password reset that first proves an address hands the account over
  whole** — passkeys and provider accounts added before anyone had proved the
  address stayed after the reset, and with them whoever had added them. They
  are removed now, with unused sign-in tickets, delegations and the second
  factor; a reset for an address already proved removes nothing.
- **An emailed link that first proves an address hands the account over too** —
  a verification link and a sign-in link marked the address proved and left the
  password, passkeys and provider accounts someone had added before. A
  verification link of such an account now answers `409` with
  `password_reset_required` and a `reset_token`: its reader chooses a new
  password, which proves the address and removes the rest, and nothing changes
  until they do. A sign-in link removes the earlier ways in, ends the account's
  sessions and tells the owner by mail. Accounts nobody had used, and addresses
  already proved, are unaffected. A login screen of your own has to follow the
  `409` to its password reset page.
- **A sign-in waiting for its second factor or the terms ends when the password
  changes** — or when the account's address is first proved. It was begun with
  what no longer signs in, and could be finished for ten more minutes.
- **An answer held back does not outlive the password it rests on**: the
  authorization server opens the session when the browser follows the answer to
  a sign-in, so one followed only after the account's sessions had ended opened
  another. The consent, a reuse of the session and the exchange of the code now
  ask whether the password was replaced, the address first proved or the account
  suspended since.
- A mailed link leaves an account a program operates as it is: no verification
  mail is sent for it, and a password reset does not end its tickets.
- **An outage of the authorization server is not a refused token** — when a
  bearer token could not be checked, the administration API and the account API
  answered `401 unauthorized`, which tells a caller to throw the credential
  away. They answer `503` with `temporarily_unavailable` now and record the
  cause in the log; `401` is left for a token that is not active.
- The invitation form's labels name their inputs, so assistive technology
  reads them.

### Security

- **`@authway/client`: a sign-in checks the ID token it brings** — the client sent
  a `nonce` and never compared it, and took an ID token whatever issuer, client or
  expiry it named. It checks all of them now, before any token is kept: one that
  does not agree is refused with a `TokenError` of the code `invalid_id_token`.
  When a renewal brings the ID token of another user, issuer or client, the tokens
  are forgotten and `LoginRequiredError` is thrown; before, the page went on as
  that other user.
  - A device whose clock is ahead by more than an ID token's lifetime can no longer
    sign in. `leeway` (60 seconds) says how far apart the clocks may be, and `0` is
    now taken as it is written.
  - `state` and `nonce` are the client's own: a login call that names them in its
    options no longer replaces them.
  - A renewal whose answer carries no ID token keeps the one there was, instead of
    failing.
- **`@authway/client`: a popup login takes only its own answer** — it took a
  message from any origin that contained `localhost` or `127.0.0.1`, such as
  `https://localhost.attacker.example`, and an error without comparing the `state`:
  another site could end a login on its way and choose the words shown for it. It
  takes an answer from the application's own origin only, and an error as much as
  a code has to carry the login's `state`; anything else is left alone and the
  login goes on waiting.
- **`@authway/client`: signing out is not undone by a renewal on its way** — an
  answer that arrived after the sign-out put the tokens back. With
  `cacheLocation: 'localstorage'` that holds for a sign-out in another tab too. A
  sign-in that brings no refresh token no longer keeps the one of the sign-in
  before it.
- **Changing a password ended only some of the other devices** — with it, turning
  on a second factor and every other act that signs out the other sessions. A
  device that had signed in without being asked for consent, its answer being
  remembered, kept its access and refresh tokens, and an application registered
  for back-channel logout was not told of its session. All of them end now. What
  was given before the upgrade is no longer refreshed once its session has ended.
  Authway.NET was not affected.
- **The audit log no longer holds sign-in flow ids** — completed sign-ins, consents
  and accepted terms were recorded with the id of the flow they finished. The log
  is kept for long and read by many; what identifies a sign-in in progress has no
  place in it.

- **Another site cannot show the sign-in, consent or console screens in a
  frame** — the static hosts served them without saying so, and a page that lays
  its own over a framed consent screen can have a person approve what they do
  not see. Azure Static Web Apps, Cloudflare Pages, the container images, the
  on-premises proxy and Authway.NET now answer `frame-ancestors 'none'`,
  and `Referrer-Policy: same-origin`, so that the token in the address a mailed
  link opens is told to no other site. A login screen you host yourself needs
  the headers too. Silent sign-in in a hidden
  frame (`prompt=none`) shows no screen and is not affected.

## [0.20.0] - 2026-12-16

> Minor. The single-tenant .NET edition becomes installable — it runs outside
> development, answers over https, signs people in with passkeys, invites
> without mail and ships as a container image (`ghcr.io/iyulab/authway-dotnet`).
> An application's login screen can live on its own domain (sign-in, consent,
> sign-out, passkeys and mail links). Also: passkeys and several provider
> accounts per person, resource indicators, client ID metadata documents,
> accounts without mail, machine-to-machine clients issued by a tenant,
> Korean and English throughout. Migrations 052 to 068 — 057 drops columns,
> in a deployment of its own. Breaking before 1.0: see «Changed» and «Removed».

### Added

- **Authway.NET as a container image** — `deploy/dotnet/Dockerfile` builds the
  single-tenant edition and its sign-in screens into one image that runs as
  an unprivileged user on a read-only root file system; give it a database
  and a proxy that ends TLS (`deploy/dotnet/README.md`). A product release
  publishes it as `ghcr.io/iyulab/authway-dotnet`, and CI starts it on every
  change (`deploy/dotnet/smoke.sh`).
- **Mail links open at the application's login domain** — an invitation that
  names a client with a proved login domain links to the accept page at that
  host, and a password reset asked from that client's sign-in screen links to
  the reset page there, so the person stays on the address they sign in at.
  The invitation or reset remembers the host, and its token is redeemed only
  while the tenant still proves it — `403 link_lapsed` once the host lapsed or
  another tenant took it — and, from a browser, only from that host (without
  cookies) or the deployment's own origins — `403 origin_not_allowed`
  otherwise. Migration 068 adds `link_host` to invitations and resets. Verification mail, emailed sign-in, and an invitation or a reset
  that names no client still open at the deployment's screen. A login screen
  served at a host must answer `/invitation/accept` and `/reset-password`, as
  every build of the login screen does.
- **An installation without mail can still invite people** — where no mail
  server is configured (the single-tenant edition may run without one),
  creating or resending an invitation answers with the invitation's link,
  `accept_url`, for the administrator to give the person; the console shows it
  once, with a copy button. The token is still kept only as a hash, so the link
  cannot be shown again — resending makes a new one. An installation that sends
  mail never answers with the link.
- **The single-tenant edition can be named** — `PUT /api/v1/tenants/{id}`
  takes `name` (2–255 characters), and the invitation screen and mail say it,
  instead of "Default".
- **Login domains in the console** — a tenant's owners register a host under
  *Settings → Login domains*, see the TXT record that proves it, prove it and
  remove it there, and choose a client's login domain in its form. A guide for
  applications, `docs/LOGIN_DOMAINS.md`, walks through the whole setup.
- **A sign-out opens at the application's login domain** — when a client that
  names a proved login domain asks for a sign-out, its sign-out screen opens at
  that host, as its sign-in and consent screens do, and that page may call the
  logout flow route without cookies. A sign-out that names no client stays on
  the deployment's screen, and so do device codes.
- **Passkeys at a login domain** — a passkey belongs to the host it was made
  at, so a client's own sign-in host now has passkeys of its own: once a
  sign-in there is accepted, the answer may be `next: passkey_offer`, and the
  screen makes one through `/login-flows/{flow}/passkey-offer/begin` and
  `/finish` (single use, five minutes) or goes on to `redirect_to`. Such a
  passkey signs in only at that host, is never an account's last way in, and is
  deleted with the host or when another tenant proves it. The account's
  passkey list marks it with `login_domain`. A sign-in answer can now be a
  `PasskeyOffer`: a screen that handles only `redirect` must follow its
  `redirect_to` too.
- **The single-tenant edition signs people in with passkeys** — the account
  screen registers and removes them, the login screen offers them beside the
  password form, and an administrator can remove a lost one. Offered where the
  screens' host is a domain name; `capabilities.passkeys` says so.
- **An administrator can recover an account from a lost passkey** —
  `GET /api/v1/users/{id}/passkeys` lists an account's passkeys and
  `DELETE /api/v1/users/{id}/passkeys/{passkey}` removes one, even the account's
  last way in (admin key only; audited as `user.passkey_revoked`, and the
  account is told as when it removes a passkey itself). An account left with no
  way in may be given a sign-in ticket again, so a person on an install without
  mail can enroll a new passkey instead of the account being re-created.
- **A tenant's service credential can invite people** — scope
  `admin.invitations:write` lets an application's backend create, list, resend
  and revoke its tenant's invitations (`/api/v1/invitations`), naming only the
  tenant's own applications. Until now invitations took the administration key
  or the console, so an application that admits its own users had to keep the
  administration key in its runtime, or could not send them in production.
- **Invitations are recorded in the audit log** — `invitation.created`,
  `invitation.resent` and `invitation.revoked`, with who did it. An invitation
  sent with the administration key or a service credential names no inviter,
  so nothing recorded who had sent it.

- **Which clients the authorization server holds differently** —
  `GET /api/v1/clients/engine-drift` (operator only, read only) lists the
  clients whose record at the authorization server differs from the one
  Authway writes, field by field, and those it does not hold at all. Every
  create and update rewrites the whole record, so a difference left by a write
  that did not go through Authway would otherwise show only when an unrelated
  update changed it. An operator's console account sees the clients of the
  tenants it is a member of or has opened support access to.
- **An application's login screen on its own domain** — a tenant registers a
  host for its login screen (`POST /api/v1/tenants/{id}/login-domains`) and
  proves it controls it with a DNS TXT record at `_authway-challenge.<host>`
  (`…/login-domains/{host}/verify`). A client that names the host
  (`login_domain`) has its sign-in and consent screens open at
  `https://<host>`, which may call the login and consent flow routes from a
  browser without cookies, and is not offered passkeys there. A host belongs to
  the tenant that proves it — registering claims nothing, so no tenant can
  keep a host's owner out by registering it first; IP addresses, single-label
  names and the deployment's own hosts are refused. A proved host is read again
  at most once a day; one whose record is gone, or cannot be read for four
  days, stops being used. Sign-out, device codes and pages opened from
  mail stay on the deployment's own screen. Capabilities say `login_domains`.
  Not offered by the single-tenant edition.
- **An administrator can create an account without an invitation mail, and
  sign it in with a single-use ticket** — every account started from an
  invitation, completed from the mail it sent, so neither a program that drives
  a real browser nor the first person of an install without mail could have
  one. `POST /api/v1/users` (administration key, console, or a tenant service
  credential with `admin.users:write`) creates an account of kind `person` or
  `automation`; `POST /api/v1/users/{id}/sign-in-tickets` returns a ticket good
  once, for two minutes, at one of the tenant's applications; and
  `POST /api/v1/login-flows/{flow}/ticket` signs it in to that application's
  ordinary authorization request — the ticket travels in the body, never in a
  URL. An `automation` account signs in by ticket only (every other way in,
  a password set through its mailbox included, is refused as a wrong password
  is), gets no session, owes no documents, and its tokens say
  `account_kind: automation`; a tenant allows such accounts with
  `settings.automation_accounts` (off by default). A `person` account gets a
  ticket only until it has a way in of its own (a password, a passkey, a
  provider account or a proved address), and the login screen takes it under
  «Have a one-time sign-in code?»; from that session the account screen adds a
  passkey or a password. `amr` is `ticket`. Offered when
  `capabilities.administrator_created_accounts` is true. The single-tenant
  edition offers it too: its tenant keeps `automation_accounts` as its one
  setting (`GET`/`PUT /api/v1/tenants/{id}`), and having no account screen, a
  person's account there signs in by a new ticket each time until it has a
  password. See `docs/api/login-flows.md`.

- **A client can bring its own registration (OAuth Client ID Metadata
  Document)** — a client such as an MCP client on someone's machine could only
  sign people in after an administrator registered it. A client may now use the
  https address of a document describing it as its `client_id`; a tenant lets
  such clients in by the address prefixes an operator lists for it
  (`PUT /api/v1/tenants/{id}/client-metadata-policy`, operators only, empty by
  default). A
  client let in is registered as a public client of that tenant, with the
  audience, scopes and access token format the tenant set — never taken from
  the document — and kept
  in step with its document; turning it off, or taking its prefix off the list,
  ends it. Its document is read over https only, from public addresses, without
  following redirects, within 5 KB and 5 seconds. A loopback redirect URI
  without a port takes any port (RFC 8252). Discovery says
  `client_id_metadata_document_supported` and `capabilities` says
  `client_metadata_documents`. Not offered by the single-tenant edition.
- **The authorization endpoint is the API's** — discovery's
  `authorization_endpoint` is now the API's `/oauth2/authorize`, which sends
  every request on to the authorization server's own unchanged (a client named
  by its document is let in first). A client that kept the old address keeps
  working. The discovery documents served at the issuer are the API's (the
  routing in docs/DEPLOYMENT.md), and the on-premises bundle routes
  `/oauth2/authorize` to the API. The authorization server keeps returning
  from the login and consent steps to its own endpoint.
- **Resource indicators (RFC 8707)** — a client can name the resource server a
  token is for with the standard `resource` parameter, which MCP clients send
  at the authorization request, the code exchange and every refresh. It was
  passed over: the token named the client's registered audiences whatever the
  request said. Now a `resource` value is one of the client's registered
  audiences, compared as an exact string, and the token's `aud` is what the
  authorization request named, for every token of the grant. A value that is
  not registered, not an absolute URI or has a fragment is refused with
  `invalid_target` — at the application's redirect URI before anyone signs in,
  or in the token response. A token request that sends `resource` names the
  grant's resource servers exactly; a token for fewer is asked for at the
  authorization request. A token exchange does not take `resource`.
  **To check before upgrading**: a client that already sends `resource` gets
  `invalid_target` unless the value equals one of its registered audiences
  character for character. A code exchange, or a refresh by a client with
  credentials, that names other resource servers than the grant's can spend
  the code or the refresh token without handing over a token: the client
  signs the person in again.

- **A client can send its secret as HTTP Basic credentials** — a confidential
  client could only send its secret in the request body (`client_secret_post`),
  while RFC 6749 §2.3.1 requires a server that issues secrets to take HTTP
  Basic, and most OAuth libraries send Basic unless told otherwise; such a
  client was refused at the token endpoint. `token_endpoint_auth_method` now
  also takes `client_secret_basic`, which discovery lists. The authorization
  server takes the method a client is registered with only, so a client
  registered for Basic is refused the body and the other way round; an update
  may move a client between the two (its secret stays), and the console offers
  the choice. Left out, a confidential client still sends its secret in the
  body.

- **A tenant's backend issues machine-to-machine clients for its own APIs** — an
  administrator registers, per tenant, the APIs (audiences) it may issue for, the
  scopes each allows, and how many clients it may hold and how long one lives
  (`GET`/`PUT /api/v1/tenants/{id}/m2m-policy`); the tenant's service credential
  (scope `admin.m2m-clients:write`) then issues, lists and revokes `client_credentials`
  clients at `/api/v1/m2m-clients`, only within that registration — every scope
  must be allowed by every audience the client names. Their tokens carry the
  tenant and the client's metadata under `ext`, are not issued once the client is
  revoked, has ended or is no longer covered, and stop being good at their next
  introspection. Offered when `capabilities.m2m_clients` is true; see
  `docs/api/m2m-clients.md`. `AUTHWAY_LIMITS_M2M_ISSUE_PER_HOUR` bounds how many
  one service credential asks for in an hour (default 60); `AUTHWAY_LIMITS_M2M_CLIENTS_PER_TENANT` sets how many
  a tenant holds when it names no limit (default 1000).

- **Each authorization-server app's connections to a shared database can be capped** —
  `HYDRA_DATABASE_MAX_CONNS` for the public app and `HYDRA_ADMIN_DATABASE_MAX_CONNS`
  for the admin app in a target's `.env`; `publish-hydra` puts them into each app's
  connection string.

- **The owner is told when how their account signs in changes** — a password
  set, changed or reset, a passkey added or removed, a second factor turned on or
  off, a provider account connected or disconnected: the account's address now
  gets one notice saying what changed, when, and what to do if it was not them.
  It has no link and no secret in it, goes only to a verified address, follows the
  language of the request that made the change, and is sent at most ten times an
  hour per account. It is a shared message (`signinchange` in `@authway/mail`),
  so every implementation writes the same notice.

- **The connections the API holds open can be capped** — the pool opened up to
  100 connections per instance, more than a database server shared with other
  applications can give one of them. `AUTHWAY_DATABASE_MAX_OPEN_CONNS` sets the
  most an instance holds (default 100, unchanged for a server of its own); the
  deploy scripts pass it on when the target's `.env` names it.

- **The ceiling for redeeming emailed tokens can be raised** — one network
  address may accept an invitation, reset a password or confirm an address 60
  times in 15 minutes, which an office onboarding a team stays far below but a
  run of the conformance suite, one user per scenario from one address, reaches
  exactly. `AUTHWAY_LIMITS_REDEMPTIONS_PER_15_MINUTES` sets it (default 60, the
  value people run with); CI raises it for the suite.

- **The .NET server works behind a proxy that ends TLS** — it took the address it
  tells people to use (the issuer, the redirects, the https it insists on) from
  the request it saw, which behind IIS, a load balancer or an ingress is plain
  http for the proxy's own address. `Authway:Proxy:ForwardedHeaders` now reads
  `X-Forwarded-Proto`, `-Host` and `-For` from the proxies named in
  `Authway:Proxy:KnownProxies` and `KnownNetworks` (the same machine when none is
  named). Off by default: anyone can send those headers, so they are believed
  only from the proxies an installation names.

- **The sign-in screen says who can sign in** — a tenant takes people in by
  invitation only unless it chose otherwise, and someone who cannot sign in
  used to find that out nowhere. The login flow now carries the tenant's
  `signup_mode` (`invite_only` or `open`, the values of
  `capabilities.signup_modes`), and so do the answers to a request for an
  emailed link that names an application (`client_id`: a password reset, a new
  verification link) or belongs to a flow (an emailed sign-in link). It is a
  fact about the tenant, so the answer is the same for an address with an
  account and one without. The login screen shows one line under the form where
  the tenant is invite-only, and the three request screens show it after a
  request. A client that builds its own sign-in screen can read the field the
  same way; nothing that reads these answers needs to change.

- The login flow no longer answers with `tenant_id`, a field the contract never
  listed and no screen read.

- **The contract's types, generated** — `packages/contract/schema.d.ts` is read
  from `openapi.yaml` (`pnpm --filter @authway/contract run generate`; CI fails
  when it is stale), and the administration console takes the shapes of the API
  from it instead of writing them out a second time. Reading the contract that
  way showed more gaps, now closed: a client's `description` is part of the
  contract, an administered invitation always carries `created_at` and
  `updated_at`, and a user always carries `email_verified`, `active` and
  `created_at` — the contract now lists them as always present, as every
  implementation sends them.

- **Two more capabilities** — `capabilities.webhooks` and
  `capabilities.client_provider_apps` say whether an installation has webhooks
  and applications' own social-provider apps (both `true` here). An installation
  that has neither — a single-tenant edition, say — says `false`, and the
  conformance suite skips what it does not offer instead of failing on it.

- **An invitation names the language of its email** — `POST /api/v1/invitations`
  (and `POST /api/v1/invitations/{id}/resend`, whose body is optional) takes an
  optional `locale` (`ko`, `en`; a regional form such as `ko-KR` reads as its
  language) that wins over `Accept-Language`. The one who invites knows the
  language of the person invited; a server calling on an application's behalf
  sends no `Accept-Language`, so the email used to go out in English. A language
  there is no email in is `400 invalid_request` (`field: locale`). Nothing is
  stored. The administration console's invite form offers the language (starting
  as the console's own); `Authway.Client`: `Invitations.CreateAsync(..., locale:)`
  and `Invitations.ResendAsync(id, locale)`.

- **Korean and English everywhere** — the login screens, the administration
  console, the React SDK components, the landing page and the samples are
  available in both languages, chosen by `?lang=`, then the language switcher
  (now on every screen), then the browser, with English as the fallback. The
  document says which language it is in (`<html lang>`). Mail is available in
  English as well (`packages/mail/locales/en.json`) and is worded in the
  language of the request's `Accept-Language`; the login screens and the
  console send the language the person chose. See `dev-docs/languages.md`.

- **Breached password check** — a password that is being set (accepting an
  invitation, changing a password, resetting it) is refused with `400 password_breached` when it is in a
  known data breach. Only the first five characters of its SHA-1 hash are sent,
  to the Pwned Passwords range API or a mirror of it (k-anonymity); the password
  never leaves the deployment. **Off by default**:
  `AUTHWAY_BREACHED_PASSWORD_CHECK=true` turns it on, and
  `AUTHWAY_BREACHED_PASSWORD_API_URL` points a deployment without internet access
  at a mirror. When the service cannot be reached the password is accepted and a
  warning is logged. `capabilities.breached_password_check` says whether it is
  on. See [Configuration](CONFIGURATION.md#breached-password-check).

- **Passkeys** — a user adds a passkey on the account screen and signs in with
  it: the fingerprint, face or screen lock of their device instead of a
  password. The sign-in screen offers it with a button and, in browsers that
  support it, in the address field's autofill, so a user can sign in without
  typing anything. A passkey is a discoverable, user-verified WebAuthn
  credential; an account may have several, they can be named and removed, and
  the account's last way to sign in (a password, a linked provider account or a
  passkey) cannot be removed. A passkey opens only the tenant it was registered
  in. It is a first factor like a password: a second factor and the tenant's
  terms are still asked, and the sign-in reports `amr` `hwk` and `mfa`.
  Passkeys are managed with a token issued to the account screen only
  (`/api/v1/users/passkeys`); signing in uses
  `POST /api/v1/login-flows/{flow}/passkey/begin` and `/finish`. A client offers
  passkeys wherever it offers the password form, and where `enabled_auth_providers`
  names `passkey`; `capabilities.passkeys` says whether the deployment has them.
  Passkeys are bound to the login screen's host (`AUTHWAY_WEBAUTHN_RP_ID`,
  default: that host) — **decide it before users register passkeys: changing it
  makes them stop working**. See [Account](docs/api/account.md#6-passkeys),
  [Login flows](docs/api/login-flows.md) and
  [Configuration](CONFIGURATION.md#passkeys). Needs migration 056.
- **Adding another provider account from the signed-in account** — the account
  screen offers "Add a Google account" (and GitHub, Microsoft, Apple, for the
  providers the application offers): `POST /api/v1/users/connections/{provider}/link`
  answers a one-time address the browser navigates to, the provider answers back
  to the screen, and the screen finishes with
  `POST /api/v1/users/connections/link/complete` and the user's token
  (`GET /api/v1/users/connections/available` lists the providers). The
  provider account may have any address; it is kept with the link, and the
  account's own address and its verification stay as they are. A link started
  from someone else's address and followed in this browser is refused — the
  result only completes for the user it was started for — and the whole thing
  needs a recent sign-in. See [Account](docs/api/account.md#adding-another-provider-account).
- **Accepting an invitation with Google** — when the invitation's application
  lets users in with Google and has credentials for it, the accept screen
  offers "Continue with Google" next to the password form
  (`invitation.sign_in_with` on `GET /api/v1/invitations/token/{token}`; the
  screen navigates to `GET /api/v1/invitations/token/{token}/social/{provider}`).
  The invitation is accepted only for a Google account that has verified
  exactly the address it was sent to; any other account changes nothing (no
  account created or linked, the invitation stays pending) and the screen says
  why. What the screen after accepting shows is read with
  `GET /api/v1/invitations/receipts/{id}` (ten minutes, unguessable id).
- **An invitation that names no application still leads somewhere** — when the
  tenant has exactly one live, enabled client with an https `initiate_login_uri`
  or `client_uri`, the person who accepted is sent there
  (`GET /api/v1/invitations/token/{token}` returns it as `invitation.client`).
  With none, or more than one, nothing is guessed and the screen says so as
  before. The account-created screen also shows the sender's message, as plain
  text, and an invitation sent by no person points at the administrator
  instead of a person who is not there.
- **Support access** — an operator opens a tenant's contents for an hour,
  with a reason: `POST /api/v1/console/support-access` (`GET` lists the open
  ones, `DELETE …/{id}` ends one). The tenant's audit log records its start,
  its end (by the operator, or on expiry) and, on everything the operator
  changes meanwhile, `support_access_id`. See
  [Console accounts](docs/api/console-accounts.md#support-access). Migration
  052 adds the table.
  **The console** asks an operator's account for the reason when it picks a
  tenant (an entry still open is reused), shows a band with the tenant, the
  reason and the time left, and ends it there; when the hour is up it goes
  back to the tenant list.
- **Released images for the on-premises installation** — each product version
  (`v<version>` tag) publishes `ghcr.io/iyulab/authway-api` and
  `ghcr.io/iyulab/authway-web` as `<version>` and `latest`; a host that
  reaches the registry names them in `.env` instead of loading `images.tar`.
  The npm SDK's release tags are now `js-v<version>` (they were `v<version>`
  up to `v0.5.0`).
- **The console turns a tenant off or on from the tenant list** for the
  platform — an operator's console account, the admin password — without
  entering the tenant first (for an operator, without opening support
  access): turning it off asks to confirm. A tenant's own administrators see
  no such control.
- **The two screens as one build output** — `packages/ui` (`npm run build`)
  builds the login UI for the site root and the console for `/console/`, both
  on the page's own origin, into `login/` and `console/`: what an
  installation serving everything on one address ships. The on-premises web
  image now builds its screens with it.
- **The screens' runtime configuration is part of the contract** —
  `packages/contract/runtime-config.schema.json` describes `config.js`
  (`window.__AUTHWAY_CONFIG__`: `apiUrl`, `issuerUrl`,
  `appInsightsConnectionString`), the file a deployment changes instead of
  rebuilding the login UI or the console. An implementation that serves the
  bundled screens serves this file; each screen's tests fail if it reads a key
  the schema does not declare.

### Changed

- **A refused sign-in names the account it was made against** — a
  `user.login_failed` entry whose address, provider account or passkey leads to
  an account now has that account as its `resource_id` (`resource_type` `user`),
  so `GET /api/v1/audit/logs?resource_type=user&resource_id=<id>&action=user.login_failed`
  lists one account's refused sign-ins. The actor stays anonymous with no
  `actor_id` in both editions: the single-tenant edition used to record the
  account as the actor as well, so its refusals showed in the account's
  activity (`/api/v1/audit/users/{id}/activity`), which lists what the person
  did. Sign-ins refused at a suspended or ticket-only account through a sign-in
  provider are recorded too; they were only logged. Entries written before are
  given their account from `details.user_id` by a migration; the copy in
  `details` is no longer written, so a reader that picked it out of `details`
  moves to `resource_id` when this is deployed. The single-tenant edition's
  earlier entries keep the account as their actor. Where the address that was
  tried is kept (`details.attempted_email`, or `actor_email` in the
  single-tenant edition) and the wording of `error_msg` remain the edition's own.
- **Limits on invitation mail** — a service credential may send or resend 100
  invitations an hour (`AUTHWAY_LIMITS_INVITATIONS_PER_HOUR`), then `429`; an
  administrator is not counted. An invitation's `message` is at most 1000
  characters (`400 invalid_request`, field `message`), in both editions.
- **A `client_id` in the form of an address is refused when an administrator
  registers a client** (`400 invalid_client_id`): such an id is the address of
  a client's metadata document, registered from that document only, so no one
  can take the place of the client it describes. Choose a name instead.

- **An introspection answer is not cached on the way** — it now carries
  `Cache-Control: no-store`, as token responses do; a resource server still
  decides itself how long it trusts an answer.

- **`@authway/client`: `audience` reaches the authorization request** — the
  configured `audience` was kept but never sent, so a token was always for
  every API the client is registered for. It is now the request's `audience`
  (APIs separated by spaces), and a `loginWithRedirect` / `loginWithPopup`
  option of the same name overrides it for one sign-in.

- **`@authway/client`: `getAccessToken` takes only `ignoreCache`** — its
  `audience`, `scope` and `timeoutInSeconds` options did nothing: a renewed
  token keeps the APIs and scopes of the sign-in, whatever the refresh request
  names. Remove them from calls; to get a token for other APIs, sign in with
  another `audience`.

- **Mail is worded in the language of the request, English by default** — a
  request without `Accept-Language` (a script, a server-to-server call) now gets
  English mail where it used to get Korean. `mail.Render` chooses the best
  supported language of what it is given and falls back to English.
- **Screens show a refusal in their own language** — the login screens and the
  console translate a refusal by its `code`; the login screens no longer show the
  API's `detail` text, and the console shows it only for a refusal that names a
  form field. The API's refusals themselves are unchanged.

- **A tenant has no `logo` or `primary_color`** — **breaking, before 1.0**. Both
  were kept and returned as given and no screen ever showed them, so they are
  gone from the tenant on `POST /api/v1/tenants`, `PUT /api/v1/tenants/{id}` and
  every tenant a response returns. A request that still names them is not
  refused; nothing is stored. An application's own `logo` (shown on the sign-in
  and consent screens) is unchanged. Nothing to migrate: remove the two fields
  from any code that reads or sets them.
- **Starting a sign-in step and redeeming an emailed link are limited per
  address** — one network address may start a provider sign-in or a passkey
  attempt (`GET /api/v1/login-flows/{flow}/social/{provider}`,
  `POST /api/v1/login-flows/{flow}/passkey/begin`, and the same provider
  redirect from an invitation) up to 120 times a minute, and redeem an
  invitation or a password-reset link (`POST /api/v1/invitations/accept`,
  `POST /api/v1/email/reset-password`, `GET /api/v1/email/verify-reset-token`)
  up to 60 times in 15 minutes, counting every request. Past that the answer is
  `429 too_many_requests` with `retry_after`, for a minute and for 15 minutes
  respectively. The ceilings are far above what a person, or an office signing
  in together behind one address, makes.
- **Asking for a password-reset or verification message is limited** — anyone
  can ask for anyone's address (`POST /api/v1/email/forgot-password`,
  `POST /api/v1/email/send-verification`), and nothing stopped a mailbox from
  being filled that way. One network address may ask 20 times in 15 minutes
  (`429 too_many_requests`), and an account is sent at most 3 messages of a kind
  in 15 minutes however many addresses ask; the answer is the same whether a
  message went out or not, so it still says nothing about the account.
- **A first password is set on the account screen only** — an account that has no
  password (it signs in by link, by a provider or by a passkey) can set its first
  one with a token issued to the account screen and a recent sign-in; any other
  application's token is refused (`403 account_application_required`). Before,
  an application could make a sign-in recent by asking the user to sign in again
  and then choose a password for them, which signed it in to the account from
  then on. Changing an existing password is unchanged: the current password is
  the proof, whoever holds the token.

- **An account can sign in with several provider accounts** — links to Google,
  GitHub, Microsoft and Apple are rows of a new `user_identities` table
  (migrations 054 and 055 copy and reconcile the old provider columns), so an
  account may have two Google accounts, or a Google and a GitHub one, each found
  by its own. `GET /api/v1/users/connections` lists one entry per link —
  `{ id, provider, email, linked_at }`, where `email` is the address the
  provider reported — instead of one per provider, and
  `DELETE /api/v1/users/connections/{connection}` takes the link's `id` (a
  provider's name still works while the account has one account there; with
  several it answers `409 several_connections`). The account's last way to sign
  in still stays. Adding a second account from the signed-in account's screen
  follows; the provider columns were kept at each provider's oldest identity
  until migration 057, which drops them (with the unused `users.picture` and
  the tenant `logo` and `primary_color` columns).
- **A sign-in no longer links to an account whose address is unverified** — a
  provider account with a verified address used to be linked, and mark the
  address verified, on an existing account that nobody had proved the address of
  yet, so whoever held such a provider account could take the account before its
  owner used it. The sign-in is now refused (`access_denied`, audit reason
  `account_not_verified`) until the account's address is verified by its email
  link. An account in use whose address was never verified is refused too:
  its owner opens the verification link, or resets the password, once.
- **An address is one address whatever the case of its letters** — accounts
  and invitations are stored with the address trimmed and its ASCII capitals in
  lower case, and found by that form (sign-in, invitation, magic link, social
  sign-in, the check that a Google account holds the invited address, a
  tenant's allowed domains). Before, `Alice@Corp.com` could not sign in as
  `alice@corp.com`, and a social sign-in could create a second account beside
  the first. Only ASCII letters are folded — a letter that merely folds to an
  ASCII one under Unicode rules (the Kelvin sign) is another letter, so such an
  address stays itself. Addresses in responses are now lower case. Migration
  053 brings stored rows to that form and has the database refuse an account
  address with capitals; a database that already holds two accounts in a tenant
  whose addresses differ only in ASCII case must resolve the pair first (the
  migration's header has the query).
- **Mail is rendered from shared message files** (`packages/mail`): the four
  messages are Mustache files with their strings in `locales/<locale>.json`,
  which any Authway implementation renders the same way (see the package's
  README). What a recipient sees: the organization line quotes the name
  («…») instead of setting it in bold, the invitation's names are no longer
  bold, and the plain-text part sent over SMTP is written out like the one
  sent through the mail service instead of being derived from the HTML. A
  message whose link is not an `http`/`https` address is refused instead of
  sent.

- **An operator's console account reaches into a tenant only through support
  access.** It keeps the platform's actions on every tenant — creating,
  turning off and on, deleting, the tenant's settings, who administers it,
  and listing every tenant — but a call about a tenant's contents without
  open support access is `403 support_access_required`, and a tenant role
  the operator's account also holds does not let it in. The admin key and
  the console session are unchanged.
- **The console's invitation form chooses the application** when exactly one
  of the tenant's applications has a sign-in start URL or a home page — an
  invitation without one leaves the user on Authway after accepting, with
  nowhere to go. Picking «No particular application» still sends none.
- **An accepted invitation that has nowhere to send the user says what to
  do**: it names the organization and the application, or — without one —
  who sent the invitation, to ask for the application's address. It said only
  to sign in from the app.
- **A public client must send PKCE**: an authorization request from a client
  without a secret that carries no `code_challenge` now ends with
  `error=invalid_request` instead of a code (RFC 9700). The SDKs always sent
  it; a hand-written sign-in must add `code_challenge` (S256) and send the
  `code_verifier` with the code.
- **Outside development the shared admin password must be at least 16
  characters and not an example value** — the API refused only `admin123`,
  so `.env.example`'s value started a deployment. The on-premises setup
  generates 32 characters.
- **A client's own token (client credentials) carries the client's
  `tenant_id`** — `aud` says which API a token is for, not whose client asked,
  and clients of different tenants may be registered for the same API. Its
  `sub` is the client's `client_id`; the contract describes it as
  `JwtClientAccessToken`. A service credential's token carries its tenant too.
- **A chosen `client_id` in the form of a UUID is refused** (`400
  invalid_client_id`) — the form of a user's id, which a client's own token
  would then read as. Generated ones never had it.

- **`GET /api/v1/profile/me` follows the scopes of the token** — it gave the
  address and the name to any user token, so an application that asked for
  `openid` alone could read both. It now says what `userinfo` says: `email` and
  `email_verified` with the `email` scope, `name` with the `profile` scope. The
  id and the account facts (`has_password`, `created_at`) stay. A caller that
  read the address or the name from this answer needs the scope; in the
  contract `email`, `email_verified` and `name` of `OwnProfile` are no longer
  always present.

- **What belongs to an account can only belong to an account of its own tenant**
  — linked sign-in accounts, passkeys, claims, delegations and approval requests
  each repeat the tenant of their account, but the database did not check that
  the two agreed. Migration 058 adds the key that does: a row names its account
  by tenant and id together, and a row that names an account of another tenant is
  refused by the database itself. Rows go with their account as before, and
  nothing the application writes changes. Before applying it, count the rows that
  already disagree (the query is at the top of the migration); there should be none.

### Removed

- **`oauth_url` is gone from `/.well-known/authway-config`.** It was answered
  only for SDK releases before 0.3.0, was never part of the contract, and was
  announced as going away; the document now carries `issuer`, `api_url`,
  `auth_ui` and `version`. An application that still reads `oauth_url` reads
  `issuer` instead — `@authway/client` 0.3.0 and later already do, and the SDK
  no longer falls back to the old field.

### Fixed

- **The single-tenant edition answers only over https outside development** —
  a browser that asks for a page over plain http (as a proxy that ends TLS
  reports it) is sent to the same address over https, and an https answer
  carries HSTS, so an
  installation no longer depends on its proxy to keep the password screen off
  plain http. Behind a proxy the https port is `Authway:Proxy:HttpsPort` (443
  unless set). The API, the protocol endpoints and `/health` are not
  redirected: a backend or a probe may call them at an internal http address.
- **A new single-tenant installation starts without an error in its log** — on
  an empty database the key ring was read before the schema was made, which
  logged a failure the server then recovered from. The schema is now made
  first.
- **`@authway/client`: overlapping token renewals send one refresh** — calls
  to `getAccessToken()` that met an expiring access token, and the scheduled
  renewal, each sent the same refresh token; an issuer that rotates refresh
  tokens refuses the second use and ends the grant, signing the person out.
  `refreshTokens()` now shares the request on its way. With
  `cacheLocation: 'localstorage'` tabs take turns through a Web Lock, and a
  tab whose refresh token another tab has spent takes that tab's tokens.
- **Reconciling clients writes each whole registration** — `POST
  /api/v1/clients/sync-hydra` rewrote only post-logout redirect URIs, and
  skipped a client with no redirect URI, so a field the authorization server
  held differently (for example `client_uri`) stayed different after every
  reconciliation. It now writes the same record a create or an update writes, so
  `GET /api/v1/clients/engine-drift` is empty afterwards except for clients the
  server does not hold, which are counted as failed.
  The combined deployment script (`deploy-all.ps1`) now lists engine drift
  before it reconciles, so it prints the values it is about to overwrite.
- **A client deleted while the authorization server was unreachable no longer
  keeps working there** — the delete answered `sync_status: failed`, but the
  client was already gone from Authway, so retrying found nothing and
  reconciling did not look at deleted clients; the server kept issuing it
  tokens. `GET /api/v1/clients/engine-drift` lists such a client with
  `"deleted": true`, and `POST /api/v1/clients/sync-hydra` removes it.
  Deleting a client the server no longer holds is now `sync_status: ok`.
  Only clients whose delete did not reach the server are revisited (they are
  marked when the delete fails; migration 067 marks earlier deleted clients
  once, and the next reconciliation clears every mark the server no longer
  needs), so reconciling does not grow with every client ever deleted.
- **The single-tenant edition runs outside development** — it registered
  token keys only in the `Development` environment, so an installation run as
  `Production` failed at its first token (`At least one encryption key must be
  registered`). Its signing and encryption keys are now made on first start and
  kept in its database (`server_keys`, a migration for each database), and the
  data protection key ring that protects them and the sign-in cookie is kept
  there too (`data_protection_keys`) — in every environment, so a
  restart or a second server keeps the tokens already issued. A `Development`
  installation's earlier tokens end once, when it first runs this version.
  Outside development, an invitation's link, like a verification or reset link,
  is made from `Authway:Ui:BaseUrl` only; without it the invitation is created
  and not mailed (it was made from the address the administrator's call used).

- **The contract describes what a call takes and answers in two more places** —
  every administration call that names its tenant with `X-Tenant-ID` lists the
  `tenant_id` query parameter as well (fourteen calls named it only in prose; the
  query wins when both are given), and the answer to registering a client lists
  `credentials.client_id` and `credentials.client_secret` (it said only "an
  object"). The administration console now takes the body of every call it makes,
  what it sends and the query it names, from the contract, which is how both
  showed.

- **The deploy scripts pass arguments to the Azure CLI as written** — on Windows `az`
  is a batch file, so a value holding `&`, `|`, `<`, `>`, `^` or `%NAME%` reached it
  cut, rewritten or read as syntax (a connection string with `&max_conns=5` was
  cut at the `&`). The scripts now start the CLI's own Python directly.

- **Signing in on a browser that holds another tenant's session works the first
  time** — a browser still signed in to an application of one tenant, sent to
  sign in to an application of another, was shown the sign-in form, took the
  right password, and was shown the form again: the sign-in only worked the
  second time. The authorization server hands a browser with a session a login
  request that reuses it, and such a request can only be accepted for the
  session's own user; accepted for anyone else, the answer is dropped and the
  browser is sent to sign in again. The form is now shown on a request that asks
  for a sign-in (the same authorization request, started again with
  `prompt=login`), so the first answer counts. Applications that asked for
  `prompt=none` still get `login_required`; nothing in the contract changes.

- **A browser whose session belongs to an account that no longer exists signs in
  the first time** — the session was ended and the application got
  `error=login_required` back, so the first attempt was lost and only the second
  showed the sign-in. The request now starts again asking for a sign-in; an
  application that asked for no prompt still gets `login_required`.

- **A sign-in flow submitted again is the same sign-in**: the sign-in screen stays
  up while the browser follows the redirect, and a second click or a retry on a
  slow network submitted the same flow again. The authorization server took it
  again, so every submit was recorded as another `user.login` (a few clicks, a
  few entries) and each answer carried a different redirect, which an embedded
  browser that restricts navigation could cancel. Now, for ten minutes after a
  flow was signed in, the user it signed in who proves who they are again gets
  the same redirect and nothing is recorded again; submits that overlap are
  taken one after the other, and a password for another account is refused as
  a wrong one is. The password form, the second-factor form and the sign-in
  button lock once the sign-in succeeded, and show that the browser is on its way.
  The .NET server answers the same way (it used to answer `410` to the second
  submit), and the flow's cap on wrong answers also holds for a flow that was
  signed in.
- **A provider sign-in does not link to a suspended account**: a first sign-in
  with a provider whose verified address matched a suspended account was linked
  to it and then refused at the end of the flow, leaving the link behind. It is
  refused before anything is linked, with the same `access_denied` the
  application got.
- **The link that verifies an email address survives a token that needs
  escaping**: the login screen put the token into the address as it was, so a
  token with a `+`, `&` or `=` in it did not arrive as it was sent.
- **An application is not told `login_hint=undefined`**: after an invitation
  was accepted with a provider, the screen sent the person on to the
  application with the invited address as the hint even when it did not know
  it (the receipt may not carry it); it now sends the hint only when it has one.
- **The sign-in link limit no longer outlives its window**: an address that asked
  for a sign-in link now and then was blocked after its 20th request however
  long the requests were spread out, because the counter lived as long as the
  traffic did. The limit is 20 requests in 15 minutes, counted from the first.
- **A client's own token is for the APIs the client is registered for** when
  its token request names none, as a user's token is — it was issued for none,
  so an API that checks its audience refused it.

- **Signing a console account out of the console ends its Authway session
  every time**: the console showed its sign-in page while it was still
  preparing to leave for Authway's sign-out, and signing in from it then
  cancelled the sign-out — the next sign-in went through without asking for
  the password. The console now shows only a signing-out screen until the
  page leaves.
- **An audit-log purge that names no `retention_days` keeps what the tenant
  keeps**: it removed entries older than 90 days, though the tenant keeps its
  log for its `audit_retention_days` (365 days unless set). It now removes
  only what the daily clean-up would, and answers the retention it used.

## [0.19.0] - 2026-10-24

> Minor. Console accounts (people sign in to the console with an account of
> their own), a tenant's service credential answering its users and audit log,
> sign-in from the API's own `/flows/*` paths, an on-premises installation from
> images with Redis optional, records kept for a stated time, and deleting an
> account removing it. Migrations 048 to 051 — 051 deletes data (the accounts
> only marked deleted) and drops columns, in a deployment of its own.

### Added

- **Redis is optional for one instance** — `AUTHWAY_REDIS_ENABLED=false`
  keeps sign-in state (challenges between steps, social sign-in state,
  rate-limit counters, client assertion ids) in the API's process. It suits a
  deployment of one API instance; a restart drops only sign-ins in progress.
  The on-premises bundle now runs this way by default — five containers — and
  starts a `redis` container with `COMPOSE_PROFILES=redis` and
  `AUTHWAY_REDIS_ENABLED=true` in `.env`.
- **Records that name people are kept for a stated time.** A tenant's audit
  log keeps an entry for its `audit_retention_days` setting — 365 days unless
  the tenant sets another, at least 30 (the console's settings screen has the
  field) — and removes older entries daily; before, nothing removed them.
  Webhook delivery records go after 30 days, and invitations 90 days after
  they were accepted, revoked or expired. The removal runs when the service
  starts and daily after.
- **An on-premises installation from images** — `deploy/onprem/`: one
  Compose file (Caddy in front, the API, the authorization server, PostgreSQL,
  Redis), one `.env` with every secret generated by `setup.sh`, and `pack.sh`
  to save all images to one `images.tar` for a host without registry access.
  One origin serves the login UI at `/`, the console at `/console/` and the
  API's and the authorization server's paths; its discovery document names
  every endpoint, introspection included, on that origin. The console can be
  built for a path (`ADMIN_BASE_PATH`).
- **Console accounts** — people who administer Authway can sign in with an
  account of their own instead of the shared admin password. A console
  account is a user of the *system tenant* (`PUT /api/v1/console/system-tenant`,
  operators only; `is_system` on the tenant); its access token, issued to an
  application registered with the audience `urn:authway:console`, is taken by
  the administration API beside the admin key and the console session. Its
  memberships (`/api/v1/console/memberships`) say what it administers:
  `operator` every tenant, `owner` or `admin` one tenant. `GET
  /api/v1/console/me` lists them. The system tenant cannot be turned off or
  deleted (`409 system_tenant`). An invitation a console account sends names
  it as the inviter — recorded in `inviter_id` and in the mail — instead of
  the system actor the admin key and the console session invite as. See
  [Console accounts](docs/api/console-accounts.md).
  Migration 048 adds the column and the table.
- **The console's own sign-in client** — with the console's address
  configured (`AUTHWAY_APP_CONSOLE_URL`) and a system tenant chosen,
  `GET /api/v1/console/entry` answers with the client console accounts sign in
  with: a public client of the system tenant that Authway registers the first
  time it is asked (sign-in returns to `<console>/callback`, no consent screen,
  access tokens for `urn:authway:console`, no refresh token) and that cannot be
  changed or deleted through the administration API. Without the address it
  answers `404 console_sign_in_unavailable`. Migration 049 lets a tenant hold
  one Authway client of each kind (`clients.system_kind`). The account screen's
  client now follows a moved login UI address too — it kept the address it was
  first registered with. **The console offers it**: «콘솔 계정으로 로그인» on its
  sign-in page sends the browser to Authway's sign-in and back to
  `/callback`; the tenant picker then lists the tenants the account
  administers, and signing out ends the account's session at Authway too. The
  admin password stays as the other way in, and is the only one where the
  deployment offers no console sign-in. The sign-in page no longer links to a
  login page on `localhost:3001`.
- **A tenant's service credential can answer its users** — three scopes for
  a product's own support console, each reaching the credential's tenant only:
  `admin.users:read` (list and read users, and find them by email address —
  `POST /api/v1/users/search`, the address in the body, compared without
  regard to case), `admin.users:write` (suspend, reactivate, rename — not
  delete) and `admin.audit:read` (the audit log, not its purge). Until now
  these calls took the deployment's admin key. See
  [Service clients](docs/api/service-clients.md).

- **The provider's metadata as the deployment offers it**, at the API's
  `/.well-known/openid-configuration` and `/.well-known/oauth-authorization-server`:
  the authorization server's document with `introspection_endpoint`, the
  token exchange and approval grants (and `approval_request_endpoint`) where
  offered, and `token_endpoint_auth_signing_alg_values_supported` added, and
  what no client can be registered for taken out (`implicit`, response types
  other than `code`, `client_secret_basic`, front-channel logout, request
  URIs). It reaches clients at the issuer's address where the deployment
  routes those paths to the API ([DEPLOYMENT.md](docs/DEPLOYMENT.md),
  「Discovery document」); until then they read the authorization server's
  document, as before.

- **A user can let a client act for them while they are away (delegation).**
  A confidential client registered with the
  `urn:ietf:params:oauth:grant-type:token-exchange` grant may ask for the
  `delegation` scope; a user who consents to it grants the client a
  delegation, with the other scopes of that consent as its ceiling, and the
  consent's ID token carries its handle (claim `delegation_grant`, shown only
  then). A client registered to skip consent still asks for it unless the
  user's answer is remembered. The user lists and revokes their delegations at
  `GET/DELETE /api/v1/users/delegations[/{id}]`, an administrator at
  `GET/DELETE /api/v1/delegations[/{id}]` (by `user_id` or `client_id`).
  Revoking one withdraws the user's remembered consent to the client too, and
  with it the client's tokens for the user, so the client asks before it is
  granted another;
  audit actions `delegation.granted` and `delegation.revoked`. A public client
  with the grant is `400 public_client_with_token_exchange`, the scope without
  it `400 delegation_without_token_exchange`. Database migrations 044 and 045.
- **A client exchanges a delegation for the user's access token (RFC 8693)**
  at the token endpoint: `subject_token` the handle, `subject_token_type`
  `urn:authway:params:oauth:token-type:delegation-grant`, the client's own
  authentication, optional `scope` and `audience` within what was delegated
  and registered. The token lasts at most five minutes and has no refresh
  token; its `sub` is the user, `act.sub` the client, `tenant_id` the user's
  tenant, and introspection answers `act` too. A revoked delegation, another
  client's, or one of a suspended user or a turned-off tenant or client is
  `invalid_grant`. `capabilities.token_exchange` is `true`; audit action
  `delegation.exchanged`. Deployments add `act` to the authorization server's
  top-level claims (shared settings). Such a token is the client's, not the user's: the
  user's own account routes (`/api/v1/profile/*`, `/api/v1/users/*`,
  `/api/v1/logout`) refuse it with `403 delegated_token`.
- **The account screen lists the apps acting for the user** (their
  delegations) and revokes one after a confirmation.
- **A client acting for a user can ask them to approve one action while they
  are away.** `POST /oauth2/approval-requests` (form; the client
  authenticates as at the token endpoint — `client_secret_post`, or
  `private_key_jwt` with an assertion addressed to the token endpoint, each
  assertion once; `subject_token` the delegation handle; `binding_message`, a
  short code the user compares with the client's own screen; optional `scope`, `authorization_details` — RFC 9396 shape, kept
  as given — and `requested_expiry`, 30 to 600 seconds) answers `auth_req_id`,
  `approve_url`, `expires_in` and `interval`. `approve_url` is the login UI's
  approval screen (`/approve?request=…&client_id=…`), which the client brings
  to the user by its own means: the user signs in to their account there,
  compares the code, sees each `type` of `authorization_details` and the
  scopes, and approves or denies — through
  `/api/v1/users/approvals/{id}` (`approve`/`deny`), which takes a token of the
  deployment's account application and a recent sign-in. See
  [delegation.md](docs/api/delegation.md) §5. The client polls the
  token endpoint with `grant_type=urn:authway:params:oauth:grant-type:approval`
  (`authorization_pending`, `slow_down`, `access_denied`, `expired_token`) and
  receives one access token bound to the approval: `approval.id` and
  `authorization_details` beside `sub` and `act`, at most five minutes, no
  refresh token. Not OpenID CIBA (no ID token; `capabilities.ciba` stays
  `false`); `capabilities.approval_requests` says it is offered. Audit actions
  `approval.requested`, `approval.approved`, `approval.denied`,
  `approval.exchanged`. Database migration 046; the authorization server's
  top-level claims gain `approval` and `authorization_details` (shared
  settings).
- **Verification, password reset and sign-in link mail name the
  organization** (tenant) the account is in, in the subject and the message.
  One address can have accounts in several organizations, and the mail did
  not say which one it was about.
- **Refusals of an invitation, a webhook or a tenant's settings name the
  member at fault** in `field`, as refusals of a client's settings did:
  `email` or `client_id` for an invitation, `name`, `url`, `events`,
  `retry_count` or `timeout_secs` for a webhook. A member inside an object is
  named by its path (`settings.allowed_domains`) — it was named by its own
  name alone — and a list by its name, not an element's index. The admin
  console shows each refusal at its field in these forms. An invitation's
  `email` must now be an address (`400 invalid_request`, `field: email`); it
  was only required to be present.
- **Suspending a user.** `PUT /api/v1/users/{id}` takes `active`: `false`
  ends the user's sessions (refresh tokens stop working, applications
  registered for back-channel logout are told) and refuses their sign-in with
  `403 account_suspended`, by every way of signing in, once they have proved
  who they are; `true` lifts it. The account, its connections and second
  factor are kept. A suspended account is sent no password reset, sign-in link
  or verification mail, and a reset link sent before the suspension is refused
  with `403 account_suspended`. New events `user.suspended` and `user.reactivated` (audit
  and webhooks). The admin console suspends a user after asking and lifts a
  suspension; the sign-in screen says the account is suspended. `active` was
  returned before and meant nothing — every account was active.
- **An application's logo on the sign-in and consent screens.** A client's
  `logo` was kept and returned, and no screen showed it. It is now registered
  with the authorization server as the client's `logo_uri`, the login and
  consent flows answer it as `client_logo_uri`, and both screens show it above
  the application's name. It must be an absolute https URL (`400
  invalid_logo`); an empty string clears it. The admin console has a field for
  it. A client that already had a logo shows it once the client is next saved.

### Changed

- **What an administration call may touch is decided by the server.** A
  caller that administers some tenants — a console account, or a tenant's
  service credential — reaches only those: a tenant outside them is answered
  as one that does not exist (`404 not_found`), whether it is named in
  `X-Tenant-ID`, the `tenant_id` query, the path or a request body; creating
  or deleting a tenant, turning one off or on and synchronising every client
  with the authorization server are an operator's (`403 insufficient_scope`);
  a tenant's settings, its service credentials, its audit-log purge and who
  administers it are its owner's. `GET /api/v1/tenants` lists the tenants the
  caller administers. Nothing changes
  for the admin key or the console session, which administer every tenant.
  Every administration operation in the contract now lists `403` and `404`.

- **A new database starts without the two sample tenants** («Fruits Company»,
  «Sweets Company») migration 002 used to insert. Databases that have them
  keep them.
- **`AUTHWAY_APP_FRONTEND_URL` may equal `AUTHWAY_APP_BASE_URL`** — an
  installation serving the API and the login UI from one origin has them
  equal. A missing or loopback frontend URL is still refused.
- **The authorization server sends the browser to the API at `/flows/login`,
  `/flows/consent`, `/flows/logout` and `/flows/device`** — no longer `/login`,
  `/consent`, `/logout` and `/device`, which are the login UI's own screens.
  The API and the login UI can now be served from one origin. **Migration:**
  point the authorization server's `URLS_LOGIN`, `URLS_CONSENT`, `URLS_LOGOUT`
  and `URLS_DEVICE_VERIFICATION` at `<API>/flows/…` together with this
  upgrade (the deploy scripts derive them) — the API no longer answers the
  old paths, so an authorization server left on them sends sign-ins to a
  404. Nothing to change for applications; a device shows the verification
  address discovery gives it.

- **A sign-in through another provider continues with a redirect** (`303 See
  Other`) instead of a page whose script navigated onward. Nothing to change
  for applications; a page that blocks scripts no longer stalls there.

- **Discovery's `token_endpoint` is the API's `/oauth2/token`.** It passes
  every grant the authorization server serves on to it unchanged — the body,
  the client's authentication (a secret, a signed assertion, PKCE), the answer
  and its errors — and answers `unsupported_grant_type` for token exchange
  (RFC 8693), which it will assemble itself. A client that reads the endpoint
  from discovery, as the SDKs do, follows on its own; one that wrote down the
  authorization server's address keeps working there. A client that signs an
  assertion (`private_key_jwt`) may address it to either. A page on any origin
  can read the endpoint's answer, as before. Deployments set the authorization
  server's `WEBFINGER_OIDC_DISCOVERY_TOKEN_URL` and the token hook below
  ([DEPLOYMENT.md](docs/DEPLOYMENT.md)).
- **The authorization server calls the API before it issues a token** (its
  token hook, `POST /internal/token-hook`, with the key in
  `X-Authway-Hook-Key`; the API holds it as `AUTHWAY_HYDRA_TOKEN_HOOK_KEY`).
  It changes no token yet. Without the hook answering, no token is issued.

- **A client's own sign-in provider apps follow one rule for all four
  providers.** A provider enabled with `*_oauth_enabled` must have all of its
  credentials — an id and a secret for Google, GitHub and Microsoft, all four
  values for Apple — when a client is created and when it is changed (judged
  with what the change leaves as it is): otherwise `400
  incomplete_provider_credentials` naming the missing member. Before, only
  Google and GitHub were checked, only on creation; Microsoft or Apple enabled
  with a value missing, or a Google or GitHub secret changed to an empty
  string, silently signed users in with the deployment's app instead.
  `google_redirect_uri` is no longer required when Google is enabled — without
  one the deployment's callback is used, as it already was. Credentials given
  when creating a client for a provider that is not enabled are now kept, as a
  change keeps them.
- **A client's `grant_types` are limited to the grants the provider serves:**
  `authorization_code`, `refresh_token`, `client_credentials` and
  `urn:ietf:params:oauth:grant-type:device_code`. Anything else is refused
  with `400 unsupported_grant_type` — `implicit` (a client is registered for
  the code response type only, so it never worked), `password` (not offered;
  RFC 9700 says it must not be used) and unknown names, which were stored and
  did nothing. The codes `public_client_with_password_grant` and
  `confidential_client_unsupported_grants` are gone with them. The authorization
  server's discovery document still lists `implicit` among its grant types; it
  cannot be configured not to.
- **A user in the administration API names their connections instead of a
  provider.** `connections` lists the sign-in providers the account is linked
  to; `provider` is gone — it said `local` for every account, since nothing
  ever set it. Migration 043 drops the column. Updating a user (`PUT /api/v1/users/{id}`) now clears a field
  sent empty (a picture could not be removed); a field left out stays.
- **An invitation has no `role`.** It was kept and returned, and nothing read
  it — an invitation gives no role or permission (the application decides
  those). It is no longer accepted, stored or returned; one sent is ignored.
  The admin console no longer offers a role, nor an expiry it did not apply
  (an invitation is valid for 7 days), and its invitation list shows the
  application each invitation is for. Migration 042 drops the column.
- **Service credential refusals name their reason.** `POST
  /api/v1/tenants/{id}/service-clients` answers `404 not_found` for a tenant
  that does not exist or is inactive (a scope a service credential may not
  have stays `400 invalid_request` naming the `field`); revoking one the tenant does not have is
  `404 not_found`. A failure on Authway's side is `500` — it was `400` (issuing)
  or `404` (revoking). The three endpoints are now in the published contract.

### Removed

- `allow_email_login` on a client — a second switch for password sign-in
  beside `"email"` in `enabled_auth_providers`, which it is now alone (every
  client had both on). It was not in the contract; it is no longer accepted or
  returned, and the admin console no longer shows it. Migration 051 drops the column.
- `post_logout_redirect_uri` and `state` on `POST /api/v1/logout`, and the
  `redirect_url` it answered. The address was answered back as sent, checked
  against nothing — an application that navigated to it went wherever the
  request said. The endpoint takes no body; where the application goes next is
  its own to decide (the browser logout flow checks the address against the
  client's `post_logout_redirect_uris`).
- `GET /api/v1/clients/{client_id}/config`. It answered, without
  authentication, any client's redirect URIs and tenant id; nothing used it —
  discovery and the bootstrap document say what an application needs.
- `PUT`/`DELETE /api/v1/clients/{id}/google-oauth` and `GET
  …/google-oauth/status`: a second way to set what the `google_*` fields of
  creating and changing a client already set. Use those fields.
- The `/api/v1/docs` endpoints, which listed, served and (with the admin key)
  wrote and deleted files in a `docs` directory beside the running API — one
  no image carries. Nothing used them.
- `POST /api/v1/invitations/decline` and the `declined` invitation status.
  No screen offered declining; an invitation nobody accepts expires, and an
  administrator can revoke it.
- `GET /oauth/popup-callback` and the sign-in screen's `/popup-callback` page.
  An application's own page completes a popup sign-in (it imports
  `@authway/client/popup-callback`); these could not reach a cross-origin
  opener, and the API's page put the `error` query parameter into a script
  without escaping `<`.

### Fixed

- **Deleting an account removes it.** It only set a deletion mark: the row —
  email address, password hash, the encrypted authenticator secret, provider
  ids — stayed, and so did everything keyed by it (custom claims, accepted
  terms, delegations, approvals, console memberships), since the schema's
  cascades never ran. The account and those rows are now removed; invitations
  keep their row with the account cleared. Migration 051 removes the
  accounts deleted before, with what was keyed by them, and the deletion mark.
- **Expired verification and reset links are removed.** The cleanup existed
  but nothing ran it, and it skipped links already replaced by newer ones. It
  now runs hourly. [What Authway keeps about a user](docs/data-facts.md) lists
  what is stored, for how long, and what deletion removes.
- **Turning a client's `skip_consent` off asks its users again.** While the
  client skipped the question every answer was remembered for 30 days, and
  those answers kept users unasked after the setting was turned off. Now they
  are withdrawn, with the client's refresh tokens: its users sign in again
  and are asked.
- **A client that holds an EC key can authenticate with it.** A
  `private_key_jwt` client registered with an EC (or any non-RS256) key was
  accepted, and every assertion it signed was refused: the authorization
  server was told no algorithm and checked RS256 only. The registration now
  carries `token_endpoint_auth_signing_alg` (RFC 7591) — named, or taken from
  the keys — and the answer says it. Keys that sign with different
  algorithms, an algorithm the keys do not sign with, a key whose `use` is not
  `sig`, and Ed25519 keys (which the authorization server does not take) are
  refused at registration (`invalid_token_endpoint_auth_signing_alg`,
  `invalid_jwks`). A key registered without `use` is sent marked for
  signatures. Clients registered before keep RS256. Database migration 047.
- **A token request that authenticates in two ways, or names two clients, is
  refused.** HTTP Basic beside a client assertion or a form secret, a
  `client_id` that differs from the client authenticating, or an assertion
  whose issuer and subject differ.
- **A consent grants only scopes the client asked for.** The consent screen
  sends the scopes the user approved; one it sent that the authorization
  request did not name was granted as well.
- **A tenant's `logo` and `primary_color` can be cleared.** Changing a
  tenant with an empty string left them as they were; it now clears them, as
  it does a description. A value given is still checked (an absolute URL, a
  hex colour).
- **A webhook whose host name resolves to a local or private address is
  refused when it is registered or changed** (`400`, `field: url`), as one
  named by such an address was. It was accepted and every delivery to it
  failed.
- **Token introspection reads its form body only.** `POST
  /api/v1/oauth2/introspect` also took `token`, `client_id` and
  `client_secret` from the query string, where they end up in request logs;
  RFC 7662 and the contract name the form body. A test now holds every
  request body the contract declares — JSON or form — to the one the server
  reads.
- **The contract names everything a client registration accepts:**
  `description`, `skip_consent` and `skip_logout_consent` on `POST
  /api/v1/clients` were accepted and not declared. A test now holds the
  request bodies of client registration and change to the contract.
- **A password reset or verification request finds the right account or
  none.** A `client_id` that names no application fell back to a lookup across
  every tenant; it is now refused with `400 unknown_client` (`field:
  client_id`). Without a `client_id`, an address with accounts in more than one
  tenant was matched to one of them at random — the mail could reset or verify
  the wrong account; such an address is now sent nothing (the answer is the
  same, so it says nothing about the accounts). The sign-in screen's links
  carry the `client_id`.
- **A client is registered in the tenant the request is about.** `POST
  /api/v1/clients` took the tenant from the body's `tenant_id` and ignored the
  `X-Tenant-ID` header, so a request about one tenant could register a client
  in another. Now either names the tenant (`tenant_id` is no longer required
  when the header is sent), and two that disagree are refused with `400
  invalid_request` (`field: tenant_id`); naming neither is `400
  tenant_required`.
- **A client turned off (`active: false`) is off.** It was stored and shown,
  and nothing read it: users still signed in to the client and it still got
  tokens. Now no one signs in to it (the application is handed
  `unauthorized_client`), it gets no token by any grant — refresh, client
  credentials and device code included — and the tokens it holds end
  (introspection answers them inactive; its users' refresh tokens are
  revoked). Turned on again it works as before, without the sessions it had.
  The admin console turns a client off (after asking) and on again.
- **A tenant turned off (`active: false`) turns off its clients.** It only
  stopped new clients being registered; its users still signed in and its
  clients still got tokens. Now every client of the tenant behaves as a client
  turned off; turned on again, each is as its own `active` says. If not every
  client could be brought in line at the authorization server, the update
  answers `502 upstream_sync_failed` — the same request finishes it.
- **Registering a client under a `client_id` that is taken is refused** with
  `409 client_id_taken` (`field: client_id`). It answered `201` with the
  client already registered under it — ignoring the request, and with a
  `client_secret` that did not work. A `client_id` whose client was deleted
  can be registered again: it answered `201` with the old client "restored"
  but not registered with the authorization server, so it could not be used.
- The admin console turns a tenant off (after asking) and on again from its
  settings page; the default tenant is refused, as the API refuses it.
- The admin console shows a refusal of a client's settings at the field it
  names (with its hint), not only in a passing message.
- The page that carries the browser on after a provider sign-in wrote the
  next address into its script without escaping it; it is now escaped for
  that script.
- **A client's own Microsoft and Apple credentials were ignored.** They were
  accepted, sealed and stored, and sign-in used the deployment's anyway. They
  are now used the way a client's own Google and GitHub credentials are: when
  enabled (and, for Apple, complete), otherwise the deployment's.
- **Changing a client without naming its description cleared it.** Only the
  fields present change, as documented; an empty string clears. A tenant's
  description, the other way round, could not be cleared; an empty string now
  clears it.
- **A client's own GitHub credentials could be set only when it was
  created.** Changing a client now takes `github_oauth_enabled`,
  `github_client_id` and `github_client_secret` like the other three
  providers. The per-client provider credentials, `GET /health` and `POST
  /api/v1/clients/sync-hydra` are now in the published contract.
- `POST /api/v1/logout` is in the published contract; it was documented only
  in prose, which gave a failure's answer in a form it no longer has.
- **Signing out through the logout screen was not recorded.** The `user.logout`
  audit entry, and the webhook event that follows it, came only from `POST
  /api/v1/logout`; signing out through OpenID Connect logout — the way most
  users do — now records the same.
- The admin console can change a tenant's name, description and settings
  (password length, session length, allowed email domains, sign-up mode); they
  could be set only when the tenant was created.
- **A client with every sign-in method turned off could be signed in to with
  email and Google.** An empty `enabled_auth_providers` was stored and read
  back as the default. It is now refused (`400
  invalid_enabled_auth_providers`, as is a name that is not a sign-in method),
  and the admin console asks for at least one.
- **Lists past the page size.** `limit` above 100 gave 20 rows instead of 100
  (clients, users, service credentials, invitations); it now gives 100. Clients
  and users are listed newest first — pages had no order and could overlap.
  The admin console's client list pages, its dashboard counts what the API
  counts (it counted one page) and shows only what `/health` says (it showed
  fixed "Connected" states and versions), and the invitation form offers every
  application rather than the first 20.
- The admin console's webhook form refuses a blank retry count or timeout
  instead of sending nothing (which quietly meant the default), offers "all
  events" (`*`), and the audit summary says its security events are from the
  last 24 hours.
- The admin console's settings page showed values it had not read — an
  environment, an internal address, token lifetimes, a PKCE requirement and
  component versions that were not this deployment's. It now shows the
  addresses it uses, the API's `/health` (deployed version, last migration)
  and what the deployment offers. Deleting a tenant says what it does (only an
  empty tenant is deleted) and why it was refused.

## [0.18.0] - 2026-10-15

> Minor, no breaking change. The account screen's second round: a user
> changes their own password (or sets a first one) and removes the links to
> sign-in providers.

### Added

- **A signed-in user changes their own password** — `POST
  /api/v1/users/password` with `current_password` and `new_password`. An
  account without a password (it signs in by link or another provider) sets
  its first one without `current_password`, after a recent sign-in
  (`401 insufficient_user_authentication` otherwise). The user's other
  sessions end with the tokens issued in them (`sessions_ended`, as turning on
  a second factor answers); the webhook event is `user.password_changed`. The
  account screen offers it. `GET /api/v1/profile/me` answers `has_password`.
- **A user sees and removes the links to sign-in providers** — `GET
  /api/v1/users/connections` names the provider accounts that sign in to the
  user's, `DELETE /api/v1/users/connections/{provider}` ends one (after a
  recent sign-in; never the account's only way to sign in — `409
  last_sign_in_method`). The way out of a link the user did not mean, and of
  "linked to another account". The account screen lists them.

## [0.17.0] - 2026-10-15

> Minor, no breaking change for applications. Users get a hosted account
> screen for two-step verification, the admin console sets where users are
> sent, and the emailed sign-in link works when it is read on another device
> (a code alongside the link). Database migrations 038–041; 040 drops the
> retired `clients.website` column.

### Added

- **The account screen** — `{login screens}/account?client_id=<an
  application's client_id>`: a signed-in user turns two-step verification on
  (QR code, key, code, recovery codes) and off, and renews recovery codes,
  then goes back to the application (its `client_uri`). The page signs the
  user in with the tenant's account screen client below. The admin console
  marks that client as managed by Authway.
- **`qr_image` in the answer of `POST /api/v1/users/mfa/setup`** — the
  `otpauth_uri` already drawn as a QR code, a PNG `data:` URL, for a screen
  without a QR encoder.
- **The account screen's entry** — `GET /api/v1/account-entry?client_id=<an
  application's client_id>` (public) answers with the client the account
  screen signs a user in with and the application to go back to
  (`app.name`, `app.client_uri`). Each tenant gets that client the first time
  one of its users arrives: public (PKCE), no consent screen, owned by
  Authway. The administration API lists it with `system: true` and refuses to
  change, delete or re-key it (`409 system_client`); deleting the tenant
  removes it, from the authorization server too, and it no longer counts as
  one of the tenant's clients. Migration 038.
- **The admin console sets where users are sent** — an application's Home
  Page (`client_uri`) and Sign-In Start URL (`initiate_login_uri`), and the
  application an invitation is for (the invite dialog's Application choice;
  the account screen's client is not offered).
- **Sign in with the code from the email on another device.** The sign-in
  link email also carries a code (`XXXX-XXXX`). Typed into the screen that
  asked for the email — `POST /api/v1/login-flows/{flow}/magic-link/code`
  with `{"code"}` — it does what the link does there. The login UI takes it
  on its "Check your email" screen; a link opened in another browser than the
  one that asked for it shows its code instead of failing. A code works once
  and uses its link up; five wrong codes for a sign-in end its codes (the
  links still work). `POST /api/v1/magic-links/inspect` also answers with the
  link's `flow`. Migration 041.

### Changed

- **A client's home page is `client_uri` only.** The client field `website`
  (never part of the published contract) said the same thing; the API no
  longer reads, stores or returns it — a `website` sent on create or update is
  ignored. Migration 039 moves each stored value that is a valid `client_uri`
  (an absolute `https` URL without a fragment) into `client_uri` where that is
  still empty; migration 040 then drops the column.
- A refusal no longer carries an extension member whose value is an empty
  string (such as `"hint": ""`).
- **Sign-in link emails are limited per mailbox.** One address gets at most
  five links in 15 minutes, whoever asks; past that the answer is the same
  and no email goes out. The limit per network address is now a ceiling of
  20 in 15 minutes (it was 5, which a few people behind one office address
  reached together), and a request refused before any email could be sent —
  a client that does not offer the link, an invalid address — no longer
  counts against it.

## [0.16.0] - 2026-10-15

> Minor, with two breaking changes for API consumers, both moving to the
> standards Authway's sibling services share: refusals are RFC 9457 problem
> details (the message is `detail`, `code` keeps its values), and webhook
> deliveries are signed as Standard Webhooks specifies. No change for
> applications that only sign users in through OpenID Connect.

### Changed

- **Breaking — refusals are RFC 9457 problem details.** Every refusal from
  `/api/v1/*` is `application/problem+json` with `type` (`about:blank`),
  `title`, `status`, `detail` and `code`; extension members such as `field`,
  `hint`, `retry_after`, `max_age`, `min_length` stay where they were. The
  message moved from `error` to `detail`; `code` keeps its values. A `401`
  carries `WWW-Authenticate: Bearer`, a `429` carries `Retry-After`. A request
  that fails validation names the member at fault in `field` instead of
  repeating the validator's text. The refused invitation's state is
  `invitation_status` (it was `status`, which problem details reserves), and a
  sign-in link that cannot be used reports why in `detail` (it was `error`).
  OAuth 2.0 endpoints (token, introspection, redirects) keep their own error
  form. See `docs/api/errors.md`.
- **Breaking — webhook deliveries are signed as Standard Webhooks specifies**
  (https://www.standardwebhooks.com), so any of its libraries verifies them.
  A delivery carries `webhook-id` (the event's id, the same on every retry and
  equal to the body's `id`), `webhook-timestamp` and `webhook-signature`
  (`v1,<base64 HMAC-SHA256 of "<id>.<timestamp>.<body>">`, space-separated
  when there are several). `X-Webhook-Signature`, `X-Webhook-ID` and
  `X-Webhook-Event` are no longer sent — the event's type is the body's
  `type`. Signing secrets are issued as `whsec_<base64>`; a secret issued
  before (64 hex characters) is converted in place to
  `whsec_` + base64(<those characters>) — the same key bytes — so a receiver
  keeps it by writing it that way, or rotates. The contract describes the
  delivery as an OpenAPI `webhooks` entry. Migration 037.

## [0.15.0] - 2026-10-15

> Minor. New: a tenant can name documents — terms of service, a privacy
> policy — that its users accept at sign-in, version by version; an
> invitation can name the application it is for, and the person who accepts
> it is sent on there. Fixed: mail through any SMTP server works as well as
> the optional Sendway path (retries, servers without authentication,
> implicit TLS, a plain-text part, encoded subjects), and the SMTP username
> and password are read from the environment again. No breaking change for
> applications; a login flow can answer `next: terms` once a tenant names a
> document, and `capabilities` gains `terms_acceptance`.

### Added

- **Terms a tenant's users accept at sign-in.** A tenant names its documents —
  terms of service, a privacy policy, any kind — one current version per kind
  (`PUT /api/v1/tenants/{id}/terms/{kind}` with the version and the address
  where the application publishes it). A sign-in then owes the current version
  of every document the user has not accepted: after every factor, and when a
  browser's session is reused, the login flow answers `next: terms` with a
  `terms_challenge`; the user accepts (`POST …/login-flows/{flow}/terms`) or
  declines (`…/terms/decline` — the application gets `access_denied`). A
  request with `prompt=none` gets `interaction_required`. What each user
  accepted, when and signing in to which client is kept
  (`GET /api/v1/users/{id}/terms-acceptances`). A tenant service credential
  can keep its own tenant's documents with the new scope `admin.terms:write`.
  A tenant that names no documents asks nothing, as before.
  `capabilities.terms_acceptance`.

- **An invitation can name the application it is for**, and the person who
  accepts it is sent on there. Clients can register `initiate_login_uri`
  (where the application starts a sign-in when asked to — OpenID Connect Core
  1.0 section 4) and `client_uri` (its home page); `POST /api/v1/invitations`
  takes an optional `client_id`, and `GET /api/v1/invitations/token/{token}`
  answers the application as `client`. The login UI's account-created screen
  then offers to continue to the application — at `initiate_login_uri` with
  `iss` and `login_hint`, or at `client_uri`.

### Fixed

- **Mail sent through SMTP works with any mail server, as well as the
  optional Sendway path does.** A send the server defers (4xx) or that cannot
  reach it is now tried again, as Sendway sends were; credentials are only
  given when a username is set, so a relay that asks for none is no longer
  refused; port 465 connects over TLS (`AUTHWAY_EMAIL_SMTP_SECURITY` also
  takes `tls`, `starttls` to require STARTTLS, or `none`); credentials never
  go to a remote server in the clear. Each message has a plain-text part
  besides the HTML one, a subject encoded for any language (RFC 2047), and
  `Date` and `Message-ID` headers. Outside development the API refuses to
  start with the mail server left at `localhost`. `AUTHWAY_EMAIL_SMTP_USER` and
  `AUTHWAY_EMAIL_SMTP_PASSWORD` are read again — given only as environment
  variables, they were ignored.

- **`AUTHWAY_REDIS_CLUSTER=true` with TLS reaches a managed Redis.** A cluster
  announces its nodes by IP address, and the API checked each node's
  certificate against that address — a certificate that names hosts only, as a
  managed Redis's does, failed every connection, so the API did not start. The
  certificate is now checked against `AUTHWAY_REDIS_HOST` for every node.

- **The Azure deploy applies a changed password or key when nothing else
  changed.** A Container App reads its secrets when a replica starts, and an
  update with an unchanged template starts none, so such a deploy reported
  success while the app kept the old value. The API and authorization server
  deploys now restart the app in that case.

## [0.14.0] - 2026-10-15

> Minor. New: devices sign in with a code the user enters elsewhere
> (RFC 8628), the API can use a Redis Cluster, and the at-rest encryption key
> can be changed. Fixed: the button in every message is readable, accepting
> an invitation from its email no longer ends on an empty screen, and the
> sign-in form no longer refuses short passwords. The Azure deploy passes
> passwords and keys as Container App secrets. No breaking change for
> applications; `capabilities` gains `device_authorization`.

### Added

- **Device sign-in (RFC 8628).** A TV, a console or a command-line tool can
  sign a user in with a code the user enters on another screen. Register a
  client with the `urn:ietf:params:oauth:grant-type:device_code` grant
  (public or confidential, no redirect URI needed); the device uses the
  `device_authorization_endpoint` discovery has advertised all along. The
  user's browser reaches the login UI's new device page, the code is checked
  by `POST /api/v1/device-flows/{flow}`, and the sign-in then goes through the
  usual login and consent screens to a page that sends the user back to the
  device. Codes are eight capital letters, read without regard to case.
  `capabilities.device_authorization` says it is offered. The authorization
  server needs `URLS_DEVICE_VERIFICATION` (the API's `/device`) and
  `URLS_DEVICE_SUCCESS` (the login UI's `/device/done`); the deploy scripts
  set both. See [Device sign-in](docs/api/login-flows.md#device-sign-in).

- **The API can use a Redis Cluster: `AUTHWAY_REDIS_CLUSTER=true`.** A Redis
  that shards keys over nodes — a managed Redis with the OSS cluster policy,
  or a self-run cluster — answers a key held on another node with `MOVED`,
  which a single-node client cannot follow. With the setting the API speaks
  the cluster protocol and finds the nodes from the one it is given; the key
  prefix applies before a command is routed. Every command the API sends
  names one key, so nothing needs keys to share a slot. A database number is
  refused with it (a cluster has database 0 only).

- **The at-rest encryption key can be changed.** `AUTHWAY_TOTP_ENCRYPTION_KEY`
  seals two-factor secrets and the credentials clients hold at other identity
  providers, and replacing it used to leave everything sealed under the old
  key unreadable. `AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS` now names the keys
  it replaced: the API opens values sealed with any of them, and at startup
  seals everything again with the current key and logs how many values it
  moved and how many no key could read. When that reaches zero the previous
  keys can be removed. The stored form is unchanged, so an older binary reads
  what the current key sealed. See
  [Changing the at-rest key](CONFIGURATION.md#at-rest-encryption-key-32-bytes-base64).

### Fixed

- **The sign-in form refused passwords shorter than six characters** before
  sending them. How long a password must be is the tenant's rule, applied
  when a password is set; an account's password may predate it, and the
  sign-in form now only asks that one is entered.
- **A mail message that failed to render would have been sent anyway**, with
  an empty or cut-off body: rendering errors were ignored. Sending now fails
  instead.
- **The button in every message could not be read.** Its colours sat only in
  a `<style>` block, which mail clients drop or apply in part, and the client
  painted the link in its own colour — link blue on the button colour. The
  verification, password reset, invitation and sign-in link messages now
  style the button inline (on the cell, the link and the text), and ask for
  the light colour scheme so dark mode does not invert it.
- **Accepting an invitation from its email ended on an empty screen.** After
  accepting, the page went on to the sign-in screen, which shows nothing
  without the sign-in an app started — and an invitation opened from its
  email has none. Such an acceptance now stays on the account-created screen
  and says to sign in from the app; one made inside an app's sign-in still
  goes on to it. The sign-in screen opened without a flow says the same
  instead of showing only a title, and an unusable invitation offers the way
  back to sign-in only when there is one.

### Removed

- **Settings the API no longer reads**: `AUTHWAY_JWT_ACCESS_TOKEN_SECRET`,
  `AUTHWAY_JWT_REFRESH_TOKEN_SECRET` and the JWT lifetimes (tokens come from
  the authorization server), and the retired Azure mail settings
  (`AUTHWAY_EMAIL_USE_AZURE`, `AUTHWAY_EMAIL_AZURE_*`). The deploy scripts
  stop setting them and remove them from the app; the configuration guide
  and templates no longer list them. `CONFIGURATION.md` now lists the two
  keys the API refuses to start without outside development
  (`AUTHWAY_ADMIN_API_KEY`, `AUTHWAY_TOTP_ENCRYPTION_KEY`), and its key
  generator for Windows draws from a cryptographic source.

### Security

- **The Azure deploy scripts pass passwords and keys as Container App
  secrets.** The API's admin API key, admin password, at-rest encryption key
  and database and Redis passwords, and the authorization server's `DSN` and
  `SECRETS_SYSTEM`, went in as plain environment values, which anyone who can
  read the app sees, and which every revision keeps. They are now secrets the
  environment refers to with `secretref:`. The deploy, and the authorization
  server's environment check, fail if a variable named like a secret
  (`*_PASSWORD`, `*_KEY`, `*_SECRET`, `DSN`, `SECRETS_*`) carries its value in
  the clear. Values that were ever deployed in the clear
  stay readable in old revisions until they are changed.

## [0.13.0] - 2026-10-14

> Minor, with two breaking changes. `@authway/client` and `@authway/react`
> **0.5.0** are published (2026-10-13): tokens are kept for the tab by
> default, under keys that name the client. A client's `allow_email_signup`
> is gone. New: clients that authenticate with a key (`private_key_jwt`), a
> key prefix for deployments that share one Redis, and the password length a
> tenant asks for in the screens that ask for a password. The contract now
> says how long a back-channel `logout_token` is good for.

### Added

- **A client can authenticate with a key instead of a secret
  (`private_key_jwt`).** The provider's discovery document has listed the
  method all along, and no registration could ask for it. A confidential
  client registered with `token_endpoint_auth_method: "private_key_jwt"` and
  its public keys (`jwks`, or `jwks_uri` to fetch them from) is given no
  secret, and proves who it is at the token endpoint by signing an assertion
  (RFC 7523). `PUT /clients/{id}` replaces the keys. A private key sent by
  mistake is refused, and a key address is held to what a logout address is:
  public and https. Every client now says how it authenticates
  (`token_endpoint_auth_method` in the client answers). The method is fixed
  at registration. Migration 034 adds the three columns. See
  [Clients that hold a key](docs/api/client-management.md#clients-that-hold-a-key-instead-of-a-secret-private_key_jwt).
- **Deployments can share one Redis: `AUTHWAY_REDIS_KEY_PREFIX`.** Set to a
  name, it puts every key the deployment reads or writes under `<name>:`.
  Until now the only way to keep two deployments apart on one Redis was a
  database number, which a clustered or managed Redis does not have. The
  prefix belongs to the connection: a command the API has not been taught to
  place under it is refused, so nothing is written outside a deployment's
  share by oversight. Unset — the default — keys stay as they were.
  **For operators:** turning it on makes earlier keys invisible, once; what
  Redis holds, how large it needs to be and how to move it are in
  [Redis](docs/DEPLOYMENT.md#redis).
- **The screens that ask for a password know how long the tenant wants it.**
  `GET /api/v1/invitations/token/{token}` and
  `GET /api/v1/email/verify-reset-token` answer `password_min_length` — the
  tenant's setting where it asks for more than 8, 8 otherwise. The login UI's
  invitation and password-reset pages state that length and check it before
  sending, where they said and checked 8 whatever the tenant asked; a refusal
  for length is shown in the page's language with the length in force, where
  it was the API's English sentence. **For an application with its own
  screens:** read the field from the lookup you already make.

### Changed

- **SDK 0.5.0 (breaking): tokens are kept for the tab unless the application
  says otherwise.** The default `cacheLocation` is `'sessionstorage'`; it was
  `'localstorage'`. Tokens no longer stay on a device after the tab is
  closed, and a reload still finds them. A new tab starts without them and
  gets them from the user's session (`checkSession()`, which the React
  provider calls on load) — one trip to the provider and back, nothing
  shown. **For an application:** nothing to do to follow the default; pass
  `cacheLocation: 'localstorage'` to keep the earlier behavior.
- **The contract says what a back-channel `logout_token` carries and how long
  it is good for.** The token has `iss`, `aud`, `iat`, `jti`, `events` and
  `sid` — and no `exp`, which OpenID Connect Back-Channel Logout 1.0 makes
  required and the authorization server does not issue. A receiver written
  to the specification refused the token; one that let it through had to
  pick for itself how old a token it would take. The contract now gives the
  rule (`LogoutToken`): by `exp` when there is one, otherwise 5 minutes from
  `iat`. Nothing about the token changed. **For an application that receives
  logout tokens:** apply the rule; a validator that requires `exp` must be
  told not to for these.

### Fixed

- **SDK 0.5.0 (breaking — where tokens are stored): two applications on one
  origin no longer share tokens.** The stored tokens were under keys that
  named no client, so a second application served from the same origin
  loaded the first one's tokens as its own, and its logout removed them —
  along with every other `authway.` key. The keys now carry the client id
  (`authway.cache.<clientId>.…`) and a client clears only its own. Tokens
  that 0.4.x left in `localStorage` are removed when the client starts; if
  they were issued to this client, the user is brought back from their
  session by `checkSession()` rather than from the old tokens. **For
  applications that share an origin:** move them to 0.5.0 together — one
  still on 0.4.x keeps its tokens under the keys the other removes.

### Removed

- **A client's `allow_email_signup` is gone (breaking).** It was stored,
  returned and shown as a checkbox in the console, and decided nothing: there
  is no password sign-up, and whether a first sign-in may create an account
  is the tenant's `signup_mode` (with `allowed_domains`). It is no longer
  accepted or returned by the client endpoints, nor carried in the answer of
  `GET /api/v1/login-flows/{flow}` (`client.allow_email_signup`). **For a
  caller:** stop sending it — it is ignored — and stop reading it. Migration
  033 drops the column, in a deployment of its own after the one that stopped
  using it; every row checked held the default.

## [0.12.0] - 2026-10-13

> Minor, with changes an application will notice. Every sign-in opens a
> session now, so single sign-on, `prompt=none` and back-channel logout work
> on every path; consent is skipped only by a client's registration or the
> user's remembered answer; an invited account's address is verified. The
> tenant settings `password_min_length` and `allowed_domains` take effect and
> `require_email_verification` is removed. The SDK changes listed here are in
> the repository and not yet published.

### Security

- **The credentials a client holds at another identity provider are encrypted
  at rest**: its Google, GitHub and Microsoft client secrets and its Apple
  signing key, set per client through the admin API, were stored as given.
  They are sealed with the deployment's at-rest key
  (`AUTHWAY_TOTP_ENCRYPTION_KEY`, the one that seals TOTP secrets — its name
  is older than this use), and values stored before are sealed when the API
  next starts. Nothing changes for callers: these fields were never returned.
  **For operators:** the key now protects these too — losing or rotating it
  makes a client with a sealed provider credential fail to load until the
  credential is entered again.

### Added

- **SDK (`@authway/client`, `@authway/react`, not yet published):
  `checkSession()` brings a signed-in user back to a page that has no
  tokens.** It was a method that returned `null`. It now sends the browser to
  the provider and back with `prompt=none` — nothing is shown — and the page
  at the redirect URI gets tokens from `handleRedirectCallback()`, or a
  `LoginRequiredError` when nobody is signed in. It leaves the page only on a
  browser a user has signed in on, and asks once. The React provider does it
  on load (`checkSessionOnLoad`, on by default) and puts the user back at the
  address they were at. No hidden frame is involved: a provider on another
  site does not get its session cookie there.
- **Two tenant settings do what they say.** `password_min_length` and
  `allowed_domains` were stored and returned, and nothing read them.
  `password_min_length` now raises the least password length for the
  tenant's users (8 to 72; a shorter password is refused with
  `password_too_short` and the length in force in `min_length`).
  `allowed_domains`, when it names domains, limits the addresses an account
  can be created for — an invitation to another address is refused
  (`email_domain_not_allowed`), and a first sign-in from one creates no
  account even with open signup. Values that could not be settings are
  refused where the tenant is created or changed.
- **A tenant's service credential can register its clients' back-channel
  logout address** (`backchannel_logout_uri` on its `POST /api/v1/clients`).
  The feature could only be turned on with the deployment's admin key; the
  address is held to the same rule whoever registers it.
- **Conformance: refresh tokens.** Four scenarios: one is issued for
  `offline_access` and not otherwise, renews the access token without
  changing `auth_time` or `amr`, is accepted once, and stops working when the
  user signs out everywhere.
- **SDK: `cacheLocation: 'sessionstorage'`** keeps tokens in the tab — they
  survive a reload and end with the tab. The default is unchanged
  (`'localstorage'`).

### Changed

- **SDK: `checkSession()` resolves a boolean** — whether the browser is on its
  way to the provider — instead of `AuthResult | null`, and
  `handleRedirectCallback()` throws `LoginRequiredError` (it was
  `AuthenticationError`, its base class) when the provider answers a request
  of this page with `login_required`, `consent_required` or
  `interaction_required`.

- **Every sign-in opens a session.** A password sign-in without "keep me
  signed in", and every sign-in by emailed link, used to leave no session at
  the authorization server at all. Until the user ticked a box, their next
  application asked them to sign in again, a logout had nothing to end, and
  applications that registered a `backchannel_logout_uri` were not told when
  the user signed out or was signed out. Now a sign-in opens a session
  whatever the user chose, and the choice sets only how long it lasts: the
  tenant's `session_timeout` (60 minutes unless set — the setting was stored
  but had no effect until now), or 30 days with "keep me signed in" (it was
  one hour). Reusing a session does not lengthen it.
  **What an application sees:** users who sign in to one application of a
  tenant are signed in to its others for the length of the session.
- **A user who arrives on an existing session is asked for consent like anyone
  else.** Arriving signed in used to skip the consent screen for any client.
  The question is skipped only when the user's earlier answer is remembered
  or the client is registered with `skip_consent`.
- **A flow that needs nothing from the user no longer opens a screen.** A
  sign-in in a browser that already has a session, and a consent that is not
  asked for, went by way of the login UI: the page loaded, asked the API what
  to show, and was told to go on. The API now settles such a flow where the
  authorization server sends the browser, so single sign-on and a request
  with `prompt=none` are a chain of redirects with no page load in it. A
  login screen is unaffected: it is opened only when there is something to
  show.
- **Consent the user asks to be remembered is kept until it is revoked**, not
  for an hour. `remember_for` is no longer part of
  `POST /api/v1/consent-flows/{flow}/accept`; a login screen that still sends
  it is not refused, the value is ignored.

### Fixed

- **SDK: `useRefreshTokens` does something.** The option was read and never
  used: no refresh token was ever asked for, and every signed-in page logged a
  failed renewal an hour later. When it is on, the SDK adds `offline_access`
  to the requested scope; the default is now `false`, which is what the SDK
  did all along. A client has to be registered for the `refresh_token` grant
  and the `offline_access` scope before an application turns it on.
- **An account created by accepting an invitation has a verified address.**
  Accepting an invitation proves the address it was mailed to, but the account
  was left with `email_verified: false` — which is what its tokens then told
  every application. Acceptance now marks the address verified, as does a
  password reset (also done from a mailed link), and accounts that an
  accepted invitation created earlier are corrected when the service starts.
- **A password set on accepting an invitation is held to the least length.**
  That request was not checked at all: any password, of one character, was
  stored. The rule now sits where passwords are stored, so every way of
  setting one meets it.
- **`GET /api/v1/users` lists the tenant named in `X-Tenant-ID`**, like the
  client list above: it looked only at the `tenant_id` query parameter.
- **A change to a client that the authorization server refuses is refused,
  and not kept.** `PUT /api/v1/clients/{id}` stored the change and answered
  `200` with `sync_status: failed` — the client's row then said one thing
  while the authorization server went on doing another. A refusal of what the
  change says (an address the server will not call) is now `400` with the
  same `code` as on creation, and nothing is stored. A server that cannot be
  reached still leaves the change in place and says so.
- **`GET /api/v1/clients` lists the tenant named in `X-Tenant-ID`**, as the
  rest of the admin API does. It looked only at the `tenant_id` query
  parameter and listed every tenant's clients for a call that named its
  tenant in the header.
- **A tenant's `session_timeout` has to be one**: 0 (the default) to 43200
  minutes. Anything else is `400` where the tenant is created or changed.
- **TOTP secrets in the rows of deleted users are encrypted too.** The step
  that encrypts secrets stored before encryption skipped users that had been
  deleted, whose rows keep the secret.
- **What an application asks of the sign-in screen reaches it again.**
  `connection` (start with this provider), `login_hint` (expect this address)
  and `ui_locales` (speak this language) on an authorization request were
  dropped where the API opens the login screen with a flow id — an
  application that sent its users "straight to Google" got the ordinary form.
  The login flow's answer carries them as `hints`, and the bundled login UI
  acts on them: it goes on to the provider, fills in the address, and switches
  language — once, so the user can still change either.
- **SDK: `LoginButton` and `LogoutButton` keep signing in and out when given
  an `onClick`.** The application's handler replaced the button's own. It now
  runs first, and can call `preventDefault()` to stop the button.
- **A client registered with `skip_consent` no longer shows its users the
  consent screen.** The registration was passed on to the authorization
  server, but the server reports it in a field the consent step did not read,
  so the screen was skipped only for a remembered answer.
- **An authorization request with `prompt=none` is always answered at the
  application.** With a session of another tenant in the browser, the user was
  shown a sign-in form; the application now gets `login_required`. With a
  session and a remembered consent it gets a code, for the application's own
  clients (`skip_consent`) too — the consent given on the user's behalf is
  remembered, which the authorization server requires of a silent request.

### Removed

- **The tenant setting `require_email_verification`.** It was stored, on by
  default, and never read; and there is nothing for it to require — every way
  an account is created proves its address (see Fixed). The field is no
  longer part of a tenant's settings; a stored value is ignored and dropped
  the next time the tenant is saved.
- **Samples that taught what is no longer there.** The Go services, the
  Next.js sample and the two front ends of the ASP.NET SPA sample are gone:
  they pointed at a component that was folded into the API, called endpoints
  that have been removed, or hand-rolled the authorization flow without the
  checks a real application needs. Three samples remain, one for each part an
  application can play — a server-side application (`samples/asp-sample`), a
  browser application (`samples/react-sdk-sample`, rewritten: one small file
  that signs in, restores the session after a reload and calls an API) and an
  API that accepts access tokens (`samples/asp-api`, the back end of the old
  SPA sample, now validating the token's audience and scope). CI builds all
  three.

## [0.11.0] - 2026-10-13

> Minor, with breaking changes to the two-factor calls of the account API:
> they are described by the contract now, `qr_code_data_url` is `otpauth_uri`,
> and every refusal carries a `code` (a state conflict is `409`). The
> deployment check compares the database with what the deployed image ships.

### Changed

- **The two-factor calls of the account API are part of the contract**
  (`packages/contract`, tag `account`): `setup`, `verify`, `status`, turning
  the factor off and regenerating recovery codes, with their answers and
  refusals. The conformance scenarios check every one of those answers
  against it. Two things changed to get there, both breaking for an
  application that calls them:
  - **`qr_code_data_url` in the answer of `setup` is now `otpauth_uri`.** It
    never held a data URL: it is the `otpauth://` URI to show as a QR code.
  - **Every refusal carries `code`**, as the rest of the API does —
    `mfa_already_enabled`, `mfa_not_set_up`, `mfa_not_enabled`,
    `invalid_code`, `mfa_code_required`, `unauthorized`. Turning the factor on
    before a setup, or off while it is off, is `409` (was `400`); a failure
    the caller cannot act on is `500 internal_error` (was `400`).

### Fixed

- **The deployment check compares the database with the migrations the
  deployed image ships**, not with the migration files of the tree the script
  runs from. Deploying an image built earlier (`-ImageTag … -SkipBuild`) from
  a tree that had moved on reported a failed deployment for a migration the
  image was never meant to apply — and a tree behind the image would have
  hidden one it did not apply. `GET /health` now lists the versions built into
  the API (`migrations`); `check-migration-status` takes them as `-Shipped`.

## [0.10.0] - 2026-10-13

> Minor, with one breaking removal. The second factor is closed off at its
> edges: an authenticator code is accepted once, turning the factor on ends
> the sessions and tokens opened before it (the session that turned it on is
> kept), and `POST /api/v1/users/mfa/recovery` — a way to guess recovery
> codes with a user's token — is removed.

### Security

- **An authenticator code is accepted once.** A code stays current for its
  30-second step and the one either side of it, and nothing recorded that it
  had been used: a code seen being typed, or caught on its way, could be
  presented again within that time — to sign in, to switch the second factor
  off, or to issue new recovery codes. The step of the last code accepted is
  now kept per user (migration 032, additive), and a code of that step or an
  earlier one is refused, also when two requests carry it at once
  (RFC 6238, section 5.2). A user who signs in twice within the same
  half-minute waits for their authenticator's next code.

- **Turning the second factor on ends the sessions opened before it.** A
  session opened on one factor, and the access and refresh tokens issued in
  it, stayed valid after the user turned two-factor authentication on —
  whoever already held one kept the account. `POST /api/v1/users/mfa/verify`
  now ends the user's other sessions and their tokens and tells the
  applications signed in on them; the session that turned the factor on is
  kept. The answer carries `sessions_ended`: `others`, or `all` when the
  token did not say which session it came from (one issued before this
  release) and every session — that one included — had to end, or `none` when
  the authorization server could not be reached. Access tokens now carry the
  id of their login session in their session data (`sid`, read back by
  introspection).

### Removed

- **`POST /api/v1/users/mfa/recovery` is removed.** It checked a recovery
  code and used it up, for nothing: signing in with a recovery code is
  `POST /api/v1/login-flows/{flow}/mfa/recovery`, and proving the second
  factor to change it takes the code in the request that changes it. What it
  did offer was a way to guess recovery codes with a user's token, outside the
  limits on failed sign-ins. The audit action `user.mfa_verified`, which only
  it recorded, is gone with it.

### Changed

- **A sign-in through another identity provider is recorded in the audit log
  with the same fields as any other**: `method`, `provider`, `challenge` and
  `remember` (and `client_id`, as before).

## [0.9.0] - 2026-10-13

> Minor, with breaking changes for operators. The address a client registers
> for back-channel logout can no longer point into the deployment's own
> network: it must be `https` at a public address, checked by the API and
> again by the authorization server each time it connects. The setting that
> opens private networks for development is renamed
> `AUTHWAY_ALLOW_PRIVATE_TARGETS` (the server refuses to start with the old
> name) and no longer opens link-local addresses. The admin console edits a
> client's API audiences and back-channel logout address.

### Security

- **A client's back-channel logout address can no longer point into the
  deployment's own network.** The authorization server POSTs to that address
  from inside the deployment, and any absolute `http(s)` URL was accepted —
  `localhost`, a private address, a cloud metadata endpoint. Now it must be
  `https` at a public address: loopback, private, shared and link-local
  addresses are refused whether written as such or behind a host name (looked
  up when the client is saved), and plain `http` is refused
  (`400 invalid_backchannel_logout_uri`). The authorization server refuses the
  same on its side (`CLIENTS_HTTP_DISALLOW_PRIVATE_IP_RANGES=true` in the
  shared settings): it refuses to register such a client, and it checks the
  address again each time it connects, so a host name that changes what it
  resolves to later does not get through either. **A client already
  registered with a local or private address stops being told about logouts**
  once the authorization server runs with that setting; a deployment whose
  applications are on its own network sets it to `false` there and
  `AUTHWAY_ALLOW_PRIVATE_TARGETS=true` on the API.

### Added

- **The admin console edits a client's API audiences and back-channel logout
  address.** Both could only be set through the API. The client form takes the
  audiences one per line and the logout address as one URL; emptying either
  clears it.

### Fixed

- **A client the authorization server refuses to register is answered `400`
  with the reason**, not `500 failed to create client`. Nothing is left
  registered.

### Changed

- **`AUTHWAY_WEBHOOK_ALLOW_PRIVATE_TARGETS` is now
  `AUTHWAY_ALLOW_PRIVATE_TARGETS`**, and also governs back-channel logout
  addresses. The server refuses to start with the old name set. Where it is
  set, link-local addresses (cloud metadata endpoints among them), multicast
  and reserved ranges are now refused all the same — it opens this host and
  private networks, nothing else. Local development and the conformance suite
  need it (and `CLIENTS_HTTP_DISALLOW_PRIVATE_IP_RANGES=false` on the
  authorization server) to reach a receiver on the same machine.

## [0.8.0] - 2026-10-13

> Minor, with breaking changes. Two-factor authentication now holds: a user's
> second factor is asked for however they sign in — with a password, an
> emailed link, or through another identity provider — and a token alone can
> no longer replace it, switch it off or issue recovery codes. A sign-in
> provider account belongs to one account per tenant, enforced by the
> database. Breaking for a custom login UI (redeeming a link can answer
> `next: mfa`, and that answer carries `flow`) and for callers of the
> two-factor API (turning the factor off and regenerating recovery codes need
> a code). Two retired `user_claims` columns are dropped. The conformance suite
> now drives sign-in through another identity provider against a stand-in.

### Security

- **A user's second factor is asked for however they sign in.** Only the
  password step asked for it: a user with two-factor authentication on who
  signed in with an emailed link, or through Google, GitHub, Microsoft or
  Apple, was signed in on that one factor — so whoever could read their mail
  could skip the second. Every means of signing in now ends in the same step.
  Redeeming a link answers `next: mfa` (with `mfa_challenge` and the `flow`
  it belongs to) for such a user, and a provider sign-in returns the browser
  to the login UI's second factor step,
  `<login UI>/mfa/verify?flow=…&mfa_challenge=…`, instead of to the
  application. The ID token's `amr` lists both factors (`email`/`fed`, then
  `otp` and `mfa`). What a provider asked of the user is not taken as the
  second factor. **A custom login UI must handle `next: mfa` from
  `POST /api/v1/magic-links/redeem` and serve `/mfa/verify`**; the bundled
  one does. The `mfa` answer now always carries `flow`.

- **A user's token alone can no longer replace their second factor or issue
  new recovery codes.** With two-factor authentication on,
  `POST /api/v1/users/mfa/setup` replaced the authenticator secret in use —
  the caller's authenticator then passed and the owner's no longer did — and
  `POST /api/v1/users/mfa/recovery/regenerate` handed out fresh recovery codes,
  both for nothing but the access token. Whoever held a user's token could
  take over the second factor. Now a setup is refused while the factor is on
  (`409 mfa_already_enabled`), and turning it off or regenerating recovery
  codes needs `{"code": …}`: a current authenticator code or an unused
  recovery code (`403 mfa_code_required` without it, rate limited like failed
  sign-ins). To change authenticators, turn the factor off first.

- **A sign-in provider account belongs to one account per tenant, and the
  database enforces it.** The application looks a provider account's link up
  before it links or creates an account, but two first sign-ins arriving
  together could both find nothing and link the same provider account to two
  accounts. Migration 030 adds a unique index per provider on
  `(tenant_id, <provider>_id)` among accounts that are not deleted; a sign-in
  that loses that race is signed in to the account the provider account is
  linked to. A database where two live accounts in one tenant already share a
  provider account must resolve that before upgrading — the migration's header
  has the query.

### Added

- **Conformance scenarios for sign-in through another identity provider.**
  The suite plays the provider itself (a stand-in it serves at
  `CONFORMANCE_IDP_STANDIN`) and checks what the provider under test does with
  its word: an existing account is reached by an address the provider has
  verified, the provider account then names the user whatever address it
  reports, an unverified address reaches no account, and a user's own second
  factor is still asked for. A deployment that offers such sign-in must be
  given a stand-in to run the suite. For Authway, `AUTHWAY_GOOGLE_AUTH_URL`,
  `AUTHWAY_GOOGLE_TOKEN_URL` and `AUTHWAY_GOOGLE_USERINFO_URL` say where Google
  is reached; they are refused outside development.

### Fixed

- **Every sign-in records the user's last sign-in time.** Only a sign-in
  through an identity provider did; one with a password or an emailed link
  left `last_login_at` as it was.

- **A user can turn their second factor off.** `DELETE /api/v1/users/mfa` was
  answered by the admin route for `/api/v1/users/{id}` (401) and never reached
  its handler.

### Removed

- **`user_claims.claim_type` and `user_claims.is_permanent` are dropped**
  (migration 031). They told apart kinds of claims that no longer exist, and
  nothing has written or read them since. The drop cannot be undone: if your
  database may hold values there worth keeping, read them out first — the
  migration's header has the query and the column definitions. Upgrade to this
  version from one that already ignores the columns (0.7.0 or later), so the
  instances still running while the migration is applied are not affected.

## [0.7.0] - 2026-10-12

> Minor, with breaking changes for API consumers: a user can no longer write
> the claims in their own tokens (an application's backend does, through the
> admin API or a tenant's service credential), and signing in with a provider
> reaches an account only through an address the provider has verified or an
> existing link. New for relying parties: `amr` in the ID token, an `aud` that
> comes from the client's registration, a documented way for an API to verify
> an access token, back-channel logout, token introspection, and browser
> origins that follow a client's registration. Client secrets are no longer
> stored. The SDK packages are versioned separately.

### Security

- **Only a trusted party writes the claims in a user's tokens.** A user could
  write any claim into their own tokens with their own access token
  (`PATCH /api/v1/claims`, `PATCH /api/v1/claims/user`) — including `role` or
  `permissions`, which a relying party may decide access from — and on some
  consent paths even replace `tenant_id`, `email`, `name` or `email_verified`.
  Claims are now written only through the admin API or a tenant's service
  credential (see Added), and a stored claim never replaces one Authway
  asserts: on every consent path Authway's claims are applied last, and stored
  claims with such names are left out of tokens.

- **A provider sign-in reaches an account only through a verified address or
  an existing link.** Signing in with Google, GitHub, Microsoft or Apple found
  the account by the address the provider reported, without asking whether the
  provider had verified it — and Microsoft reports an address that the
  administrator of the provider-side directory can set freely. Whoever
  controlled such a provider account could sign in as the owner of the address.
  An account is now found by its link to the provider account; an address is
  used only for the first sign-in, and only when the provider states it is
  verified (see "Signing in with a provider" in `docs/FEATURES.md`). A sign-in
  that does not qualify is refused with `access_denied`. Microsoft sign-in
  requires the app registration to emit the `xms_edov` claim.

- **A client's secret is no longer stored.** The API kept every confidential
  client's secret as it is, although nothing needs it back: the authorization
  server authenticates the client with its own copy, and an update that names
  no secret keeps the one it has. A new or regenerated secret is now kept only
  as a password hash, an update no longer sends the secret anywhere, and on
  start the secrets of existing clients are hashed. The secrets already stored
  are left in place — removing them cannot be undone, so it is a step for the
  operator: once every client has a hash,
  `UPDATE clients SET client_secret = '' WHERE client_secret_hash <> '';`.

### Added

- **A resource server can ask whether a token is still good (token
  introspection, RFC 7662).** `POST /api/v1/oauth2/introspect`, called by a
  confidential client with its id and secret, answers for the tokens of that
  client's tenant — active with the contract's claims, or `{"active": false}`
  for anything else. It is for an API that must know at once that a user
  signed out; an API that accepts a JWT until it expires does not need it.
  `GET /api/v1/capabilities` reports `token_introspection`. See "When an API
  must know at once" in `docs/BACKEND_INTEGRATION.md`.
- **Applications are told when a user's session ends (back-channel logout).**
  A client registers `backchannel_logout_uri`; when a session ends — the user
  signs out of any application, signs out everywhere, resets their password or
  deletes their account — the provider POSTs a logout token to the address of
  every application signed in on that session (OpenID Connect Back-Channel
  Logout 1.0). The token names the session by `sid`, which the ID token now
  documents as part of the contract. `GET /api/v1/capabilities` reports
  `backchannel_logout`. See "Telling other applications about a logout" in
  `docs/FEATURES.md`.
- **`GET` and `PATCH /api/v1/users/{id}/claims`** — an application's backend
  reads and changes the claims stored for a user, which go into the user's
  tokens from their next authorization on (the ID token at the top level).
  The body is a JSON merge patch of `claims`: a value sets a claim, `null`
  removes it. Callers: the admin API key or session, or a tenant's service
  credential with the new `admin.claims:write` scope, which reaches only that
  tenant's users. A claim Authway asserts or OAuth / OpenID Connect defines,
  or one starting with `_`, is refused with `400 reserved_claim` (with
  `keys`); claims over 8 KB as JSON with `413 claims_too_large`. Each change
  is audited as `user.claims_updated` (names, not values), which the security
  view lists. `GET /api/v1/capabilities` reports the feature as
  `custom_claims`. See `docs/api/claims.md`.

- **The ID token says how the user signed in (`amr`).** `pwd` for a password,
  `otp` for an authenticator code and `mfa` when a second factor was used
  (RFC 8176); `email` for an emailed link and `fed` for a social provider. A
  session reused without signing in again keeps the methods it was opened
  with, as it keeps `auth_time`. The contract's `TokenClaims` now also states
  which claims the provider vouches for, that `sub` is stable and survives a
  move between deployments, that `tenant_id` is always present, and that the
  name is one `name` claim.

- **The contract has a resource server profile (`JwtAccessToken`).** An API
  that receives access tokens verifies them with a standard JOSE library, the
  issuer and the keys discovery publishes, and reads `sub`, `client_id`,
  `scope` and Authway's claims at the top level — the same way for every
  provider. A client gets such tokens by registering with
  `access_token_strategy: jwt`. Conformance verifies an access token this way,
  with nothing that knows the authorization server, and that a changed token
  and another issuer's are refused. `docs/BACKEND_INTEGRATION.md` no longer
  suggests token introspection, which no resource server can reach.

- **A client names the APIs its access tokens are for (`audience`).** The
  identifiers become the token's `aud` claim, so an API accepts only tokens
  issued for it instead of every token of the issuer. Set on client
  registration and update (`"audience": ["https://api.example.com"]`; an empty
  list clears it); granted without any change to the application's
  authorization request, narrowed to the ones a request names. Migration 027
  adds the column, empty for every existing client. See
  `docs/api/client-management.md`.

### Removed

- **The user-token claims endpoints**: `POST /api/v1/claims/update`,
  `GET`/`PATCH /api/v1/claims`, `DELETE /api/v1/claims/{key}` and
  `GET`/`PATCH /api/v1/claims/user`, with the session-only ("pending") claims
  and the re-authentication URL they returned. Move claim writes to the
  application's backend and `PATCH /api/v1/users/{id}/claims`.
- **SDK (`@authway/client`, `@authway/react` 0.4.0)**: `updateClaims`,
  `updateUserClaims`, `getUserClaims`, the `enableDynamicClaims` and
  `claimsUpdateInterval` options, and `updateClaims` of the React context and
  `useClaims`. `getClaims()` and `useClaims()` now read the claims from the ID
  token only.

### Changed

- **Claims are read from one place when tokens are issued.** The copies kept
  in Redis per sign-in and per pending update are gone, and with them a rule
  that would skip the consent screen for a user whose claims had just been
  updated. Whether the user is asked for consent now depends only on the
  client (`skip_consent`), a remembered consent, a silent request
  (`prompt=none`) or single sign-on — never on what is stored about the user.
  The claims service no longer uses Redis.

- **`samples/asp-sample` is rewritten as a reference server-side relying
  party** (.NET 10): the provider's answer lands in a temporary cookie and the
  session is built from the application's own user record, found by issuer and
  `sub`; state, nonce and PKCE stay on; only the ID token is carried into the
  session; every endpoint comes from discovery. It no longer ships a client
  secret — settings come from `dotnet user-secrets` or the environment. The
  popup, silent re-authentication and claim-writing demos are gone.
  `docs/BACKEND_INTEGRATION.md` gains a section on server-side web apps.

- **The authorization server's settings are written once**
  (`configs/hydra.shared.env`) and read by local development, CI and the
  deploy scripts, whose check now compares every one of them with what is
  deployed. With that: discovery advertises the scopes and claims of the
  contract (`profile`, `email`; `tenant_id`, `email`, `email_verified`, `name`,
  `auth_time`, `amr`), and a JWT access token names its scopes in `scope` — the
  space-separated string of RFC 9068 — as well as in `scp`. The local stack no
  longer advertises pairwise subject identifiers, which no deployment did.

- **A message the mail service did not take is tried again sooner, and once
  more.** After a timeout, an unreachable service, a 429 or a 5xx, the message
  is sent again after 5 seconds, 30 seconds and 2 minutes (was 45 seconds and
  2 minutes), and one attempt waits at most 15 seconds for an answer (was 30).
  The longer first wait existed so a retry would not overlap the attempt that
  timed out; the mail service now answers a repeated message with the one it
  already holds.

### Fixed

- **A browser application can call the API from the origin registered on its
  client.** `allowed_origins` was required for a single-page application and
  then never used: the API admitted only the deployment's own origins, so an
  application's pages could not read `/.well-known/authway-config` (which the
  JS SDK does unless `issuer` is set) or call `/api/v1/profile/me`. Now the
  documents that describe the deployment are readable from any origin, and an
  origin registered on an active client may call the routes a user calls with
  their own token — without cookies, and never the admin API. The deployment's
  own origins (`AUTHWAY_CORS_ALLOWED_ORIGINS`) behave as before.
- **An audience the authorization request asked for is granted.** The consent
  step read the requested audience under the wrong name and always granted
  none, so `aud` stayed empty even for a client the authorization server
  allowed it for.
- **Regenerating a client's secret keeps its post-logout addresses.** The
  update sent to the authorization server left them out, which reset them
  there until the client was next saved.
- **The ID token carries `email_verified` on every consent path.** It was
  missing when a client skips the consent screen or the user is signed in
  silently.
- **Signing in with a provider records the link and the verified address.**
  The provider account's identifier and `email_verified` were set in memory
  and never stored, so the ID token said `email_verified: false` after a
  Google sign-in.
- **A refused provider sign-in appears in the tenant's audit log.** It was
  recorded outside any tenant with the reason `oauth_callback_failed`, so a
  tenant's administrators could not see attempts against it. It is now recorded
  against the client's tenant with the reason (`not_invited`,
  `email_not_verified`, `linked_to_another`).
- **Mail handed to a mail service that answers `202 Accepted` is no longer
  logged as failed.** A Sendway deployment that queues a message and delivers
  it afterwards answers 202; only 200 counted as success, so every message was
  recorded as a failure although it went out. Any 2xx now means the message
  was taken.

## [0.6.0] - 2026-10-12

> Minor, with breaking changes for API consumers: email verification and
> password reset moved under `/api/v1`, `GET /api/v1/config` and admin
> impersonation are gone, webhook `session.*` events are gone, and the audit
> action list only names what is recorded. New: self-service account deletion
> with a recent-sign-in requirement, top-level claims in JWT access tokens,
> webhook events that are actually sent, and an OpenAPI contract covering the
> login UI API and administration. The SDK packages are versioned separately.

### Added

- **A user can delete their own account**: `DELETE /api/v1/profile/me` with
  the user's access token ends their sessions, consents and tokens, deletes
  the account and sends `user.deleted`. The user must have signed in within
  the last 10 minutes; otherwise the answer is the step-up challenge of
  RFC 9470 (`401 insufficient_user_authentication` with `max_age`). See
  `docs/api/account.md`. `GET /api/v1/capabilities` reports it as
  `account_deletion`.
- **A JWT access token carries Authway's claims at the top level**:
  `tenant_id`, `email`, `name` and `auth_time` sit beside `sub`, where any JWT
  library reads them, and the contract describes them (`TokenClaims`). They
  were only inside the `ext` object, a shape specific to the authorization
  server; `ext` is still there, so existing code keeps working. Takes effect
  when the authorization server is redeployed with the bundled settings.
- **Access tokens carry `auth_time`** — when the user of the session the token
  came from last signed in. Refreshing a token, or reusing an open session,
  does not change it.
- `GET /api/v1/profile/me` is part of the contract.
- **The contract covers managing tenants, clients, users, invitations and
  webhooks, and reading the audit log.** Creating, reading, updating and deleting tenants; listing, reading and
  updating clients and regenerating a secret; listing, reading and updating
  users; listing, reading, resending and revoking invitations; creating,
  listing, reading, changing, testing and deleting webhooks, their event list
  and their deliveries; querying, reading, summarizing and purging the audit
  log. Every admin operation lists its `401`, and the conformance suite
  exercises each of them.

- **Webhook receivers can verify deliveries.** Creating a webhook answers its
  signing secret once (`secret`), and `POST /api/v1/webhooks/{id}/rotate-secret`
  issues a new one; until now the secret was never shown, so no receiver could
  check a signature. The admin console shows the secret after creating or
  rotating. [docs/api/webhooks.md](docs/api/webhooks.md) describes deliveries,
  retries and verification.

- **OpenAPI description of the login UI API (`packages/contract`).** Login,
  consent and logout flows, sign-in links, capabilities, email verification,
  password reset and invitations, plus the admin operations that provision a
  client and a user, as one OpenAPI 3.1 document. The conformance suite now checks every answer a provider gives
  against it — status codes and bodies — so another implementation is held to
  the same document.

### Changed

- **The email verification and password reset routes moved under `/api/v1`.**
  `/api/email/send-verification`, `/verify`, `/forgot-password`,
  `/verify-reset-token` and `/reset-password` are now
  `/api/v1/email/…`, like every other route of the API; the old paths answer
  `404`. The bundled login UI calls the new paths — deploy it together with
  the API. A custom login UI must change the five paths.
- **`/.well-known/authway-config` is the one bootstrap document**, and part of
  the contract: `issuer`, `api_url`, `auth_ui` (new — the login UI's address)
  and `version`. `oauth_url` is still answered for SDK releases before 0.3.0
  and will be removed; read `issuer`.
- **Webhook deliveries are queued.** Each event started its own background
  task per receiver, which then slept through its retry waits. Deliveries now
  run on a fixed set of senders with a bounded queue, and one that fails goes
  back into the queue when its wait is over; an event that finds the queue
  full is dropped and logged. Treat a webhook as a prompt to synchronize — the
  audit log keeps every event.
- **Admin authentication refusals carry a `code`.** `unauthorized` for a
  missing or rejected credential, `insufficient_scope` for a service
  credential without the needed scope, `admin_api_not_configured` when no
  admin key is set, `invalid_credentials` for a wrong admin console password.
  A refusal that carries only an HTTP status now uses a code named after it
  (`unauthorized`, `forbidden`, `conflict`, `too_many_requests`,
  `bad_gateway`, `service_unavailable`, `internal_server_error`) instead of
  `request_error`, and the `strict_sync` 502 carries `upstream_sync_failed`.
  Tenant refusals name their reason: `tenant_slug_taken`,
  `default_tenant_protected`, `tenant_has_users`, `tenant_has_clients`,
  `tenant_has_service_clients`.
- **Invitation administration answers with codes and pages.** An admin call
  that names no tenant answers `400 tenant_required` (it answered `401`, which
  sent the admin console to its sign-in screen). Inviting an existing member or
  an already-invited address answers `409` with `user_already_member` or
  `invitation_already_pending`; revoking or resending one that is no longer
  pending answers `409 invitation_not_pending`, and an unknown id `404`.
  `GET /api/v1/invitations` applies `status`, `limit` and `offset` and answers
  `{invitations, total, limit, offset}` — it ignored them and answered
  `{invitations, count}`.
- **Requests that send mail no longer wait for it to be delivered.**
  Inviting someone, requesting a sign-in link, a password reset or a new
  verification mail answer as soon as the request is recorded; the mail is sent
  in the background and a failure is logged. These requests waited for the mail
  service, up to 30 seconds — 28 when it was starting from idle. Mail goes out
  from a fixed set of senders with a bounded queue; a message that finds the
  queue full is dropped and logged, and the request answers as it otherwise
  would. On shutdown the server finishes requests in progress and the mail
  they handed over before it exits.
- **Mail that fails for a passing reason is sent again.** When the mail
  service times out, cannot be reached, or answers `429` or `5xx`, the message
  is tried again after 45 seconds and after a further 2 minutes. Each message
  carries an idempotency key derived from its content, so a retry of a send
  the mail service did complete is not delivered twice. Retries stop when the
  server shuts down.
- **An admin call that names a tenant reaches only that tenant's resources.**
  Reading, changing or deleting a client, user, invitation, webhook or audit
  entry by id while naming another tenant (`X-Tenant-ID` or `tenant_id`)
  answers `404 not_found`, as for an id that does not exist; it acted on the
  resource whatever tenant was named. A call that names no tenant still
  reaches every tenant's resources with the admin key.
- **Audit log reads refuse malformed filters.** An unknown `action` or
  `severity`, a `success` other than `true`/`false`, a malformed `actor_id` or
  time, or a `limit`, `offset`, `hours` or `retention_days` outside its range
  answers `400 invalid_request`; these were ignored or replaced, so a typo
  returned unfiltered results and a purge asking for 7 days of retention kept
  90. An unknown entry answers `404 not_found`. `GET /api/v1/audit/actions`
  lists every action an entry can carry (it missed tenant, webhook, consent
  and admin actions). User activity answers `{logs}` and security events
  `{logs, hours}`, without `count`; a summary that cannot be computed answers
  `500` instead of zeros.
- **Webhook signatures cover the time they were made.** `X-Webhook-Signature`
  is `t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>">`, signed afresh
  for each attempt, so a receiver can refuse a replayed delivery;
  `X-Webhook-Timestamp` is gone. Retries of one event carry the same payload
  `id`.
- **Webhook administration refuses what it used to rewrite.** A
  `retry_count` outside 0–10, a `timeout_secs` outside 1–60 (the limit was
  120), a URL that is not absolute http(s), an empty or unknown event answer
  `400 invalid_request`; creating a webhook replaced such values with defaults
  and changing one skipped them. `retry_count` now counts retries after the
  first attempt — it counted attempts, so `0` sent nothing. Testing a webhook
  sends one event to that webhook, enabled or not, and answers `{delivery}`
  with the outcome; it sent the test event to every enabled webhook of the
  tenant subscribed to it and answered only a message. An unknown webhook id
  answers `404 not_found`. The list answers `{webhooks}` and the delivery list
  `{deliveries}`, without `count`.
- **`email.sendway_base_url` has no default.** Set
  `AUTHWAY_EMAIL_SENDWAY_BASE_URL` when `AUTHWAY_EMAIL_USE_SENDWAY=true`; the API
  refuses to start without it.
- **Every refusal from these endpoints carries a `code`.** Email verification,
  password reset and invitation endpoints answer errors as `{error, code}`
  like the login flows (`invalid_request`, `invalid_token`, `token_expired`,
  `invitation_not_acceptable`, `invitation_not_accepted`). A rate-limited
  request answers `429` with `error` as a message to show, `code:
  too_many_requests` and `retry_after` — previously `error` held the code and
  the text was in `message`.
- **Framework-level refusals use the same shape.** An unknown route, a wrong
  method or an unexpected failure answered `{error: "request_error", message,
  code: <HTTP status>}`; they now answer `{error: <message>, code}` with codes
  `not_found`, `method_not_allowed`, `request_too_large`, `invalid_request` and
  `internal_server_error`. Handlers that refuse with a framework error (for
  example deleting an unknown user) answer this way too.

### Fixed

- **Webhooks send the events they list.** Only the `test` event was ever
  sent: nothing raised `user.created`, `user.deleted`, `client.updated` or any
  other event a webhook could subscribe to. Each is now sent when the audit
  log records it — see `docs/api/webhooks.md` for when, and for the `data`
  every event carries (`resource` and `actor`, each a `type` and an `id`; no
  profile data).
- **Account creation is recorded in the audit log** as `user.created`,
  whichever way the account came to be — an accepted invitation, a first
  sign-in by link, a first social sign-in. It was not recorded at all.
- **A desktop or command-line app can be registered as it is.** A public
  client using `authorization_code` was refused without `allowed_origins`
  whatever its redirect URIs, so a native app — which has no browser origin —
  had to invent one; and a private-use scheme redirect such as
  `com.example.app:/callback` was refused as "not a URL". Allowed origins are
  now required only when a redirect URI is a web page, and a redirect URI is
  checked as an absolute URI without a fragment (`invalid_redirect_uri`). A
  loopback redirect registered without a port (`http://127.0.0.1/callback`)
  is accepted on any port, per RFC 8252; see `docs/api/client-management.md`.
- **The audit log records failures as failures.** Every event logged as a
  failure — failed sign-ins and MFA, refused admin calls — was stored with
  `success: true`, so filtering on `success=false` found nothing and the
  summary's `failed_operations` was always 0. Migration 025 corrects the rows
  already written (failure actions and rows carrying an error message).
- **A client created with `allow_email_signup` or `allow_email_login` off
  keeps it off.** Creating one stored both as on; updating was not affected.
  Clients created before this release should be checked in the console.
- **A webhook keeps `enabled: false` and `retry_count: 0`.** Creating one
  stored them as `true` and `3`. Changing a webhook's events failed, and the
  admin console's webhook edits never reached the API (it sent `PUT` to a
  `PATCH` route).
- **Inviting someone, creating a webhook and starting an impersonation from
  the admin console work.** These calls did not name the selected tenant; the
  API refused them with `401` and the console signed the administrator out. The
  console now names the selected tenant on every request (`X-Tenant-ID`, which
  the API's CORS policy now allows — the unused `X-Admin-API-Key` and
  `X-Admin-Token` entries are gone from it), and every admin call that needs a tenant and gets none — invitations, webhooks,
  audit, impersonation — answers `400 tenant_required`. The invitations list
  also showed every invitation on every page and ignored the status filter.
- **Saving a client in the admin console no longer turns off consent
  skipping.** Reading a client did not return `skip_consent` or
  `skip_logout_consent`, so the edit form loaded them as off and wrote that
  back on every save. Reads now return every field an update accepts except
  provider credentials.
- **A public client's secret cannot be regenerated.** It has none: the call
  stored a new secret the client never uses. It now answers `400` with code
  `public_client_has_no_secret`.
- **`@authway/client` and `@authway/react` load through `require`.** Their
  `main` and `exports` pointed CommonJS consumers at `dist/*.cjs`, but the build
  wrote `dist/*.js`, so `require('@authway/client')` (and CommonJS bundlers or
  test runners) failed with `MODULE_NOT_FOUND`; `import` was unaffected. The
  CommonJS build is now `dist/*.cjs`, and `import` and `require` each resolve
  their own type declarations (`.d.mts` / `.d.ts`). The script-tag example for
  the popup callback is now `<script type="module" src=".../popup-callback.mjs">`.
- **A misnamed or duplicated migration file stops the API instead of being
  skipped.** A `.sql` file without a `<version>_` prefix was never applied, and
  two files with the same version left one of them recorded as applied without
  running. The API now refuses to start in both cases, naming the files.

### Removed

- **Audit actions nothing recorded.** `user.password_changed`, `user.locked`,
  `user.unlocked`, `session.created`, `session.revoked`, `session.expired`,
  `token.issued`, `token.refreshed`, `token.revoked` and `admin.action` were
  offered as filters by `GET /api/v1/audit/actions` although no entry ever
  carried them; filtering by one now answers `400`. The security view
  (`GET /api/v1/audit/security`) asked for four of them and so showed little:
  it now lists refused sign-ins and second factors, a second factor turned
  off, a password reset, a deleted account and a revoked consent.
- **Admin impersonation.** `POST /api/v1/admin/impersonate` issued a token
  that nothing accepted — no API, login screen or SDK read it — and the
  console opened itself with that token in the address. The endpoints under
  `/api/v1/admin/impersonate` and the console page are removed. Acting for a
  user will return as delegated tokens that name both the user and the
  actor. Migration 026 drops the `impersonation_sessions` table; it
  held no rows on the deployments checked, but look at yours before
  applying it if that may differ.
- **`GET /api/v1/config`.** It repeated `/.well-known/authway-config` under
  different field names (`auth_server`, `api_server`). Read the bootstrap
  document instead.
- **Webhook events `session.created` and `session.revoked`.** Nothing sent
  them. A webhook that already lists either keeps working for its other
  events; remove them the next time you change its `events`, which is refused
  while they are listed. `user.login` and `user.logout` are the events for a
  sign-in and a sign-out.
- **The PowerShell migration runner** (`run-migration*.ps1`, the
  `-SkipMigration`/`-ForceMigration` switches of `deploy-all.ps1`, and
  `scripts/test/`). The API applies migrations at startup; these had no effect
  or no longer ran. `scripts/deploy/<target>/check-migration-status.ps1` shows
  what a deployed database has applied.
- **Columns and tables nothing used** (migration 024): the per-client logout
  policy on `clients`, the OAuth parameters, login challenge and `used` flag on
  `magic_link_tokens`, `audit_logs.description`/`metadata`, the summary columns
  on `webhooks` and `webhook_deliveries`, and the `sessions` and
  `system_config` tables. The `clients` columns still hold the logout settings
  clients were configured with before 0.5.0 stopped applying them; export them
  first if you want that record. If you wrote to any of the others yourself,
  copy the data out before upgrading. Tests now fail when the migrated schema has a column or
  table no model maps.

### Security

- **Deleting a user ends their sessions and tokens.** An administrator's
  `DELETE /api/v1/users/{id}` removed the account but left the user's sign-in
  sessions, consents and refresh tokens at the authorization server, where
  they stayed usable. They are now revoked before the account is deleted; if
  that fails the answer is `502 authorization_server_unavailable` and nothing
  is deleted.
- **Verification, password reset and sign-in link requests answer alike for
  every address.** A verification request for an address that was already
  verified answered differently from one with no account, and a reset
  request for an account answered differently from one without — enough to
  tell which addresses are registered. A mail that cannot be sent no longer
  changes the answer either (it answered `500`, or `502` for a sign-in link).
- **Removed `GET /api/v1/profile/{id}`.** Any signed-in user could read
  another user's email and name with it, whatever their tenant. A user reads
  their own profile with `GET /api/v1/profile/me`.
- **Webhooks cannot reach the server's own network.** A delivery to a
  loopback, private, link-local or shared address is refused when it connects
  — whatever the URL's hostname resolves to — and a URL naming one, or
  `localhost`, is refused when the webhook is saved. Deliveries no longer
  follow redirects or use proxy settings. Set
  `AUTHWAY_WEBHOOK_ALLOW_PRIVATE_TARGETS=true` where receivers run on the same
  network or on a developer's machine.
- **Removed `GET /api/v1/invitations/pending`.** It was public and returned,
  for any email address, its pending invitations with tenant name, inviter
  name and role — enough to map who is being invited to which organization.
  Nothing used it; invitation links carry their own token.

## [0.5.0] - 2026-10-07

> Minor: the central API is the only login backend, and login, consent and
> logout screens talk to it through flow endpoints keyed by an opaque flow id
> (breaking for custom login screens — see `docs/api/login-flows.md`). New:
> capabilities, sign-in by emailed link, per-tenant open sign-up, runtime
> configuration for the UI apps, scoped service credentials. The SDK packages
> are versioned separately.

### Added

- **Sign-in with an emailed link, as a step of the login flow.** A client that
  enables `magic_link` gets an "Email me a sign-in link" option on the login
  screen. `POST /api/v1/login-flows/{flow}/magic-link` (`{email}`, answers
  `next: email_sent` whether or not the address may sign in) emails a link;
  its landing page shows whose link it is (`POST /api/v1/magic-links/inspect`,
  which does not use it up) and completes the login only when the user
  continues (`POST /api/v1/magic-links/redeem`, answering `next: redirect`).
  The application receives ordinary OAuth tokens. The link must be opened in
  the browser that started the sign-in — the authorization server binds the
  login to that browser. Sending is limited to 5 requests per 15 minutes from
  one IP address.

- **`GET /api/v1/capabilities`** — what a deployment offers: `multi_tenant`,
  `providers` (social providers it has credentials for), `magic_link`, `mfa`,
  `signup_modes`, and `token_exchange`/`ciba` (both `false`). The admin console
  uses it to grey out social providers nobody has credentials for (a client
  with its own Google or GitHub app keeps them).

- **Runtime configuration for the login UI and the admin console.** Both apps
  load `/config.js` before starting and read their API URL (and the issuer
  shown in settings, and the optional telemetry connection string) from
  `window.__AUTHWAY_CONFIG__` first, then from the build-time `VITE_*`
  variables. A production build with neither now calls the API on its own
  origin, so one build serves any domain — a deployment replaces
  `/config.js` instead of rebuilding. `/config.js` is served uncached.

- **Conformance suite (`packages/conformance`).** Black-box scenarios that
  drive a running provider only through its public surfaces — OIDC
  discovery, authorization code + PKCE, userinfo, the login-screen backend
  and the admin API — plus an SMTP capture service. A user is provisioned the
  way a real one arrives (admin invitation, accepted from the mailed link).
  Covers login, retry after a wrong password, client-error answers for bad
  flow ids, token invalidation on logout, and that every backend path the
  bundled login screens call is routed.

- **Scoped service credentials for consumer-app client provisioning.**
  Consumer apps that need to programmatically create OAuth clients (e.g. a
  deploy pipeline registering a new environment's client) previously had
  only one option: the deployment-wide `ADMIN_API_KEY`, which can do
  anything to any tenant. `POST /api/v1/tenants/:id/service-clients` now
  mints a tenant-scoped, revocable `client_credentials` credential (a
  standard OAuth2 M2M grant against the existing Hydra instance) that can
  only create OAuth clients — nothing else — in the one tenant it was
  issued for, and only with a whitelisted field subset (no
  provider-secret, MFA, or logout-policy fields). Revoke via `DELETE
  .../service-clients/:id`, list a tenant's credentials via `GET
  .../service-clients` (paginated; never returns a secret — the raw
  secret is shown once, at creation).

- **Per-tenant open sign-up.** Onboarding was invite-only for every tenant,
  with no way to relax it: a first-time social or magic-link sign-in for an
  uninvited address was always rejected, which rules out a self-service,
  public-signup product built on Authway. A tenant can now opt into open
  sign-up (the admin console's tenant creation form has an "Allow public
  sign-up" toggle, off by default) — every other tenant keeps the existing
  invite-only behavior unchanged.

### Fixed

- **Following a magic link now marks the address verified.** The flag was set
  on the in-memory user only and never saved.

- **RP-initiated logout no longer fails for clients on the default logout
  policy.** The logout backend looked for `post_logout_redirect_uri` in its
  own request, but the authorization server never passes it to the logout
  screen — so for every client on the default `strict` policy the logout was
  refused and the user was left on an error screen. The authorization server
  already checks that address against the client's registered
  `post_logout_redirect_uris` before a logout starts, and it alone decides
  where the browser goes afterwards; the logout backend now just completes the
  flow and revokes the user's sessions.

- **An unknown or already-used flow id is a client error on every step.**
  Accepting or rejecting a login or consent with such an id answered 500 or
  502; every step now answers 400 `invalid_flow` or 410 `flow_expired`, as the
  lookups already did.

- **The login rate limit now counts per route, not per address.** The limiter
  keyed its counter on the request path, so once a flow id is part of the path
  every new sign-in attempt started a fresh counter. It now keys on the route,
  so five failed passwords from one address are five, whichever flow they used.

- **Social sign-in now works when the login UI and the API are on different
  sites.** The sign-in used to start with a cross-origin `fetch` whose response
  set the cookie that binds the provider round trip to the browser; browsers
  drop such a cookie when the two origins are different sites, and the callback
  then refused every sign-in. Sign-in now starts with a page navigation to the
  API, which sets the cookie first-party (`Secure; SameSite=None` over HTTPS,
  so Apple's `form_post` callback also carries it) and redirects to the
  provider.

- **The API enforces which sign-in methods a client allows.** The password step
  and social sign-in are refused for a method the client has not enabled
  (`sign_in_method_not_allowed`, or an OAuth `invalid_request` back to the
  application); before, only the login screen hid them. Social sign-in also
  takes the client from the login flow instead of from the request.

- **A failed social sign-in now ends in the browser flow.** When Google,
  GitHub, Microsoft or Apple sent the user back with an error, or the exchange
  failed, the callback answered with a JSON error page — including hints about
  the server's OAuth configuration and, on one path, the authorization
  server's admin address. Once the sign-in request is known it is now rejected
  and the user returns to the application with a standard OAuth error;
  otherwise the login UI's error screen explains what happened. An address
  without an invitation is reported as `access_denied`, not as a server
  failure.

- **PKCE verifiers and state values were slightly biased.** They mapped random
  bytes onto a 66-character set with `% 66`; the set is now the 64 unreserved
  characters, which divides 256 evenly.

- **A wrong password no longer ends the sign-in.** The password endpoint used
  to reject the whole authorization request on bad credentials, so a single
  typo sent the user back to the application with an `invalid_credentials`
  OAuth error and they had to start over. It now answers `401` with
  `code: "invalid_credentials"` and leaves the request open; the login screen
  shows a localized message and the user retries in place (attempts remain
  bounded by the login rate limit). Unknown email and wrong password still
  produce the same answer.
- **Unknown or spent login/consent requests are client errors.** Looking up a
  login or consent challenge that does not exist now returns `400`
  (`invalid_flow`), and one that was already handled or expired returns `410`
  (`flow_expired`), instead of `500`. Only a failure to reach the
  authorization server is reported as an upstream error (`502`). Error bodies
  on these paths no longer include the authorization server's internal admin
  address or the raw upstream error.

### Changed

- **The login flow names the sign-in methods to offer (breaking for custom
  login screens).** `GET /api/v1/login-flows/{flow}` answers
  `client.sign_in_methods` — `"email"` for the password form, then the social
  providers the client enables *and* someone has credentials for — in place of
  `enabled_auth_providers`, `allow_email_login` and the per-provider
  `*_oauth_enabled` flags. Social sign-in with a provider nobody has
  credentials for is refused instead of sending the user to the provider with
  an empty `client_id`.

- **The login screen talks to the API through login-flow endpoints, keyed by
  an opaque flow id (breaking for custom login screens).** The authorization
  server now sends the browser to the API's `GET /login`, which hands the login
  screen `/login?flow=<id>`; the screen never sees `login_challenge`. The steps
  of a flow are:
  - `POST /api/v1/login-flows/{flow}/password` — `{email, password, remember}`
  - `POST /api/v1/login-flows/{flow}/mfa` and `/mfa/recovery` —
    `{mfa_challenge, code}`; the `mfa_challenge` from the password step is
    required and only completes the flow it was issued for
  - `GET /api/v1/login-flows/{flow}/social/{provider}` — a page navigation that
    continues to the provider

  Each answers with `next`: `redirect` (with `redirect_to`) or `mfa` (with
  `mfa_challenge`). `POST /authenticate`, `POST /mfa/verify`,
  `POST /mfa/recovery` and `/auth/{provider}/login` are removed.
  **Migration:** point Hydra's `URLS_LOGIN` at `<API>/login` (the deploy
  scripts derive all four `URLS_*` from `API_URL` and `AUTH_UI_URL`; the
  `LOGIN_URL`, `CONSENT_URL` and `ERROR_URL` keys are gone).

- **Consent and logout screens use flow endpoints too (breaking for custom
  screens).** Hydra's `URLS_CONSENT` and `URLS_LOGOUT` now point at the API's
  `GET /consent` and `GET /logout`, which open `/consent?flow=<id>` and
  `/logout?flow=<id>` on the login UI. The screens call
  `GET /api/v1/consent-flows/{flow}` (`next`: `form` or `redirect`),
  `POST /api/v1/consent-flows/{flow}/accept` (`{grant_scope, remember,
  remember_for}`), `POST /api/v1/consent-flows/{flow}/reject` and
  `POST /api/v1/logout-flows/{flow}`; each answers `next: redirect` with
  `redirect_to`. `GET|POST /consent`, `POST /consent/accept` and
  `POST /consent/reject` as JSON endpoints are removed. **Migration:** point
  `URLS_CONSENT` at `<API>/consent` and `URLS_LOGOUT` at `<API>/logout`.

- **`@authway/client` and `@authway/react` resolve every endpoint through
  OpenID Connect discovery (breaking).** `domain` is the URL of your Authway
  deployment: the client reads the OIDC issuer from its
  `/.well-known/authway-config` (a deployment without that document is its own
  issuer) and takes the authorize, token and end-session endpoints from the
  issuer's `/.well-known/openid-configuration`, checking that the published
  `issuer` matches. Paths are no longer hard-coded and ports are no longer
  rewritten (`:8080`/`:8081` → `:4444`), so the SDK works with any
  OIDC-compliant Authway deployment. Discovery failures surface as
  `ConfigurationError`. Migration: point `domain` at the Authway API (the
  former separate login backend URL is gone); replace `oauthServerUrl` with
  the new `issuer` option if you set it; drop `authwayUrl`; `logout()` now
  returns a promise.

- **The central API now serves the whole login backend.** It completes Hydra
  logout requests at `GET /logout` (the client's logout-redirect policy is
  enforced, then every session of the user is revoked so earlier tokens stop
  working) and publishes the SDK bootstrap document at
  `/.well-known/authway-config`. Social sign-in state for all four providers
  now lives in Redis and is consumed exactly once, so a sign-in survives the
  provider callback landing on a different replica and a replayed callback is
  refused.
- **The login screens talk to one backend.** `VITE_AUTH_BACKEND_URL` is gone;
  every call goes to `VITE_API_URL`. Signing in with GitHub, Microsoft or
  Apple, the MFA step and the magic-link landing page now reach routes that
  exist — through the separate backend they returned 404.
- **`GET /api/v1/login-flows/{flow}` tells the sign-in screen what to do with
  a login flow.** It answers `{"next":"redirect","redirect_to":…}` when no
  form is needed (an existing session in the client's tenant, accepted as
  single sign-on, or a stale session that was cleared) and otherwise
  `{"next":"form","flow":…,"client":{…}}` with the sign-in methods the client
  allows. The login screen used to read this from `GET /auth/google/login`,
  which on the single backend starts a Google sign-in instead, so the screen
  could not load. The unused `GET`/`POST /login` handler on the API, which
  answered the same question without the client's sign-in methods, is
  removed. An unregistered client is now a `400` with
  `code: client_not_registered` instead of a `500`. The API also accepts
  request lines and headers up to 16 KB (was 4 KB), since flow ids travel in
  URLs.

- **Outbound email now sends through Sendway instead of a bespoke Azure Functions
  gateway.** Production email (verification, password reset, invitation, magic
  link) moves to [Sendway](https://github.com/iyulab/Sendway), iyulab's own
  notification-service deployment; the local SMTP fallback used in development is
  unchanged. Sendway shipped HTML body support shortly after this migration, and
  every email sent through this path now carries the same styled HTML alternative
  (with the plain-text version kept as the fallback part) it did before the move.

- **Relicensed from MIT to Apache License 2.0.** Applies to the whole repo
  going forward, including the published `@authway/client` and
  `@authway/react` npm packages — versions already published under MIT are
  unaffected.

### Security

- **Cleared an esbuild CVE reachable through the frontend build/test toolchain** (admin console,
  auth UI) — flagged via vite (<=6.4.2) and, transitively, vitest / `@vitest/coverage-v8` /
  `@vitest/ui`. Both apps move to vite 7 and vitest 4, which already clear the vulnerable range;
  the newest major (vite 8) replaces the underlying bundler entirely and was judged out of scope
  for a vulnerability fix.

- **Upgraded react-router past two moderate CVEs in both frontend apps** (admin console, auth
  UI) — an open-redirect bypass in `<Link>`/`useNavigate` and an arbitrary-constructor-injection
  path in SSR hydration error deserialization. Neither has a fix on the 6.x line; the first
  patched release is 7.18.0. Migrated both apps to the unified `react-router` package (v7
  deprecates the separate `-dom` package) — a straight import-path swap, since both apps use only
  the classic declarative `<Routes>`/`<Route>` API with no loader/data-router surface.

- **Login rate limiting was wired up but never actually counted anything.**
  The middleware that blocks an IP after repeated failed logins existed and
  was attached to the route, but nothing in the login, MFA-verify, or
  MFA-recovery handlers ever called its increment-on-failure or
  reset-on-success hooks — the counter never moved, so the block never
  triggered, on any of those three endpoints. It now does. Fixed alongside
  it: the IP the limiter keyed on was the leftmost address in
  `X-Forwarded-For`, which a client fully controls by prepending an
  arbitrary value to that header — every request could claim a fresh IP and
  bypass the limit entirely. Behind this deployment's edge proxy, only the
  rightmost entry in that header is proxy-appended and trustworthy, so the
  limiter now keys on that instead.

- **A server restart, or a request landing on a different replica, could
  silently break an in-progress login.** OAuth state (used to validate the
  provider callback) and password-verified-but-MFA-pending sessions were
  both held in a single instance's memory, but both services run multiple
  replicas behind a load balancer — a state created on one replica was
  invisible to another, so a callback or an MFA verification could hit a
  process that had never heard of it and fail with no clear cause. Both now
  live in the shared Redis instance the services already depend on, with the
  same expiry behavior as before.

- **Internal database and upstream-service error text could reach an API
  caller verbatim.** A raw driver or ORM error can contain schema, column,
  or query detail that has no business leaving the service boundary — several
  handlers returned `err.Error()` directly wherever an internal service call
  failed. Errors a service has explicitly reviewed as safe (a validation
  failure, a "not found", a business-rule rejection) still surface their own
  text; everything else now gets a fixed, generic message instead, on a
  fail-closed basis — a new, unreviewed error path defaults to the generic
  message rather than to leaking.

- **Login, email verification resend, and password reset now all authenticate
  against the right tenant, not just the right email.** The schema has
  always allowed the same email address to exist in more than one tenant (a
  composite unique index on `tenant_id, email`, not `email` alone), but all
  three endpoints' user lookups ignored tenant entirely and matched on email
  with no defined ordering — if the same address existed in two tenants,
  which one an attempt actually checked was undefined. Login resolves the
  requesting OAuth client's tenant first (the same lookup a sibling handler
  already did for its own SSO check) and scopes the user lookup to it. The
  other two endpoints had no tenant identifier anywhere in their request, so
  fixing them needed a small API contract change: both now accept an
  optional `client_id`, used the same way, that a caller supplies when it
  has one (the login screen now links to both with it attached) and that
  falls back to the previous unscoped lookup when omitted, so a caller with
  no OAuth context in flight — a bookmarked link, for instance — keeps
  working exactly as before.

- **TOTP-based MFA now actually protects login — it did not, in two
  independent ways.** First, every management endpoint for setting up,
  verifying, or checking MFA status (`/api/v1/users/mfa/*`) panicked into a
  500 on every call: the handlers read the authenticated user ID out of
  request context as a string, but the JWT middleware had already switched
  to storing it as a typed UUID in an earlier hardening pass, and the two
  never got reconciled. There was no way to turn MFA on through the API at
  all. Second, even a user enabled directly in the database was never
  challenged for a code — the login handler verified the password and
  accepted the session with Hydra without ever calling the (fully
  implemented, fully untested-in-production) TOTP verification. Password
  alone was sufficient for every account, MFA enabled or not. Both are fixed
  together, since fixing only one leaves the other half still fully bypassed:
  the management handlers now read the UUID directly, and a TOTP-enabled
  account's login now stops after the password check, hands the client a
  short-lived challenge instead of a session, and only accepts the login once
  a correct code (or recovery code) comes back — capped at five attempts
  before the challenge is discarded. Verified against a real Hydra instance,
  not just unit tests: a TOTP-enabled test account's login now visibly stalls
  at the password step, a wrong code is rejected without touching Hydra, and
  the correct code completes the same OAuth flow a non-MFA login would.

- **Updated axios in both frontend apps (admin console, auth UI) past a run
  of known vulnerabilities** — SSRF via proxy handling, several prototype-
  pollution paths that could allow response tampering or credential theft,
  and a couple of denial-of-service issues, the most recent fixed only in
  1.18.0. Both apps had drifted onto different, both-vulnerable versions;
  both now run 1.19.0. Neither app sends attacker-controlled input into
  axios configuration, so exploitability here was limited, but there was no
  reason to leave the exposure in place once found.

- **Bound parameters no longer reach the logs.** The GORM logger was pinned to
  `Info` in every environment, which prints each statement with its values
  inlined. Live secrets went to the container console that way — an invitation
  token (which grants account creation) and a magic-link token (which is a login
  factor on its own) were both read out of staging logs. Outside development the
  logger now runs at `Warn` with `ParameterizedQueries`, because the level alone
  is not enough: GORM still prints full SQL for slow queries and for errors, so
  redaction is what actually closes it. Development keeps the values, since
  that is the whole point of them there.

- **Magic-link tokens are hashed at rest** (migration 019). The 010/013/014 pass
  hashed admin sessions, password resets and email verifications but missed
  `magic_link_tokens.token` — the one table where a plain read of the column is
  a working login for any pending link. Stored as a SHA-256 digest now, via the
  shared `pkg/tokenhash`. Existing links are invalidated by the migration; they
  live fifteen minutes, so the cost is one retry.

- **Social sign-in no longer creates accounts for uninvited people.** Google,
  GitHub, Microsoft and Apple all provisioned a user on first sign-in, so
  anyone holding an account with one of those providers could join a tenant
  nobody had invited them to — the last path that ignored invitation-only
  onboarding. First-time sign-in now requires a pending invitation for that
  address in that tenant, and the check fails closed on a lookup error or a
  missing gate. Signing in to an account that already exists never consults it,
  so current members are unaffected. Verified against production before the
  change: all nine accounts are password accounts, none is linked to any
  provider, and no account has been created in the last thirty days — so no
  live onboarding path depended on this.

- **Staging now gets the same fail-closed configuration checks as production.**
  Every safety check that rejects a weak admin password, a missing admin/TOTP
  key, or a frontend URL pointing at the container itself was gated on the
  literal environment name `production` — any other deployed environment,
  staging included, silently took the relaxed local-development path instead:
  missing keys were auto-generated on the fly rather than failing to boot. The
  gate is now "development or not", so any real deployment gets the strict
  checks. Verified against the current values a staging deploy actually
  injects, so this does not change staging's boot behavior today — it closes
  the gap for the next time one of those values is accidentally left unset.

- **Logout redirect wildcard matching now checks the actual host.** With
  wildcard post-logout redirects enabled for a client, the match ran against
  the raw request URI as a string, so a `*.example.com` whitelist entry was
  satisfied by any URI whose query string or fragment happened to end in that
  suffix — the host itself was never parsed out and checked. A URI like
  `https://attacker.example/?x=y.example.com` passed the same whitelist entry
  a real `https://app.example.com` request would. Matching now parses the URI
  and compares against its host. The feature defaults off, so only clients
  that had explicitly opted into wildcard redirects were exposed.

- **Logging out no longer leaves previously issued tokens usable.** Accepting
  a standard OIDC RP-initiated logout request only ends the browser's Hydra
  login session — by itself it does not invalidate any access or refresh
  token issued before that point, so a token captured earlier (or held open
  in another tab) kept working past the point a user believed they had
  logged out everywhere, despite that being exactly what this project's
  "Single Logout" feature advertises. The logout handler that real traffic
  actually reaches now also revokes every one of that session's login and
  consent grants across all clients right after Hydra accepts the request,
  matching the scope the feature name promises. This is best-effort — a
  revocation failure is logged but does not block the redirect the user is
  waiting on — since the browser-facing contract here is "end the session
  and send the user back", not revocation for its own sake; an existing,
  separately authenticated logout endpoint whose whole purpose is revocation
  already fails hard if Hydra can't be reached.

- **Invitation tokens are hashed at rest**, closing the last table in the
  010/013/014/019 series — a plain read of the column was usable to create an
  account in whichever tenant the invitation targeted. Unlike those four,
  invitation rows carry lasting audit value past the live-token window (who
  was invited, who accepted, when), so existing rows are not invalidated:
  existing plaintext is hashed in place on the next boot, via the same
  shared `pkg/tokenhash` digest the other four use, so an invitation already
  in someone's inbox keeps working across the upgrade.

- **Webhook delivery attempts were never actually recorded.** The delivery
  log table was missing two columns the application writes on every attempt
  (whether it succeeded, and the error if not), so every insert into that
  log failed — silently, since the write path did not check the error. The
  webhooks themselves still reached their target URL correctly; only the
  audit trail of past attempts was affected. Columns added via migration;
  newly regression-tested (delivery success, failure, and signature
  verification, plus a schema-contract check that would have caught this
  before it shipped).

- **MFA recovery codes could never actually be redeemed.** A recovery code is
  generated and shown to the user in a dashed, grouped format, but stored
  hashed in that same dashed form; verifying a submitted code first strips
  the dashes before hashing it, so the two hashes never matched regardless of
  what the user typed — every account that ever fell back to a recovery code
  after losing its authenticator was rejected. Newly regression-tested
  end to end (issue, verify, single-use consumption, regeneration); generation
  now hashes the same normalized form verification already used.

### Fixed

- **Revoking a scoped service credential did not check which tenant it
  belonged to.** `DELETE .../service-clients/:id` parsed the tenant ID from
  the URL but never checked it against the credential being revoked, so an
  admin credential could revoke a different tenant's service credential
  without error, and the audit trail recorded the caller's tenant rather
  than the credential's actual owner. Revocation is now scoped to the URL's
  tenant — a mismatched tenant is reported as not-found.

- **Deleting a tenant did not check for active scoped service credentials.**
  Tenant deletion already refused to proceed while the tenant still had
  active users or OAuth clients; a scoped service credential could reach the
  same state (tenant soft-deleted, credential still working) because it
  wasn't covered by the same check. Deletion is now blocked while any of the
  tenant's service credentials remain unrevoked, matching the existing
  users/clients guards.

- **`@authway/react` dropped OAuth error redirects on the floor.** The
  provider's callback handler only ran when the return URL carried a
  `code=` parameter, but a spec-compliant OAuth error response (e.g.
  `error=access_denied` — the redirect an invitation-only deployment sends
  an uninvited account) carries no `code` at all. Those redirects fell
  straight through to "not authenticated", leaving `AuthContextValue.error`
  `null` with no way for a consuming app to tell a rejected login from one
  that simply hadn't happened yet. The handler now also runs when the URL
  carries an `error` parameter, matching the parsing the popup callback
  path already did.

- **The admin console could not register the standard public-client
  configuration.** The API requires an origin allow-list (`allowed_origins`)
  for a public client using the authorization_code grant, so it can tell a
  browser's cross-origin token request apart from a forged one — but the
  console's client form had no field for it anywhere, on either create or
  edit. Since a public client with authorization_code is the default,
  recommended shape for a browser-based application (and the form's own
  defaults point there), the form could reject its own default configuration
  with no way to fix it. An "Allowed Origins" field now exists, required
  exactly when the API requires it, validated inline before submit instead
  of failing only after the request reaches the server.

- **Creating a client in the admin console silently ignored its
  authentication-provider settings.** The form collects which providers are
  enabled and whether email signup/login are allowed, and editing an
  existing client already sent them — but the create request never included
  them, so a new client always got the server's defaults regardless of what
  was chosen in the form. Create now sends the same fields update already
  did.

- **The admin console's settings page showed a fabricated admin profile.**
  A name, email, role, and join date were hardcoded in the frontend and
  rendered as if they came from the signed-in session — there is no
  individual admin identity behind them (admin access is a single shared
  credential), so the fields could not have been real. The card now shows
  what the session actually is: authentication status and the running
  server version, both read from the API.

- **Proxy requests to Hydra and the Central API could hang indefinitely.**
  Several of the auth backend's own HTTP clients (login, consent, claims,
  profile) were constructed with no timeout, so a slow or unresponsive
  upstream would tie up the handling goroutine and connection with it. They
  now share the same 30-second timeout the service-layer clients already
  used.

### Removed

- **`POST /api/v1/auth/magic-link/send`, `POST /api/v1/auth/magic-link/verify`
  and `GET /api/v1/auth/magic-link/status` (breaking).** The send endpoint was
  public and took the tenant and the return address from the caller, and
  verifying a link answered with user details but no credential an
  application could trust — so nothing could safely sign a user in with it.
  **Migration:** sign users in through the authorization-code flow and enable
  `magic_link` on the client; the login screen offers the link.

- **Client settings `logout_redirect_policy`, `default_logout_uri` and
  `allow_wildcard_logout` (breaking for the client API).** None of them could
  take effect: the authorization server checks `post_logout_redirect_uri`
  against the client's registered `post_logout_redirect_uris` (exact match)
  before a logout starts and alone decides where the browser goes afterwards,
  so a policy could only refuse what was already allowed — which the default
  `strict` one did, for every logout started from the logout screen. They are
  gone from the client API and the admin console; requests that still send them
  are accepted and the fields ignored. **Migration:** register every post-logout
  address in `post_logout_redirect_uris`, one entry per address (wildcards were
  never honoured by the authorization server). The database columns stay until a
  later release drops them.

- **SDK methods that had no working backend.** `loginWithPassword` posted to an
  endpoint the API does not have, and `linkAccount`, `unlinkAccount` and
  `getLinkedAccounts` targeted an account-linking feature that does not exist
  — `linkAccount` also put the user's access token in a URL. Removed from
  `@authway/client` and `@authway/react`, with the `PasswordCredentials`,
  `Identity` and `LinkAccountOptions` types.

- **The separate login backend (`apps/branding/auth-api`).** Everything it did
  is served by the central API; its Dockerfile, CI job and Dependabot entry
  went with it. The MFA setup screen in the login UI was removed too: nothing
  linked to it and no backend route matched what it called.

- **Internal service-to-service endpoints.** `POST /internal/auth/google`,
  `GET /api/v1/clients/by-client-id/:client_id` and the
  `AUTHWAY_ADMIN_INTERNAL_API_KEY` setting existed only for a separate login
  backend that called back into the central API; nothing else used them.
  `GET /auth/google/url` is gone as well — it issued a state value that was
  never stored, so a sign-in started from it could not complete.

- **The central API's own `GET /logout` route is gone.** It duplicated the
  branding auth service's OIDC logout flow, which is the endpoint every
  client actually discovers (via `end_session_endpoint`) and uses — a
  four-month audit-log history across both the production and staging
  databases shows zero completed logouts through this route in either
  environment. The Hydra client methods it alone called
  (`GetLogoutRequest`/`AcceptLogoutRequest`) are removed with it. The
  Bearer-token-authenticated `POST /api/v1/logout` (direct session
  revocation) is unrelated and unaffected.

- **Unused JWT secret configuration is gone.** `jwt.access_token_secret` and
  `jwt.refresh_token_secret` were never read anywhere outside their own
  validation check — token signing has always been Hydra's job — so the check
  guarded a value nothing used, while defaulting to a hardcoded placeholder.
  The admin session store's own hand-rolled SHA-256 hashing and token
  generation are also gone in favor of the shared `pkg/tokenhash`; the digest
  format is unchanged, so existing sessions are unaffected.

- **Account linking (`pkg/accountlink`) is gone.** It mapped to a
  `linked_accounts` table that no migration has ever created, and its routes
  were registered regardless, so `/account/linked` and `/account/providers`
  failed at runtime. Nothing ever called the code that would have written a
  link row either — social sign-in records the provider on the user itself
  (`users.google_id`, `github_id`, …), which is the de-facto link record.
  Reviving the feature would have meant maintaining a second answer to "which
  providers is this account attached to", so the dead half is removed instead.
  The schema contract test now checks that every model maps to a table that
  exists, which is what surfaced this.

- **Magic links no longer let anyone register themselves.** Onboarding has been
  invitation-only since 0.4.0, but the policy lived in a comment: the public,
  unauthenticated `POST /api/v1/auth/magic-link/send` provisioned a user for any
  address on verify — and the tenant came from the request, so an attacker who
  knew a tenant id could plant an account in someone else's organisation.
  Provisioning now requires a pending invitation for that exact
  (tenant, address); because invitations are keyed on both, the arbitrary-tenant
  hole closes with it. Eligibility is re-checked at verify, so revoking an
  invitation invalidates links already sent, and the gate fails closed if it is
  ever left unwired. The response to an uninvited address is deliberately
  identical to the invited one — differing replies would turn the endpoint into
  a membership oracle. Social login still auto-provisions and is tracked
  separately.

- **Checking a magic link no longer spends it.** `GET /auth/magic-link/status`
  called the verification path, so it marked the token used and created the
  user — an email scanner that prefetches links consumed them before the
  recipient clicked. Status is now a genuine read. Redemption is also a single
  conditional update rather than read-then-write, so one link cannot be redeemed
  twice concurrently, and the `GET` twin of `/verify` is gone: consuming a token
  is a state change and does not belong in a URL that proxies, prefetchers and
  `Referer` headers pass around.

### Fixed

- **Accepting an invitation from its email link now works.** Once the links
  pointed at the auth UI, the accept page reported that valid, unexpired
  invitations did not exist. The page validates through
  `GET /api/v1/invitations/token/:token`, and Fiber returns path params exactly
  as they appear in the URL — it does not percent-decode them. Tokens were
  padded base64, so every one ended in `=`, which a browser sends as `%3D`; the
  handler compared that literal against the stored value and found nothing.
  The handler decodes its path param now, so invitations already in flight work
  without being reissued, and new tokens come from `pkg/tokenhash` (unpadded
  base64url), so nothing in them needs escaping in the first place.

  This predates the link fix rather than following from it. The page reads the
  token with `searchParams` and re-encodes it with `encodeURIComponent`, so the
  request was byte-identical whether or not the emailed URL escaped anything.
  Accepting an invitation through its email link had never worked. Earlier
  verification went through `POST /invitations/accept`, which carries the token
  in a JSON body and so never crosses a path segment.

- **Emailed links now point at the auth UI instead of the API.** Invitation
  accept, magic link, email verification and password reset URLs were all built
  from `app.base_url`, which is this API's own address — the value the discovery
  document advertises as `api_server`, and the value the deploy script hardwires
  to `API_URL`. Every one of those links returned 404, in every environment, and
  no configuration could fix it because no frontend URL setting existed. Under
  invitation-only onboarding that left no way for a person to get an account at
  all; only a consumer able to call `POST /api/v1/invitations/accept` directly
  could get through. There is now a separate `app.frontend_url`
  (`AUTHWAY_APP_FRONTEND_URL`), and startup fails if it is missing, equal to
  `base_url`, or a loopback address in production — the last case because Viper
  ignores an empty environment variable and silently falls back to the localhost
  default.

- **A fresh instance can be given its first user.** Onboarding is
  invitation-only and the sole admin-side surface for creating a user is
  `POST /api/v1/invitations` — but that endpoint required an existing user as
  the inviter. Called with the admin API key it attributed the invitation to a
  hard-coded UUID that no `users` row ever had, so it failed with
  `inviter not found` on any instance or tenant that had no users yet: creating
  a user needed an invitation, and an invitation needed a user.

  `invitations.inviter_id` is now nullable and expresses what was already true —
  the inviter may be the system rather than a person (migration 016). The
  hard-coded UUID is gone. Deleting a user no longer destroys the invitations
  they sent, either: the foreign key was `ON DELETE CASCADE` and is now
  `SET NULL`, so the history survives and only the attribution drops.

- **Invitations could never be created at all.** Behind the inviter check sat a
  second wall: the model declared `tenant_name`, `inviter_name` and
  `accepted_by` columns that no migration creates, so every insert failed on the
  column name. Those two names are copies of data that lives on `tenants` and
  `users`, so they are now derived at read time instead of stored, and
  `accepted_by` maps to the column that actually exists. Verified end to end
  against a real database: a tenant with zero users now goes invitation → accept
  → first user.

- **Impersonation was unusable with the admin API key.** The same defect in a
  second place — `impersonation_sessions.admin_id` was `NOT NULL REFERENCES
  users(id)` while the handler supplied the same phantom UUID. It is nullable
  now (migration 017), with `admin_email` recording `system` so the audit trail
  still names an actor.

- **Webhooks could not be created.** `webhooks.events` is a Postgres `text[]`,
  but the model typed it as a plain `[]string`, which the driver cannot encode —
  every `POST /api/v1/webhooks` failed with `malformed array literal`.

- **Emailed magic links pointed at a page that does not exist.** The link was
  built against `/auth/magic-link/verify` on the auth UI, whose route is
  `/magic-link`.

### Added

- **Deploys check that emailed links are reachable.** `publish-api.core.ps1`
  reads `auth_ui` back from `/api/v1/config` to confirm the running binary got
  the URL that was meant for it, then requests all four link paths and requires
  200. No mail is sent, so it leaves no test accounts or bounces behind.

- **`pkg/maillink`** holds the mail link paths in one place, and a contract test
  checks each one against the routes the auth UI actually declares. The deploy
  check cannot do this: a single-page app served with a 200-rewrite answers
  *every* path with the same shell, so a link to a route that does not exist
  still returns 200. That is not hypothetical — magic-link mail once pointed at
  `/auth/magic-link/verify`, a route only the API has.

- **A schema contract test** (`internal/database/schema_contract_test.go`) writes
  one row per feature model against the real migrated schema. Every defect above
  is the same kind — a Go model and its SQL table drifting apart — and the
  existing service tests are structurally blind to it, because they build their
  schema with AutoMigrate *from the same struct*. The new test found the webhook
  bug and the fact that `pkg/accountlink` maps to a table no migration creates
  while its routes are registered regardless (tracked as an open decision).

- **Admin console reloaded forever once the session expired.** `/dashboard`
  bounced between itself and `/login` in an endless full-page refresh that only
  clearing browser storage by hand could escape. "Signed in" was stored in three
  places — a `localStorage` token for axios, and a persisted `token` plus a
  persisted `isAuthenticated` boolean in the store — and they drifted apart: the
  401 handler cleared the standalone token while the app still believed it was
  signed in, so `/login` redirected back to `/dashboard`, whose first request
  401'd again. The stored expiry was never checked, so a token months past
  expiry kept the loop alive.

  The store is now the token's only home, and authentication is derived from
  token *and* expiry rather than stored as its own flag. Rehydration reads back
  only those two fields, so a stale `isAuthenticated: true` written by an older
  build cannot come back — which is what lets an already-stuck browser heal by
  simply loading the new build. Verified by replaying the exact poisoned storage
  observed in production: it now lands on the login page and stays there.

- **A blank database can be provisioned again.** `schema_migrations` carried a
  bookkeeping row at version `000` — the same version as the initial schema
  file — so the migrator considered the initial schema applied on every
  database and never ran it. On an empty database migration `001` failed with
  `relation "users" does not exist`, making disaster recovery, a new
  environment, and a new contributor's local setup all depend on an undocumented
  manual `psql` step. The sentinel is gone; `version` now belongs to migration
  files alone.

  The initial schema was also a script whose first act was
  `DROP TABLE ... CASCADE` — the collision skipping it is the only reason no
  deployment was ever wiped. It is replaced by `000_initial_schema.sql`, which
  creates without dropping and is guarded so it does nothing at all when a
  schema already exists. The destructive script survives as an explicitly
  invoked development reset at `scripts/bootstrap/dev-clean-slate.sql`.

  Verified against a live Postgres in both directions: a blank database
  provisions end to end, and re-applying the initial schema to a populated,
  fully-migrated database with data in it leaves schema and rows untouched.
  Both are now regression tests. Existing deployments skip `000` regardless —
  confirmed by query on staging and prod.

- **Migrations 004 and 005 broke the all-or-nothing guarantee.** `RunMigrations`
  wraps the whole run in one transaction; these two opened their own `BEGIN` and
  `COMMIT`, and the inner COMMIT committed the outer transaction, so a later
  failure could no longer roll the run back. The migration guide advised this,
  and now says the opposite.

- **Postgres-gated tests were silently skipped in CI.** The migration and
  client-persistence guards need constraints SQLite cannot express
  (`text[] NOT NULL`, CHECK constraints) — the blind spot a NOT NULL violation
  already escaped through. CI now runs a Postgres service, and a follow-up step
  fails the build if any of those tests stops actually running.

- **Nothing in `docker-compose` could run the application.** Three compose files
  disagreed about how to start Authway locally and every one of them was broken:
  the UI services built from `packages/web/*`, renamed to `apps/*` long ago; the
  dev API image copied a `src/` tree that no longer exists; the "production"
  stack had no Hydra service at all, so it could not have served OAuth even if
  it had built; and the root file overrode a production image with `air`, which
  that image does not contain. What did work — and what `start-dev.ps1` has
  always used — is the backing services with the apps run natively.

  There is now one `docker-compose.yml`, providing Postgres, Redis, MailHog and
  Hydra and nothing else; the rest are gone. Hydra shares the application
  database and is configured purely through environment variables, matching how
  every deployment already runs it. Verified end to end: the stack comes up,
  both Hydra health endpoints return 200, and the API applies all 16 migrations
  onto the shared database and serves.

- **The README's Quick Start could not be followed.** It told you to copy a
  `.env.example` that did not exist, and to start the Central API with
  `go run cmd/main.go`, which does not compile — that command excludes
  `services.go` from the same package. It now says `go run ./cmd/`, and each Go
  service ships an accurate `.env.example` next to itself. The Central API's
  probe for a repo-root `.env` is also gone: it looked two directories up from
  `apps/central/api`, which is `apps/`, so it could never have found one.

### Documentation

- **Consolidated three competing documentation entry points into one.** The
  README, a root documentation index, and `docs/README.md` each claimed to be
  the place to start, and the root index had drifted furthest — the vast
  majority of the paths it listed no longer existed. Removed the root index;
  `docs/README.md` is now the single hub, linked from the README. Its feature
  list and "what's new" now reflect what actually shipped (invitation-only
  onboarding, magic links, MFA, admin impersonation, audit logging,
  webhooks) instead of a snapshot from several releases back.
- Replaced the static project-version badge with a pointer to the
  changelog: the apps and packages in this repo version independently, so a
  single hardcoded number was never accurate for long.
- Fixed several links pointing at guides that had moved to an archive
  directory or never existed under the referenced name, including the setup
  guide's quick-start section (which had also drifted from the README's and
  referenced a Hydra dev-mode flag this project doesn't use in any shared
  environment) and a feature doc that incorrectly said wildcard logout
  redirects were unsupported.
- Added `CONTRIBUTING.md` — it was referenced from the README but did not
  exist.
- **Clarified who actually enforces a client's logout redirect policy.**
  A client's `logout_redirect_policy`, `default_logout_uri`, and
  `allow_wildcard_logout` are stored and returned by this API, but this API
  never validated anything with them — only the separate login/logout
  service that reads its response does. The admin console's field help
  text, the API's own field comments, and the logout policy guide all now
  say so explicitly; the fields themselves are unchanged.

### Removed

- Four unused deploy scripts that converted a long-gone `schema_migrations`
  layout (`init-migration-system.ps1`, `migrate-tracking-table.ps1`,
  `upgrade-tracking-table.ps1`, `force-upgrade-tracking.ps1`). Nothing called
  them, and each reinserted the version-`000` sentinel — three also claimed
  version `001`, which a real migration owns.
- The two Vite apps as `docker-compose` services. They built from
  `packages/web/*`, renamed long ago, so `docker compose up` failed on a missing
  build context. Compose now provides the backing services only; run the UIs
  with `npm run dev`, where Vite HMR works properly anyway.
- Self-hosting the full stack with Docker Compose, which never worked in this
  repository layout: `docker-compose.dev.yml`, `docker-compose.prod.yml`,
  `docker-compose.proxy.yml`, `Dockerfile.dev`, the UI Dockerfiles (both UIs
  deploy as static bundles, not containers), `.air.toml`, the Traefik and Hydra
  config files nothing mounted any more, and `DOCKER-GUIDE.md`, whose opening
  one-line command failed immediately. Real deployments run on Azure Container
  Apps and Cloudflare Pages; see `scripts/deploy/`.

## [0.4.0] - 2026-07-20

> Minor because `access_token_strategy` is a new backward-compatible API
> field; everything else is a fix or docs.
>
> Verified on staging (see `scripts/deploy/POST-DEPLOY-VERIFY.md`): the client
> validation rules, migration 015, per-client JWT issuance including offline
> validation against the published JWKS, un-pinning, and the Hydra env hand-off
> all behave as described. No existing client's token format changes — the
> migration opts in nobody.

### Added

- **Per-client access token format** (`access_token_strategy`: `jwt` | `opaque`,
  migration `015`). Maps to Hydra's per-client field of the same name, which
  overrides the deployment-wide `strategies.access_token`. This is what lets a
  resource server validate Authway-issued tokens offline through standard OIDC
  discovery / JWKS. NULL (the default, and the state of every existing client)
  inherits the deployment-wide strategy — the migration opts in nobody, because
  which clients should carry non-revocable tokens is an operational decision.
  Exposed through the create/update API, the client response, and the Admin
  Console ("Access Token Format"), with the revocation trade-off stated at the
  point of choice.
- **`HYDRA_ALLOWED_TOP_LEVEL_CLAIMS` deployment setting**. Hydra nests custom
  session claims under `ext`; names listed here are mirrored to the token's top
  level for resource servers that read claims by their bare name. The mechanism
  lives in Authway, the names live in deployment config — claim vocabulary
  belongs to the consuming service, not to the issuer.
- **CI coverage for the two Vite apps** (`apps/central/admin`,
  `apps/branding/auth-ui`). Both sit outside the pnpm workspace and had never
  been built or tested by CI — auth-ui's 39 tests only ever ran on a developer
  machine. No artifacts are uploaded; CI verifies, the release pipeline publishes.
- **`ClientForm` regression tests** (admin console, 7 tests) covering the
  conditional `redirect_uris` rule and the three-state access-token-format field.
- **`scripts/deploy/POST-DEPLOY-VERIFY.md`** — checklist of claims that cannot be
  verified locally, with the command and expected output for each.

### Fixed

- **`redirect_uris` is no longer required for grants that never redirect.** It is
  now mandatory only for `authorization_code` / `implicit` (RFC 6749 §3.1.2).
  Machine-to-machine clients previously had to invent a placeholder URI, which
  then propagated into `post_logout_redirect_uris` / `default_logout_uri` and
  became permanent configuration pollution. The Admin Console mirrors the rule.
- **Partial confidential-client credentials now return 400, not 500.** Supplying
  `client_id` without `client_secret` (or vice versa) is a caller mistake; it now
  returns a structured `ConfigError` (`confidential_client_partial_credentials`)
  naming the missing field, like every other client-config violation. The masked
  secret is no longer echoed in the error message.
- **Hydra client payloads send `[]` rather than `null`** for a client with no
  redirect URIs.
- **Creating a machine-to-machine client still failed with 500 after the rule
  change above.** Dropping the validation requirement was not enough:
  `clients.redirect_uris` is `text[] NOT NULL`, and GORM writes an explicit NULL
  for a nil slice instead of omitting the column, so the column's `DEFAULT '{}'`
  never applied and every redirect-free create hit a not-null violation — the
  exact scenario the change was meant to enable. The model now stores an empty
  array, on both the create and the soft-delete-restore path. The SQLite test
  harness cannot express that constraint, so the guard lives in the new
  Postgres-gated `pkg/client/service_postgres_test.go`.
- **Clearing a client's pinned access token format now works.** A
  `validate:"omitempty,oneof=…"` tag on a `*string` does not short-circuit for a
  non-nil pointer to `""` — the validator dereferences it and `oneof` rejects the
  empty value, so a client pinned to `jwt` could never be returned to inheriting
  the deployment default. Validation moved out of the struct tag into
  `validateAccessTokenStrategy`, which returns the same structured 400 as every
  other client-config violation. Caught before deploy.
- **The deploy script's Hydra client sync never ran.** `deploy-all.core.ps1`
  POSTs to `/api/v1/clients/sync-hydra` without an `Authorization` header, so
  every deployment since admin routes moved behind `ADMIN_API_KEY` answered
  "No authorization token provided" and reported the step as a soft failure —
  and the fallback command it printed for the operator was unauthenticated too,
  so the suggested remedy failed the same way. Verified fixed against staging
  (`synced: 1, failed: 0`). Found by watching an actual deploy.
- **Deployment health checks failed containers that were merely cold.** A single
  10s attempt marked Hydra down immediately after an image swap, while discovery
  answered 200 in ~5.5s moments later. Now 3 attempts at 30s with a 10s pause —
  a false failure in a deploy checklist trains operators to ignore it.
- **`docs/BACKEND_INTEGRATION.md` documented a contract the deployment could not
  keep** — it described JWT validation via OIDC discovery while Authway shipped
  opaque tokens, so anyone following it hit a wall. It now states the opaque
  default, how to opt a client in, where custom claims actually land (`ext`), and
  the revocation trade-off.

### Removed

- `maskSecret()` and its test — the last production caller disappeared with the
  400 fix above.

---

## [0.3.2] - 2026-04-15

> **Note**: This entry was opened on 2026-04-15 for the audit wiring
> described below, then expanded on 2026-04-27 with the
> deployment-infrastructure changes recorded under "Operational"
> at the bottom. Both sets of changes ship together when prod is updated
> to `v0.3.2`. Date reflects original merge of the entry to follow the
> per-merge-date convention used by 0.3.0/0.3.1.

### Added

- **Audit log coverage for central-API auth flows (P4a/P4b)**. `audit_logs`
  action constants that were defined but never emitted are now wired into
  the request path:
  - `user.created` — `auth.Register` (self-registration), `internal_auth.AuthenticateGoogleUser`
    (JIT provision path, tagged `jit_provisioned=true`).
  - `user.login` — password `auth.Login`, all social callbacks (Google/GitHub/Microsoft/Apple),
    `internal_auth.AuthenticateGoogleUser` (returning user refresh). Provider and
    client_id are recorded in `Details`.
  - `user.login_failed` — recorded synchronously (`Log`, not `LogAsync`) so buffer
    overflow cannot swallow security events. Covers `auth.Login` (user_not_found /
    invalid_password), `auth.LoginEmbedded` (user_not_found / invalid_password /
    tenant_mismatch), and all four social callbacks when `HandleCallbackForClient`
    fails.
  - `user.logout` — both `auth.Logout` (direct API) and `auth.LogoutPage`
    (Hydra-initiated OIDC flow, tagged `flow=oidc`).
  - `user.password_reset` — `email.ResetPassword`.
  - `user.email_verified` — `email.VerifyEmail`.
  - `consent.granted` — `auth.Consent` (with `grant_scope`, `audience`, `client_id`).
  - `consent.revoked` — `auth.RejectConsent` (fetches subject via `GetConsentRequest`
    to preserve actor identity).
  - `webhook.created`/`updated`/`deleted` — `pkg/webhook/handler.go` admin write paths.
    Delete captures before-state snapshot (same pattern as user/tenant delete audits).

- **`LogAsync` non-blocking contract test** (`pkg/audit/service_async_test.go`).
  The login path is the highest-QPS audit producer; if `LogAsync` ever blocked
  when the buffer saturated, request threads would pin waiting on audit writes.
  `TestLogAsync_BufferOverflowNonBlocking` verifies the `default` drop branch
  is taken under buffer saturation with a 2-second watchdog.

### Changed

- `NewAuthHandler`, `NewEmailHandler`, `NewInternalAuthHandler`,
  `NewSocialHandler*`, `webhook.NewHandler` all accept `audit.Service` in
  their signatures.
- `apps/branding/auth-api/README.md` — explicit note that the branding layer
  does **not** record audit (central API is the single source of truth).
  Prevents double-recording during future refactors.

### Notes

- `user.password_changed` constant remains unemitted. The only current
  password-change path is `ResetPassword`, which records `user.password_reset`.
  A dedicated change-password API would emit this constant at that point.
- `user.locked`/`user.unlocked` constants remain unemitted; brute-force lockout
  is not yet implemented (separate feature request).
- `session.*` constants are not emitted — Hydra owns session lifecycle. Hydra
  session revocation is captured as `user.logout`.
- `token.*` constants are owned by Hydra; central API does not record them.

### Operational (2026-04-27)

- **`scripts/deploy/` is now git-tracked** (commit `3c83b66`). Previously the
  entire directory was `.gitignore`d, so every deploy machine drifted
  independently. New policy: `scripts/deploy/*/.env` is the only ignored
  pattern, so `prod/.env` and `staging/.env` stay local while the shared
  logic, target wrappers, and `.env.example` templates are versioned.
- **Hydra entrypoint args explicit on every deploy.**
  `publish-hydra.core.ps1` passes `--command "/bin/sh" --args "-c" "hydra serve all --dev"`
  on each `az containerapp update`. A staging deploy hit a regression where the
  Container App had `args=["serve all --dev"]` as a single token; forcing
  prod's working pattern on every deploy prevents the regression returning.
- **Migration 009** (`009_audit_logs_p4_columns.sql`, commit `cd8e35a`)
  aligns `audit_logs` with the GORM model used by the P4 wiring above:
  `actor_type`/`details`/`error_msg` columns added, `metadata → details`
  backfilled, `tenant_id`/`actor_id` FKs dropped (audit is append-only
  history; system events use `uuid.Nil` which violated the FKs).
- **Polish (commit `1e9699f`)**: gated 5x startup `Config Printf` statements
  behind `Environment != "production"`, removed the lingering "DEBUG Hydra
  Client" `Printf`, and marked `_shared/deploy-with-migration.ps1` as
  DEPRECATED (no callers across `scripts/deploy/` or `.github/`).

### Removed (pre-deploy cleanup)

- 4 dead helper files in `scripts/deploy/_shared/` that contained inline
  secrets: `hydra-admin-config.yaml`, `hydra-container-config.yaml`,
  `update-hydra-admin.ps1`, `test-oauth-client.ps1`. All confirmed never
  committed (git ledger empty for each path) — no rotation needed. The
  underlying `JWT_ACCESS_SECRET == Hydra SECRETS_SYSTEM` reuse pattern
  observed in the production environment file is tracked separately.

## [0.3.1] - 2026-04-14

### Security

- **Critical: JWT signatures are now verified**. The `JWTAuth` middleware
  protecting `/api/v1/profile/*`, `/api/v1/claims/*`, `/api/v1/users/mfa/*`,
  `/api/v1/account-link/*`, and `/api/v1/logout` previously decoded
  non-`ory_at_*` tokens locally without checking the signature, accepting any
  base64-encoded JWT-shaped payload as authentication. Forging a valid
  Authorization header for arbitrary `sub` (user_id) and `tenant_id` claims
  was trivial. All tokens — opaque and JWT — now go through Hydra's
  `/admin/oauth2/introspect` endpoint, which validates the signature, active
  state, and expiration. The local `extractClaimsFromToken` path was removed
  entirely.
- **Constant-time credential compare**. `AdminAuth`, `GetAdminConsoleAuth`,
  `InternalAPIAuth`, and `admin.Authenticate` (password) used plain `!=`
  comparisons that leak prefix-match length via timing. Replaced with
  `crypto/subtle.ConstantTimeCompare`.
- **`InternalAPIAuth` no longer logs the configured key**. The previous
  implementation logged `expected_key` and the configured `apiKey` length on
  every failed attempt, turning the audit log into a credential-disclosure
  surface for anyone with log access.
- **`InternalAPIAuth` is fail-closed**. Empty configured key now returns 503
  (matching the `AdminAuth`/`GetAdminConsoleAuth` policy from 0.2.1).
  Production validation now requires `AUTHWAY_ADMIN_INTERNAL_API_KEY` to be
  set; dev mode auto-generates and logs a key (same pattern as the admin key).
- **`crypto/rand` failure handling in client credential generation**. The
  `generateClientID`/`generateClientSecret` helpers ignored `rand.Read`
  errors, which on a broken-entropy system would silently mint zero-byte
  (i.e. fully predictable) credentials. They now panic, matching the
  treatment in `pkg/admin/service.go` and `pkg/impersonation/service.go`.

### Fixed

- **URL encoding in Hydra client**. `subject` (in `RevokeUserSessions`) and
  `challenge` (in 8 login/consent/logout request endpoints) were raw-
  interpolated into URLs via `fmt.Sprintf`. Subjects containing spaces
  produced a 400 Bad Request from Hydra; this is what surfaced the bug
  through the `subject_with_spaces` regression test that started failing
  this release. All values now pass through `url.QueryEscape`.
- **TOTP otpauth URL encoding** (`pkg/mfa/service.go`). The QR-code URL was
  built by `fmt.Sprintf("otpauth://totp/%s:%s?…", issuer, email, …)` and
  silently produced an invalid URI for any email containing `+` (the very
  common alias form `user+tag@example.com`) or any issuer with whitespace.
  The library already returns a properly encoded URL via `key.URL()` — we
  now use it.
- **OAuth authorize URL encoding** (`internal/handler/auth.go`). The
  authorize URL was built by `fmt.Sprintf` with raw `redirect_uri`, `scope`
  (which contains spaces by definition), and caller-supplied `state`.
  Replaced with `url.Values.Encode()`.
- **Removed production DEBUG logs** from `pkg/client/service.go` and
  `internal/hydra/client.go`.

### Migration

- All environments now require Hydra to be reachable for any
  JWT-authenticated endpoint. The previous local-decode path that allowed
  unauthenticated requests through is gone — there is no compatibility shim.
- Production deployments must additionally set
  `AUTHWAY_ADMIN_INTERNAL_API_KEY`. Without it the server refuses to start
  (same policy as `AUTHWAY_ADMIN_API_KEY` in 0.2.1).

---

## [0.3.0] - 2026-04-14

### Added

- **`sync_status` in client mutation responses**. `PUT/DELETE /api/v1/clients/:id`
  and `POST /api/v1/clients/:id/regenerate-secret` now include a
  `sync_status: { state, error }` object describing whether the change was
  replicated to Hydra. Previously a Hydra failure was logged as a warning and
  the response remained 200 OK — silently producing drift between Authway DB
  and Hydra. (Issue: `hydra-sync-silent-failure`.)
- **Strict-sync mode**. Pass `?strict_sync=true` on a mutation to receive
  `502 Bad Gateway` (with `sync_status` and `hint`) when the upstream sync
  fails, instead of the default best-effort 200. Useful for CI/migration
  scripts that must not proceed past silent drift.
- **Client config validation**. Create/Update now reject internally
  inconsistent OAuth client configurations with a structured 400 response
  (`code`, `field`, `message`, `hint`). Catches the ASP.NET-on-PKCE foot-gun
  at registration instead of at first login. (Issue:
  `aspnet-confidential-guidance-gap`.)
  - `public_client_with_secret` — public clients must not have a `client_secret`
  - `public_client_with_client_credentials` / `public_client_with_password_grant` — wrong client type for grant
  - `public_client_missing_allowed_origins` — SPA needs CORS allow-list
  - `confidential_client_unsupported_grants` — confidential clients need credential-bearing grants

---

## [0.2.1] - 2026-04-14

### Security

- **Critical: Authentication added to `/api/v1/clients/*` CRUD endpoints**. Before
  this release, Create/Read/Update/Delete/RegenerateSecret/SyncHydra/GoogleOAuth
  endpoints accepted unauthenticated requests, allowing any network-reachable
  caller to enumerate OAuth client configurations, modify `redirect_uris`
  (enabling authorization-code hijacking), and delete clients across tenants.
  All write endpoints and sensitive reads now require `AUTHWAY_ADMIN_API_KEY`
  via `Authorization: Bearer <key>`. Public-config (`/clients/:client_id/config`)
  and internal lookup (`/clients/by-client-id/:client_id`) remain unchanged.
- **Critical: `AdminAuth` middleware is now fail-closed**. Previously, when the
  configured API key was empty the middleware called `c.Next()` — meaning a
  deployment missing `AUTHWAY_ADMIN_API_KEY` silently exposed every protected
  endpoint. It now returns `503 Service Unavailable` on empty configuration.
  Production config validation enforces the key is set; development deployments
  auto-generate a random key at startup and log it.
- **PII: `/api/v1/profile/:id` now requires JWT**. The endpoint previously
  returned `email`, `name`, and `email_verified` for any UUID without auth,
  enabling user-enumeration. Use `/profile/me` for the authenticated user's
  own profile and `/users/:id` (admin) for administrative access.

### Changed

- **Unified admin auth**. `/api/v1/clients/*`, `/api/v1/users/*`, and
  `/api/v1/tenants/*` now accept either the long-lived `AUTHWAY_ADMIN_API_KEY`
  (programmatic callers) **or** an admin session token issued by `/admin/login`
  (Admin Console UI). Previously only the API key was accepted by the new
  client routes, which would have broken the Admin Console.
- **`GetAdminConsoleAuth` is fail-closed**. The same silent-bypass pattern that
  affected `AdminAuth` was present here for `/api/v1/webhooks/*`,
  `/api/v1/audit/*`, `/api/v1/invitations/*`, and `/api/v1/admin/impersonate/*`.
  Empty `AUTHWAY_ADMIN_API_KEY` now returns 503 instead of granting access.

### Migration

Operators running Authway without `AUTHWAY_ADMIN_API_KEY` set in production
**must** set it before upgrading — otherwise the server will refuse to start
(`configuration validation failed`). Existing clients of the admin API must
send `Authorization: Bearer $AUTHWAY_ADMIN_API_KEY` on all `/clients/*` and
`/profile/:id` requests. The Admin Console UI continues to work via session
tokens issued by `/admin/login`.

---

## [0.2.0] - 2025-12-03

### Added
- **i18n (Internationalization)**: Multi-language support for Auth UI
  - Korean (ko) and English (en) languages
  - Automatic browser language detection
  - URL query parameter support (`?lang=ko`)
  - Language preference persistence via localStorage
- **LanguageSwitcher Component**: User-selectable language switching in Auth UI
- **Popup Callback Module**: `@authway/client/popup-callback` for auto-executing callback handling
  - Detects popup/iframe context automatically
  - Extracts OAuth code and sends to parent via postMessage
  - Closes popup after completion
- **Next.js Sample**: Complete integration example with `@authway/react`
- **OIDC Logout Enhancement**: `post_logout_redirect_uri` support for controlled logout redirects

### Changed
- **Auth UI Pages**: All pages migrated to use i18n (`useTranslation` hook)
  - LoginPage, RegisterPage, ConsentPage, ErrorPage
  - ForgotPasswordPage, ResetPasswordPage, VerifyEmailPage
  - ResendVerificationPage, LogoutPage, PopupCallbackPage
  - GoogleLoginButton
- **Zod Validation**: Dynamic schema factories for i18n validation messages
- **Error Messages**: API error mapping to localized messages

### Technical Details
- **i18n Stack**: i18next + react-i18next + i18next-browser-languagedetector
- **Translation Namespaces**: common, auth, consent, password, errors
- **Language Detection Order**: querystring → localStorage → navigator → fallback (en)

---

## [0.1.4] - 2025-11-10

### Fixed
- **Popup Login Mode with OAuth Providers**: Popup mode now works correctly with Google OAuth and other external providers
- **Cross-Origin-Opener-Policy (COOP) Blocking**: Solved `window.opener` loss after Google OAuth redirect using sessionStorage
- **Popup Window Closure**: Popup now closes automatically after successful authentication
- **Authorization Code Extraction**: Code is extracted AFTER Hydra generates it, not before

### Changed
- **GoogleLoginButton.tsx**: Set sessionStorage flag when popup mode is detected
- **ConsentPage.tsx**: Check both window.opener AND sessionStorage for popup mode detection; added postMessage listener to receive code from iframe
- **LoginPage.tsx**: Check both window.opener AND sessionStorage for popup mode detection; added postMessage listener to receive code from iframe
- **callback.html**: Modified to actively send postMessage when running in iframe (both asp-spa and react-sdk-sample versions)
- **Popup Flow**: SessionStorage persists popup mode flag across cross-origin redirects

### Technical Details
- **Root Cause**: Google OAuth's Cross-Origin-Opener-Policy (COOP) blocks `window.opener` during cross-origin redirects
- **Secondary Issue**: redirect_to is a Hydra URL that GENERATES the code, not a callback URL that HAS the code
- **Solution**: SessionStorage + Hidden iframe + postMessage communication
  1. GoogleLoginButton detects popup mode and sets `sessionStorage.setItem('authway_popup_mode', 'true')`
  2. After Google OAuth redirect (which blocks window.opener), pages check sessionStorage
  3. Create hidden iframe in popup window (ConsentPage/LoginPage)
  4. Load Hydra redirect URL in iframe (popup stays intact)
  5. callback.html detects it's in iframe and sends postMessage with code/state to parent
  6. ConsentPage/LoginPage receives postMessage from iframe
  7. Forward code/state via postMessage to main window (using window.opener || window.parent)
  8. Clean up sessionStorage, iframe, event listeners, and close popup
  9. Fallback: URL polling every 100ms if postMessage fails (max 5 seconds)
- **Why SessionStorage**: Survives cross-origin redirects (unlike window.opener which COOP blocks)
- **Pattern**: Hybrid approach - sessionStorage for state persistence + hidden iframe for OAuth flow
- **Compatibility**: 100% backward compatible - redirect mode unchanged

### How It Works
```
Before (v0.1.3): ❌
LoginPage → Google OAuth (cross-origin) → ⚠️ COOP blocks window.opener
→ ConsentPage: window.opener === null → ❌ popup mode NOT detected

After (v0.1.4): ✅ SessionStorage + Hidden iframe
GoogleLoginButton (3001) popup:
  ↓ Detects popup mode: window.opener !== null
  ↓ Sets sessionStorage.setItem('authway_popup_mode', 'true')
  ↓ window.location.href = Google OAuth (cross-origin redirect)

Google OAuth redirect → ⚠️ COOP blocks window.opener

ConsentPage (3001) in popup:
  ↓ window.opener === null (BLOCKED by COOP)
  ↓ BUT sessionStorage.getItem('authway_popup_mode') === 'true' ✅
  ↓ Popup mode detected via sessionStorage!
  ↓ Create hidden iframe
  ↓ iframe.src = Hydra URL (4444)
  ↓ Hydra redirects iframe → callback.html (5173) with code
  ↓ Read iframe.contentWindow.location.href
  ↓ Extract code from iframe URL
  ↓ (window.opener || window.parent).postMessage({code, state})
  ↓ sessionStorage.removeItem('authway_popup_mode')
  ↓ Close popup

Main window (5173):
  ↓ Receives postMessage with code
  ✅ Exchange code for tokens
```

---

## [0.1.3] - 2025-11-10

### Fixed (Partial)
- **Popup Mode Detection**: Login UI now detects popup mode and logs flow progression
- **Developer Experience**: Added console logging for debugging popup authentication flow

### Known Issues (Fixed in v0.1.4)
- Popup mode detection worked but popup login still failed due to cross-origin redirect
- `window.opener` was lost when redirecting from localhost:3001 to localhost:5173

### Added
- **Popup Mode Detection**: Added `window.opener` detection logic to 7 redirect points
- **Flow Tracking**: Console logs show popup mode status at every navigation step

### Changed
- **GoogleLoginButton.tsx**: Added popup mode detection logging
- **ConsentPage.tsx**: Added popup mode detection logging (3 locations)
- **LoginPage.tsx**: Added popup mode detection logging (3 locations)

### Technical Details
- Detection only - did not solve the underlying cross-origin redirect problem
- Required v0.1.4 for actual popup mode functionality

---

## [0.1.2] - 2025-11-10

### Fixed
- **OAuth 2.0 Compliance**: Public clients can now register without `client_secret`, following RFC 6749 Section 2.1
- **Client Registration Logic**: Fixed silent failure when custom `client_id` was provided without `client_secret`
- **Error Messages**: Added clear validation errors for confidential clients with partial credentials

### Added
- **Comprehensive Documentation**: New [Client Registration Guide](./docs/api/client-management.md) covering Public and Confidential clients
- **Unit Tests**: Added extensive test coverage for public/confidential client creation scenarios
- **Better Logging**: Enhanced error messages with masked secrets for security

### Changed
- **API Behavior**: Public clients now correctly ignore `client_secret` field (backward compatible)
- **Confidential Clients**: Now require both `client_id` and `client_secret`, or neither (for auto-generation)
- **Code Comments**: Updated `CreateClientRequest` documentation to reflect actual behavior

### Security
- **Public Client Security**: Removed requirement to store dummy secrets for public clients
- **Secret Masking**: Added `maskSecret()` helper for safe logging of credentials

---

## [0.1.1] - 2025-10-29

### Fixed

#### 🔒 CORS Configuration for OAuth Authentication
- **Fixed CORS wildcard issue**: Changed `AUTHWAY_CORS_ALLOWED_ORIGINS` from wildcard `*` to specific allowed origins
- **Resolved OAuth failures**: Fixed browser security policy violation that blocked all OAuth authentication flows (Google OAuth, social login providers)
- **Production domains**: `https://auth.iyulab.com`, `https://authway-admin.iyulab.com`
- **Development support**: Included `http://localhost:3000`, `http://localhost:5173` for local development
- **Impact**: Resolves 100% OAuth authentication failures in production
- **Reference**: Issue #001 - CORS Wildcard with Credentials

---

## [0.1.0] - 2025-10-20

### Added

#### 🆕 Dynamic Claims Management
- **Real-time Claims Updates**: Update user claims (workspace, role, permissions) without requiring logout/login
- **Automatic Token Refresh**: Silent re-authentication flow for seamless token updates
- **Claims API**: New REST endpoints for claims management
  - `GET /api/v1/claims` - Retrieve current user claims
  - `POST /api/v1/claims/update` - Update claims and trigger re-authentication
  - `DELETE /api/v1/claims/:claim_key` - Delete specific claim
- **Dual Storage Strategy**:
  - Redis for pending/session claims (5-minute TTL)
  - PostgreSQL for permanent claims (persistent across sessions)
- **Multi-tenant Support**: Claims isolated per tenant for security
- **Comprehensive Documentation**:
  - Complete feature guide with use cases and architecture
  - Implementation examples for JavaScript, Python, Go, and .NET
  - Integration guides with code samples
  - Testing instructions and best practices

#### 🔄 Database Migration System
- **Automatic Schema Management**: Embedded SQL migrations with version tracking
- **Migration Runner**: Internal package for automated database updates
- **Version Control**: Migration history tracked in `schema_migrations` table
- **Startup Automation**: Migrations run automatically on server startup
- **Schema Versioning**: Support for incremental schema updates

#### ✏️ OAuth Client Management Enhancements
- **Edit Functionality**: Update existing OAuth clients in Admin Dashboard
  - Client name, description, and website
  - Redirect URIs configuration
  - Grant types and scopes management
  - Client secret remains view-once only (security best practice)
- **Improved UX**: Inline edit forms with validation
- **React Query Integration**: Optimistic updates and error handling

#### 📚 Documentation Improvements
- **Comprehensive API Documentation**: New `API_INTRODUCTION.md` with complete endpoint reference
- **Dynamic Claims Guide**: Detailed feature documentation at `docs/features/DYNAMIC_CLAIMS.md`
- **Language-Specific Quickstarts**:
  - JavaScript/Node.js integration guide
  - Python/Flask integration guide
  - .NET/ASP.NET Core integration guide with ClaimsService example
  - Go integration guide
- **Integration Guide Updates**: Added Dynamic Claims Integration section
- **Quick Start Guide**: Updated with links to new features and documentation
- **README Updates**:
  - Added Dynamic Claims and Database Migration features
  - Updated project structure to reflect new packages
  - Added comprehensive API & Integration section
- **Documentation Index**: Central navigation hub for all project documentation

### Changed

#### 🧹 Code Quality Improvements
- **Production-Ready Logging**: Cleaned up verbose debug logging in claims service
  - Removed temporary diagnostic markers (🔍 DEBUG)
  - Retained essential production-level logging
  - Improved observability for production debugging
- **Error Handling**: Enhanced error messages and logging context

#### 📁 Project Structure
- **New Packages**:
  - `src/server/pkg/claims/` - Dynamic claims management service
  - `src/server/internal/database/` - Migration runner and database utilities
  - `src/server/internal/middleware/` - JWT authentication middleware
- **Migration Organization**: SQL migrations in `src/server/internal/database/migrations/`

### Fixed

- **Claims Integration Issues**: Resolved missing claims after workspace switching
  - Implemented proper UserInfo parameter passing
  - Fixed consent flow to include base user claims
  - Added fallback mechanisms for Redis and database claims
- **API Endpoint Consistency**: Corrected endpoint paths in API documentation
  - POST endpoint is `/api/v1/claims/update` (not `/api/v1/claims`)
  - DELETE endpoint parameter is `:claim_key` (standardized)

### Security

- **Claims Validation**: Server-side validation of all claim updates
- **Token Lifecycle Management**:
  - Access tokens: 15-minute lifetime (recommended)
  - Pending claims: 5-minute Redis TTL
  - Login claims: 10-minute Redis TTL
- **CSRF Protection**: State parameter validation in OAuth flows
- **Multi-tenant Isolation**: Claims scoped to authenticated user and tenant

### Documentation

All documentation files updated to version 0.1.0 with last updated date of 2025-10-18 or 2025-10-20.

### Infrastructure

- **Azure Application Insights**: Telemetry and distributed tracing
- **Database Schema**: New `user_claims` table with JSONB support
- **Redis Integration**: Claims caching and session management

---

## [0.0.1] - 2025-10-01 (Initial Release)

### Added

#### Core Features
- **Multi-tenant Architecture**: Complete tenant isolation with central management
- **OAuth 2.0 / OpenID Connect**: Standard-compliant authentication flows
- **JWT Token Management**: Secure access and refresh tokens
- **Email Authentication**: User registration with email verification
- **Password Reset**: Secure password recovery workflow
- **Social Login**: Google OAuth integration
- **Admin Console**: React-based dashboard for managing:
  - OAuth clients
  - Users and tenants
  - System configuration
- **Login UI**: Modern authentication interface with Vite and React
- **Session Management**: Redis-based session storage

#### Backend (Go)
- **Fiber Framework**: High-performance web server
- **PostgreSQL Integration**: Primary data storage with GORM
- **Ory Hydra Integration**: OAuth 2.0 server backend
- **Structured Logging**: zap logger with context
- **CORS Configuration**: Configurable cross-origin request handling

#### Frontend
- **React 18**: Modern UI library
- **TypeScript**: Type-safe development
- **TailwindCSS**: Utility-first styling
- **TanStack Query**: Efficient data fetching and caching
- **Vite**: Fast build tooling

#### Security
- **SSL/TLS Support**: Production PostgreSQL encryption
- **Azure Key Vault**: Secret management integration
- **Password Hashing**: Secure credential storage
- **Token Validation**: JWT signature verification

#### Deployment
- **Azure Container Apps**: Backend hosting
- **Azure Static Web Apps**: Frontend hosting
- **Azure Database for PostgreSQL**: Managed database
- **Docker Support**: Containerized deployment
- **PowerShell Scripts**: Automated deployment workflows

#### Documentation
- **Quick Start Guide**: 5-minute local setup
- **Docker Guide**: Complete containerization instructions
- **Configuration Guide**: Comprehensive environment variable documentation
- **Architecture Documentation**: Multi-tenancy design and system architecture
- **Deployment Guides**: Azure-specific production deployment
- **Testing Guide**: Test suite documentation

---

## Release Notes

### Version 0.1.0 Highlights

This release brings **Dynamic Claims Management**, a powerful feature that enables real-time user context switching without requiring logout/login cycles. This is particularly valuable for:

- **SaaS Applications**: Users can switch between workspaces or organizations seamlessly
- **Enterprise Systems**: Administrators can update permissions instantly
- **Feature Flags**: Enable/disable features dynamically per user
- **Support Systems**: Grant temporary elevated access for troubleshooting

Additionally, the **Database Migration System** ensures smooth schema updates across deployments, and the **OAuth Client Edit** functionality provides better administrative control.

### Breaking Changes

None. This is a minor version update that is fully backward compatible with 0.0.1.

### Upgrade Instructions

1. **Database Migration**: Migrations run automatically on server startup
2. **Environment Variables**: No new required variables (optional Application Insights connection string)
3. **API Changes**: New endpoints are additive only, existing endpoints unchanged
4. **Dependencies**: Update Go modules with `go mod download`
5. **Frontend**: Update npm packages with `npm install` in admin-dashboard and login-ui

### Known Issues

- Rate limiting not yet implemented
- Postman collection and OpenAPI spec coming in future release
- Language SDKs (JavaScript, Python, Go, .NET) planned for future releases

---

## Links

- **Repository**: https://github.com/iyulab/authway
- **Documentation**: [docs/](docs/)
- **Issues**: https://github.com/iyulab/authway/issues
- **Discussions**: https://github.com/iyulab/authway/discussions

---

**Maintained by**: Authway Team
**License**: MIT
