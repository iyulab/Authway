# Authway design

The design of Authway as it is now: what it is, how a sign-in travels through it,
and the rules the accounts keep. It describes the current design only; when the
design changes the page is rewritten. What Authway is for and where it stops is
in the constitution (`docs/CONSTITUTION.md`) and the scope (`docs/scope.md`);
how to use it is in `docs/`.

## Reading order

| Page | Level | Answers |
|---|---|---|
| This page | L0 | What Authway is, who and what it meets, what each part is responsible for |
| [deployment.md](deployment.md) | L1 | Which processes make up a deployment, and how they talk |
| [sign-in-flow.md](sign-in-flow.md) | L2 | In what order an application, the browser, the API and the authorization server cooperate until the application holds a token |
| [tenant-sessions.md](tenant-sessions.md) | L3 | How a person stays signed in to applications of two tenants in one browser, and what keeps the sessions apart |
| [accounts.md](accounts.md) | L3 | What an account is made of, and which rules about how it signs in always hold |
| [resource-indicators.md](resource-indicators.md) | L3 | Which resource server an access token is for, and how an application names it |
| [languages.md](languages.md) | L3 | In which language a person reads a screen, an error or a mail, and who decides |
| [m2m-clients.md](m2m-clients.md) | L3 | How a tenant's backend gives its own services credentials for its own APIs, and what keeps them inside what the tenant allowed |
| [client-metadata-documents.md](client-metadata-documents.md) | L3 | How a client that was never registered — an MCP client, say — signs people in to a tenant that trusts it, and what keeps that from being an open door |
| [accounts-without-mail.md](accounts-without-mail.md) | L3 | How an account comes to exist without an invitation mail — one a program operates, or an install's first — and signs in with a single-use ticket without anyone typing a secret they invented |
| [agent-access.md](agent-access.md) | L3 | How an agent gets accounts, sign-ins and access tokens on a production installation after one approval, and what it can never reach |
| [test-accounts.md](test-accounts.md) | L3 | How a developer or an agent signs in to an application as people with different permissions on a development installation, and how that is never possible where real people sign in |
| [login-domains.md](login-domains.md) | L3 | How an application shows its login screen on its own domain, and what keeps a tenant from taking a domain it does not hold |
| [token-exchange.md](token-exchange.md) | L3 | How a service calls another API with what the person using it may do, and why a token somebody found is no use for that |
| [people-page.md](people-page.md) | L3 | How a company's own person invites, suspends and removes its people, without being given anything else |
| [installation-settings.md](installation-settings.md) | L3 | How a company that installed Authway decides by itself where its mail goes out and how its people get in, and who may (not built) |
| [groups.md](groups.md) | L3 | How a tenant's applications share its groups of people and learn when they change (API and tokens built, screens not) |
| [application-roles.md](application-roles.md) | L3 | How an application may leave to Authway who has which of its roles, reads them in the token or asks, and what stays its own |
| [console-accounts.md](console-accounts.md) | L3 | How a person comes to administer a deployment, what they may then reach, and who can take it from them |
| [changing-the-address.md](changing-the-address.md) | L3 | How a person moves their account to another email address without losing it or having it taken (built) |
| [sign-up-approval.md](sign-up-approval.md) | L3 | What is kept while a person who asked for an account waits for an administrator, and what a yes does |

## Project map

**Question:** what is Authway, who and what does it meet, and what is each part responsible for?
**Level:** L0 · **Baseline:** `a5a7056` (`apps/`, `packages/`) · **Source:** this page; the contract is
`packages/contract/openapi.yaml`

```mermaid
flowchart LR
  user(["Person signing in"]):::actor
  app["Application<br/>(web, native, backend)"]:::consumer
  admin(["Administrator"]):::actor

  subgraph authway["Authway"]
    ui["Login screens<br/>and account screen"]:::built
    api["Authway API<br/>flows · administration · token endpoint"]:::built
    console["Administration console"]:::built
    authz["Authorization server<br/>OAuth 2.0 / OpenID Connect"]:::built
    db[("PostgreSQL")]:::store
    state[("Short-lived state<br/>Redis, or the API process")]:::store
  end

  idp["Social providers"]:::external
  mail["Mail service"]:::external

  user --> ui
  app -->|"standard OAuth 2.0 / OIDC"| authz
  user --- app
  authz <-->|"login, consent, logout"| api
  ui <-->|"flow contract"| api
  admin --> console --> api
  api --> db
  authz --> db
  api --> state
  api --> idp
  api --> mail

  classDef built fill:#ede9fe,stroke:#7c3aed,color:#1f1147
  classDef store fill:#ccfbf1,stroke:#0d9488,color:#042f2e
  classDef consumer fill:#dbeafe,stroke:#2563eb,color:#0b1f4d
  classDef external fill:#e5e7eb,stroke:#6b7280,color:#111827
  classDef actor fill:#fef3c7,stroke:#d97706,color:#451a03
```

| Part | Responsible for | Code starts at |
|---|---|---|
| Authorization server | The OAuth 2.0 / OpenID Connect protocol: authorization codes, tokens, sessions, discovery. Authway runs an existing server (Ory Hydra) and adds nothing to the protocol | `configs/`, `deploy/` |
| Authway API | Everything a sign-in needs that the protocol does not say: the login, consent and logout flows, accounts and tenants, the administration API, the token endpoint in front of the authorization server, audit, webhooks | `apps/central/api` |
| Login screens | Showing the flows to a person: sign in, second factor, consent, invitation, password reset, the account screen | `apps/branding/auth-ui` |
| Administration console | Administering tenants, applications, users and audit | `apps/central/admin` |
| Contract and conformance suite | What any Authway answers — the part an application relies on — and the scenarios that check it | `packages/contract`, `packages/conformance` |
| SDKs | Signing in from a browser or a React application; the administration API from .NET | `packages/client`, `packages/react`, `clients/csharp` |

An application never talks to the API's own endpoints to sign a person in: it
speaks standard OAuth 2.0 and OpenID Connect to the authorization server, and
finds the endpoints by discovery. The API's endpoints are for the login screens
and for administration.
