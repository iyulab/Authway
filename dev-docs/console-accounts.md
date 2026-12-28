# Who administers a deployment

**Question:** how does a person come to administer Authway, what may they then
reach, and who can take it from them again?
**Level:** L3 · **Status:** built; the page's mock-up is
`dev-docs/console-accounts.html` (open it in a browser). The single-tenant
edition has no console · **Source:** this page; the calls are in
`docs/api/console-accounts.md`

Whoever administers signs in as anybody else does. A console account is a user
of one tenant, the **system tenant**; a **membership** says what it administers.
There is no shared password, so every act has a person behind it.

```mermaid
flowchart LR
  key(["Admin key"]):::actor
  operator(["Operator"]):::actor
  owner(["Owner of a tenant"]):::actor

  subgraph authway["Authway"]
    invited[("Open invitations<br/>address · role · tenant")]:::store
    accounts[("Accounts of the<br/>system tenant")]:::store
    memberships[("Memberships<br/>account · role · tenant")]:::store
    scope["What a call may reach"]:::part
  end

  key -- "invites the first operator" --> invited
  operator -- "invites, takes back" --> invited
  invited -- "accepted" --> accounts
  invited -- "accepted" --> memberships
  accounts --- memberships
  operator -- "gives, takes away" --> memberships
  owner -- "in their tenants" --> memberships
  memberships --> scope

  classDef part fill:#ede9fe,stroke:#7c3aed,color:#1f1147
  classDef store fill:#ccfbf1,stroke:#0d9488,color:#042f2e
  classDef actor fill:#fef3c7,stroke:#d97706,color:#451a03
```

## What always holds

- **One call from an address to an administrator.** The invitation carries the
  role; accepting it gives it. An address that has an account gets the role at
  once.
- **The role is checked again when it is given.** An invitation gives nothing
  when the operator who sent it is not one any more, or the tenant is gone.
- **An operator does not live inside tenants.** Memberships and the invitations
  to administer are the platform's and need no support access; a tenant's own
  contents do, with a reason its audit log keeps.
- **An owner keeps to their tenants.** They see and change who administers
  those, and invite nobody into the console: that makes an account in the system
  tenant, which is the platform's.
- **The last operator stays.** A console account cannot remove the last operator
  whose account is in force, nor suspend or delete that account, its own
  included. Two who remove each other at the same moment take turns, and the
  second is refused. The admin key may remove any: it is the way
  back in, and needs nobody.
- **Taking a role away works at once.** The next call the account makes is
  answered without it. The account stays.

## The page

`/administrators`, linked from the list of tenants, belongs to no one tenant.

| | Operator | Owner | Admin |
|---|---|---|---|
| Open invitations: see, send again, take back | yes | – | – |
| Operators: see, take away | yes | – | – |
| Administrators of tenants: see, change, take away | every tenant | their own | – |
| Invite | yes | – | – |

Sending an invitation again makes a new link, and the one before stops working.
One accepted or taken back meanwhile is not made anew: a page left open must not
give back a role somebody took away.

Changing a role asks first, as taking one away does.

A match with the mock-up means:

1. Only you: one operator, no way to remove them, and why; no administrators yet.
2. A few people: open invitations first, then operators, then administrators by
   tenant; your own rows are marked, a suspended account too.
3. Many: from nine administrators on, a search by name, address or tenant.
4. Loading and "could not load, try again" in place of the lists.
5. Inviting: the tenant is asked for unless the role is operator; a refusal
   stands at the field it is about.
6. Taking away asks first, as changing a role does, and says so when the role is
   your own.
7. An owner sees their tenants' administrators only, and no way to invite.
8. A narrow window stacks the rows and never scrolls sideways.

## When a sign-in is refused

Signing in to the console with an account nobody invited, at a social provider
for example, ends back at the console, as does one that was cancelled. The page
gives Authway's reason, and says that only invited accounts get in and what to do: sign in with the invited address, open the invitation
first, or connect the other account under **My account**. That page is the
[account screen](accounts.md) of the system tenant, linked from the console.
