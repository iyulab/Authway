# Roles in an application, and asking whether someone may

**Question:** how does an application leave "who is an editor here" to the
tenant's administrators, and how does it learn that someone no longer is, on the
very next request if it must?
**Level:** L3 · **Status:** built, in both editions. The console's screens are the mock-up `dev-docs/application-roles.html` (open it in a browser) · **Source:** this page

An application that keeps its own table of who has which role is one more place
to change when a person moves or leaves. The people and their groups are here
already. So an application may **declare** its roles here, the tenant's
administrators **assign** them, and the application either reads them in the
token or **asks** at the moment it needs to know. All of it is optional: an
application that declares nothing sees no difference.

What stays the application's is every rule that needs its own data (whose order
it is, which department a project belongs to, what state a document is in), and
refusing the request. Authway answers from what it knows: the account, its
groups, its roles, and how the person signed in.

```mermaid
flowchart LR
  dev(["Application's backend"]):::consumer
  admin(["Administrator"]):::actor
  app["Application"]:::consumer

  subgraph authway["Authway"]
    apps[("Applications<br/>clients · roles · permissions")]:::store
    assigned[("Assignments<br/>role · person or group")]:::store
    people[("Accounts · groups")]:::store
    tokens["Token claims"]:::part
    decide["Evaluation"]:::part
  end

  data[("The application's own data")]:::store

  dev -- "declares" --> apps
  admin -- "assigns" --> assigned
  apps --- assigned --- people
  assigned --> tokens -- "roles" --> app
  assigned --> decide
  people --> decide
  app -- "may this person write an order?" --> decide -- "yes / no" --> app
  app -- "is it their order?" --> data

  classDef actor fill:#fff,stroke:#555
  classDef consumer fill:#ffe,stroke:#774
  classDef part fill:#eef,stroke:#447
  classDef store fill:#efe,stroke:#474
```

## An application

- A client is one way into an application: its web screens, its mobile app and
  its backend are three clients and one application. Roles belong to the
  application, so there is a record for it: an id that never changes, a name
  unique in the tenant regardless of case, a description.
- A client belongs to at most one application, of its own tenant. The database
  holds that, not only the code. A client that belongs to none works as before.
  Moving one takes two acts, out and in: its tokens speak of other roles after.
