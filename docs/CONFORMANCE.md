# OpenID Connect conformance

Both editions of Authway are run against the
[OpenID Foundation's conformance suite](https://openid.net/certification/about-conformance-suite/)
— the tests a provider has to pass to be certified. This page is what the last run
found, with the reason for everything that is not a plain pass.

**This is a run of our own, not a certification.** Authway is not on the
Foundation's list of certified providers. Anybody can repeat the run with one
command (below) and read the suite's own logs.

## The last run

| Plan | Edition | Passed | Review | Warning | Skipped | Failed |
|---|---|---|---|---|---|---|
| Config OP | Authway | 0 | 0 | 1 | 0 | 0 |
| Config OP | Authway.NET | 1 | 0 | 0 | 0 | 0 |
| Basic OP | Authway | 21 | 4 | 6 | 4 | 0 |
| Basic OP | Authway.NET | 21 | 4 | 6 | 4 | 0 |
| RP-Initiated Logout OP | Authway | 3 | 8 | 0 | 0 | 0 |
| RP-Initiated Logout OP | Authway.NET | 3 | 8 | 0 | 0 | 0 |
| Back-Channel Logout OP | Authway | 2 | 0 | 0 | 0 | 0 |
| Back-Channel Logout OP | Authway.NET | not offered | | | | |

- **Passed** — the suite is satisfied.
- **Review** — the test ends on a screen only a person can judge: the suite asks
  for a picture of it. We looked at each; see below.
- **Warning** — allowed by the specification, and something the suite finds worth
  saying.
- **Skipped** — the test is about something a provider may leave out.
- **Failed** — the specification is not met, or the test did not finish.

Suite `release-v5.3.7`, static clients, `response_type=code`, run on
2027-01-02 in Chrome against images built from the repository after 0.22.0.

## Warnings

| Test | Authway | Authway.NET | What it is |
|---|---|---|---|
| `oidcc-discovery-endpoint-verification` | ● | | The discovery document has three members the suite does not know: the address for approval requests, which is Authway's own, and two the engine underneath adds about signing algorithms. |
| `oidcc-server` | ● | ● | The ID token says more than was asked: `tenant_id`, which every token of Authway carries, and a claim or two of the engine underneath. Authway also has the address and the name in it, whatever scopes were asked for. |
| `oidcc-scope-email`, `oidcc-alternate-happy-flow` | ● | ● | The address is in the ID token as well as at the userinfo endpoint, so that an application needs no second request. On Authway the name is too. |
| `oidcc-scope-profile` | ● | ● | Of the claims of `profile`, Authway keeps the name only. It has no birth date, picture or website to give. |
| `oidcc-claims-essential` | ● | ● | The `claims` request parameter is not supported, and discovery says so. Authway answers with the name all the same, also in the ID token; Authway.NET does not answer with it unless `profile` was asked for. |
| `oidcc-ensure-request-with-acr-values-succeeds` | ● | ● | `acr_values` is accepted and not acted on. How the user signed in is in `amr`. |

## Skipped

`oidcc-scope-address`, `oidcc-scope-phone` and `oidcc-scope-all`: Authway keeps
neither postal addresses nor telephone numbers.
`oidcc-unsigned-request-object-…`: request objects are not supported; the
application is told `request_not_supported`, which is the answer the test accepts.

## Reviewed by a person

| Test | What the screen shows |
|---|---|
| `oidcc-prompt-login`, `oidcc-max-age-1` | The sign-in screen, asking a user who is signed in to sign in again. |
| `oidcc-ensure-registered-redirect-uri`, `oidcc-ensure-request-object-with-redirect-uri` | An error page. The browser is not sent to the address that is not registered. |
| `oidcc-rp-initiated-logout-bad-id-token-hint`, `-modified-id-token-hint`, `-bad-post-logout-redirect-uri`, `-query-added-to-post-logout-redirect-uri` | An error page. |
| `oidcc-rp-initiated-logout-no-id-token-hint` | Authway: an error page. Authway.NET asks the user, signs them out and ends at "You are signed out". Neither goes to the address, which is what the specification demands; the suite's instructions ask for the error page. |
| `oidcc-rp-initiated-logout-no-params`, `-only-state`, `-no-post-logout-redirect-uri` | "You are signed out" — after asking the user, where no ID token says who asks. |

## Not offered

Authway.NET has no back-channel logout, and says so at
`GET /api/v1/capabilities` (`backchannel_logout: false`). Plans for the implicit
and hybrid flows, front-channel logout, session management and dynamic client
registration are not run: neither edition offers them
([scope](./scope.md)).

One deviation the suite does not count: Authway's logout tokens carry no `exp`
([how to read them](./FEATURES.md#telling-other-applications-about-a-logout)).

## Repeat it

Docker, openssl, Node 24 and an installed Chrome, Chromium or Edge are enough:

```sh
pnpm install
node packages/conformance/openid/run.mjs
```

It starts the suite, both editions and everything they need on this machine, with
a certificate authority of its own, runs the plans and removes it all again; about
five minutes, once the images are there. The published images are tested unless `AUTHWAY_API_IMAGE`,
`AUTHWAY_WEB_IMAGE` and `AUTHWAY_DOTNET_IMAGE` name others; `central` or `dotnet`
as an argument runs one edition. The suite's signed logs and a `results.json` are
left in `openid-results/` (`OUT`), and `KEEP=1` leaves the suite running at
`https://localhost.emobix.co.uk:8443` to look at.

What is particular to Authway — invitations, tenants, passkeys, the login screens'
backend — is covered by [a suite of our own](../packages/conformance/README.md)
that both editions pass as well.
