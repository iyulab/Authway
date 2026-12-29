# Groups of a tenant's people

**Question:** how do the applications of one tenant share one answer to "who is
in the development team", and learn when it changes?
**Level:** L3 · **Status:** the API, the scope and claim, the events and the screens are built in both editions; the single-tenant one has neither events nor service credentials, so there the administrator key keeps the groups. The console's screen is the mock-up `dev-docs/groups.html` (open it in a browser) · **Source:** this page

A tenant with two applications keeps the same team twice. When a person moves or
leaves, each application has to be told, and the one that was forgotten goes on
showing what it should not. A group kept with the accounts is told once.

A group is something the tenant says about a person, like the claims it stores.
What a group may do inside an application stays the application's.

```mermaid
flowchart LR
  admin(["Administrator"]):::actor
  svc["Tenant's backend<br/>admin.groups:read / write"]:::consumer
  app["Application<br/>scope: groups"]:::consumer

  subgraph authway["Authway"]
    groups[("Groups<br/>id · name · description")]:::store
    members[("Members<br/>group · account")]:::store
    tokens["Token claims"]:::part
    events["Webhook events"]:::part
  end

  admin --> groups
  svc --> groups
  groups --- members
  members --> tokens -- "groups: ids" --> app
  groups --> events
  members --> events -- "group.*" --> app

  classDef actor fill:#fff,stroke:#555
  classDef consumer fill:#ffe,stroke:#774
  classDef part fill:#eef,stroke:#447
  classDef store fill:#efe,stroke:#474
```

## What a group is

- An id that never changes and is never used again, a display name, and a
  description. The name is unique in the tenant regardless of case; the id is
  what everything else refers to, so renaming a group breaks nothing.
- Its members are accounts of the same tenant. The database holds that (the
  tenant is part of both keys), not only the code. An account of another tenant
  is not found.
- Groups hold no groups. Nesting makes "who is in it" a question with a depth,
  and each application would answer it differently.
- A deleted account leaves its groups. A suspended one stays: lifting the
  suspension gives back what was there, and a suspended account gets no token.
- An account a program operates may be a member, as it may use an application.
- At most 1,000 groups in a tenant.

## Reading and writing

`/api/v1/groups`, in the tenant the caller's credential names:

| Act | Scope of a service credential |
|---|---|
| List and read groups; list a group's members, paged; list the groups of an account | `admin.groups:read` |
| Create, rename, delete a group; add and remove members | `admin.groups:write` |

- Adding a member who is one and removing one who is not both succeed and change
  nothing, so a backend can repeat a call.
- Members are added and removed, never replaced as a whole list: two backends
  that each send a list would undo each other.
- `admin.users:write` does not reach groups, nor the reverse: a credential that
  invites people cannot put them where an application gives them more.
- Adding somebody to a group that carries a role of an application gives them the
  role, so it takes the right to give roles
  ([application-roles.md](application-roles.md)).
- Every change is in the audit log with its actor.
- A service credential is answered the members' ids. Who they are it reads with
  `admin.users:read`.

## In a token

- A client gets the claim `groups` only when it asks for the scope `groups` and
  its registration allows the scope: the names of a tenant's teams are not for
  every application, and most have no use for them.
- The claim is a list of group ids, in the ID token, the access token and user
  info. A person in no group has an empty list, which an application can tell
  from not having been told.
- **At most 50.** A person in more gets no `groups` but `groups_overage: true`,
  and the application's backend reads them from the API. A cut list would look
  whole, and an application would refuse a person for a group they are in.
- The groups are read each time a token is issued, a refreshed one included, as
  roles are ([application-roles.md](application-roles.md)): in an access token
  they are as old as the token at most. Stored claims stay as they were at the
  authorization. An application that has to know sooner listens to the events.
  User info says what the access token does; the single-tenant edition, which has
  no events, says what is so then.
- When the groups cannot be read, the tokens carry neither claim: not told, which
  is not the same as in no group.
- `groups` and `groups_overage` become reserved: a stored claim of that name is
  no longer issued.

## When something changes

| Event | Carries |
|---|---|
| `group.created`, `group.updated`, `group.deleted` | The group's id, and its name and description |
| `group.member_added`, `group.member_removed` | The group's id and the account's |

An application that keeps a copy closes access on `group.member_removed` or
`group.deleted` without waiting for the next sign-in. Deleting a group sends
`group.deleted` alone, not one event for each member. Deleting an account sends
`user.deleted`, as it does now, and no group events.

Events can arrive late, twice or out of order. Each names what changed and not
the whole membership, so an application that must be exact reads the members
when it is told.

## Who edits them on a screen

The console has a page for the tenant's groups. The [people page](people-page.md)
shows a person's groups and lets a people manager change them, their own
included, only where the tenant allows it (`people_managers_edit_groups`, off by
default): an application may give a group a great deal, and naming someone to
invite people is not consent to that. Both screens start as a mock-up.

## Both editions

The two editions follow the same contract, and `capabilities.groups` says whether
a deployment has them. An application asks for the scope only where it is true.

## Built in this order

1. Groups and members with the API, its scopes, audit and events.
2. The scope and the claim.
3. The console page, then the people page.
4. The single-tenant edition.

The first two together already serve an application; neither depends on a screen.