- An application also names the **resource servers that are its own** (`audience`,
  the values its APIs check in a token's `aud`). Each is of one application at
  most. It decides which access tokens say the roles (below).
- At most 100 applications in a tenant.

## What it declares

One document, replaced whole, so that a deployment can send it every time:

```json
{ "roles": [
  { "key": "editor", "name": "Editor", "description": "Writes and approves orders",
    "permissions": [
      { "resource": "order", "action": "read" },
      { "resource": "order", "action": "write" },
      { "resource": "order", "action": "approve", "when": { "mfa": true, "max_age": 600 } }
    ] },
  { "key": "viewer", "name": "Viewer",
    "permissions": [ { "resource": "order", "action": "read" } ] }
] }
```

- The key is what tokens and code say, 1 to 64 letters, digits and `. _ : -`;
  renaming a role leaves it as it is. Two keys that differ only in case are
  refused.
- `permissions` are for asking (below). An application that only reads roles from
  the token leaves them out.
- A role that somebody still has cannot be left out: `409 role_assigned`, naming
  it. A deployment that sends an older document must not silently take a role from
  everyone; the administrator takes the assignments away first. Nothing of a
  refused document is taken, so a rolled-back application goes on with the
  newer one.
- A condition Authway does not know is refused, not passed over: passed over, it
  would allow more than was written.
- The last document sent is the one in force. Two deployments of one application
  that send different ones take turns.
- At most 50 roles, and 500 permissions over all of them.

### Conditions

`when` holds what Authway can tell about a person and a sign-in, and nothing
else. It is a closed set, not a language:

| Condition | Holds when |
|---|---|
| `max_age` | The person proved who they are at most this many seconds ago |
| `mfa` | The sign-in had a second factor, or a passkey |
| `account_kind` | The account is a `person`, or an `automation` |

A condition on the application's data has no place here: the application would
have to send the data, and then it already knows the answer. If several
applications ever need to share one rule about shared data, that is a policy
service of its own, next to sign-in and not inside it.

## Who declares, and who assigns

| Act | Who |
|---|---|
| Declare an application's roles | **The application itself**, by its confidential client; or as the next row |
| Create, change and delete applications; say which clients and resource servers are theirs; declare | An administrator; a service credential with `admin.applications:write` |
| Give a role to a person or a group, and take it away | An administrator; `admin.role-assignments:write` |
| Read all of it | An administrator; `admin.applications:read` |

- A deployment declares with the secret the application has already. It reaches
  that application and nothing else, and it cannot give anybody a role. It can
  widen what a role allows to those who have it: what a role means in an
  application is the application's.
- `admin.applications:write` is an administrator's power over every application of
  the tenant. Whoever may say which client belongs where, or what a role allows,
  can in effect give roles. It is for a tenant's own management backend, not for a
  deployment.
- **A group that carries a role is as good as the role.** Putting someone in one
  takes the right to give roles: an administrator, or a service credential that
  also has `admin.role-assignments:write`. An agent, a people manager and a
  credential with `admin.groups:write` alone are answered
  `403 group_carries_roles`. Taking someone out stays open to them. Giving a role
  to a group gives it to whoever is in it then, so the console shows them.
- **A group can be opened to people managers, one role at a time**
  (`managers_may_add`, off for every role that is given). It is said of the role
  given to the group and not of the group: a stronger role given to an open group
  later would otherwise be the managers' to give. A manager adds only when every
  role of the group is open and the tenant lets managers change groups. They can
  add themselves; refusing that would only make two managers add each other, so the
  console says it where it is switched on. It is not for agents or credentials:
  those hold the right to give roles or do not.
- **A credential can be held to one application** (`application_id`, set when it is
  made). The other applications of the tenant do not exist for it, and a group that
  carries a role of another one is not its to add to. An application whose own
  screen changes who has a role holds such a credential, so what leaks from it
  gives nobody anything elsewhere. It does not go with `admin.applications:write`,
  which decides what belongs to an application. Deleting the application leaves the
  credential reaching none, never all.
- A person cannot give roles with their own token, and a people manager only by
  adding to a group that was opened to them.
- Giving a role twice and taking one that is not there succeed and change nothing.
- Every change is in the audit log with its actor. `role.assigned` and
  `role.unassigned` are sent to webhooks with the application, the role, and the
  account or the group. They are what was done, not everything that follows: who
  has a role also changes with `group.member_added`, `group.member_removed`,
  `group.deleted`, `user.deleted` and `application.deleted`.
- A suspended account keeps its roles and may do nothing until it is reinstated. A
  deleted account, group or application takes its assignments with it.

## In a token

- A client gets the claim `roles` when it belongs to an application, asks for the
  scope `roles`, and its registration allows the scope.
- The claim is the list of role keys the person has **in that application**, their
  own and those of their groups. `[]` is someone with none. No claim is not being
  told, which an application must not take for "none".
- **An access token says them only when every resource server it is for is the
  application's own.** An `admin` of the shop is nobody in the payroll; a payroll
  API that gets a token from the shop and reads `roles` must not find the shop's.
  The ID token and user info are for the client itself and always say them.
- `roles` is reserved: a stored claim of that name cannot be written, and is not
  issued.

The consent settles which of the first two tokens says them, since only there are
both the scopes and the audience known. The roles are read each time a token is
issued: in the call the authorization server makes to Authway before it. It removes whatever `roles` the session held, reads
them, and leaves every other claim as it came. When they cannot be read, no token
is issued then and the client tries again; an old role is never repeated.

| Where | Says `roles` | As they were |
|---|---|---|
| ID token and access token, at sign-in, by device and at refresh | yes | when issued |
| User info | yes | when the access token was issued; the single-tenant edition: now |
| Access token for a ticket (an account a program operates) | yes, by the same rule | when issued |
| Introspection | those of **the application that asks**, when the token has the scope | now |
| A token held for a person by a program (delegation) | no | |
| A client's own token (client credentials) | no | |

An access token lives an hour, so a role in one is at most that old. An
application that copies the roles into a session of its own, and never refreshes,
has no such bound.

## Asking

An application that must know on the next request does not read the token; it asks.
The question and the answer are those of the OpenID **AuthZEN Authorization API
1.0**, so a gateway or a library that speaks it can ask. Only the conditions need
the two properties below.

```http
POST /access/v1/evaluation
Authorization: Basic <the application's confidential client>
Content-Type: application/json

{ "subject":  { "type": "user", "id": "<sub>", "properties": { "auth_time": 1798414197, "amr": ["pwd", "otp", "mfa"] } },
  "action":   { "name": "approve" },
  "resource": { "type": "order", "id": "42" } }
```
```json
{ "decision": false, "context": { "reason": "sign_in_too_old" } }
```

- The caller is a confidential client, and the question is about the application
  it belongs to. A client of no application is refused (`403 no_application`); a
  secret is needed because an answer tells what a person may do. A client that has
  a key instead of a secret (`private_key_jwt`) cannot ask, as it cannot
  introspect.
- `true` when the account is in the tenant and **could be issued a token now**, and
  a role it has now allows this action on this type of resource with every
  condition met. Roles are added together: one that allows is enough. The first
  part is one rule in the code, the one tokens are issued by: suspended, a test
  account where those are off, an account whose agent's access ended or whose
  tenant no longer has such accounts. It is about the account, not the sign-in: a
  person who signed out may still be allowed.
- The request names a subject (`type`, `id`), an action (`name`) and a resource
  (`type`, `id`); one that is missing is a `400`. Members Authway does not know are
  passed over. A subject type other than `user` is `false`. An `X-Request-ID` comes
  back with the answer.
- **`resource.id` is not judged.** Authway does not know the application's
  records. `true` is what is needed, not all that is needed: the application goes
  on to ask itself whether it is this person's order. The contract says so.
- `subject.properties` carry the sign-in's `auth_time` and `amr` as the application
  read them in a token it checked. The application is believed: it is also the
  one that would refuse. They come from that token, never from what a browser
  sends. A fact that is missing, of another type, or a time in the future is not
  met. Both are in the access token, where an API finds them.
- **A program acting for a person is not the person.** When the token has `act`,
  the application sends it in the properties, and the answer is `false`
  (`acting_for_user`). What a program may do is in the token's scopes.
- A refusal says why only as far as the application can act on it:
  `not_permitted`, or, when a role would allow it but for a condition,
  `sign_in_too_old`, `second_factor_needed` or `account_kind`. An unknown account
  and one without the role are the same `not_permitted`.
- **No answer is no.** An application that cannot reach Authway, or gets anything
  but `200`, refuses. One that may keep an answer for a while decides itself how
  long someone it was taken from goes on; the answer is marked not to be stored.
- `/.well-known/authzen-configuration` at the API says where the endpoint is
  (`policy_decision_point`, `access_evaluation_endpoint`).
  Asking about many things at once and searching ("what may this person do") are
  optional in the standard and not offered at first.

What asking costs: the application then needs Authway for every request it asks
about, not only for signing in. An application that can live with an hour uses
the claim.

## Both editions

The same contract. `capabilities.application_roles` and
`capabilities.access_evaluation` say what a deployment has. The single-tenant
edition has no events, no service credentials, no introspection and no console.
There the application declares its roles by its own client as here, and the
administrator key assigns.

## Built in this order

1. Applications, declaring and assigning, with audit and events; the scope and
   the claim.
2. The evaluation endpoint and its metadata; declaring by the application's own
   client.
3. The console: applications, who has which role, their clients, and the roles a
   group gives and a person has. It does not edit what an application declares.
4. The single-tenant edition.

Each step serves someone without the next.
