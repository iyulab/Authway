# Groups

A tenant with two applications keeps the same team twice. A **group** is a named
set of the tenant's accounts, kept with the accounts and told to every
application that asks: a backend or an administrator writes it, a token carries
it, and a webhook says when it changes. What a group may do inside an
application stays the application's to decide.

Offered when `GET /api/v1/capabilities` says `groups: true`.

## 1. Reading and writing

In the tenant of the caller's credential — a
[service credential](service-clients.md) of the tenant, or an administrator who
names it with `X-Tenant-ID`:

| Call | Scope |
|---|---|
| `GET /api/v1/groups` (`?q=` for names that hold a text), `GET /api/v1/groups/{id}` | `admin.groups:read` |
| `GET /api/v1/groups/{id}/members` | `admin.groups:read` |
| `GET /api/v1/users/{id}/groups` | `admin.groups:read` |
| `POST /api/v1/groups` with `{"name": "…", "description": "…"}` | `admin.groups:write` |
| `PUT /api/v1/groups/{id}` with `name`, `description` or both | `admin.groups:write` |
| `DELETE /api/v1/groups/{id}` | `admin.groups:write` |
| `PUT`, `DELETE /api/v1/groups/{id}/members/{user_id}` | `admin.groups:write` |

- Refer to a group by its `id`. It never changes and is never used again; the
  name can change.
- A name is unique in the tenant regardless of case (`409 group_name_taken`). A
  tenant has at most 1,000 groups (`409 groups_full`).
- Adding a member who is in the group and removing one who is not both answer
  `204` and change nothing, so a call can be repeated.
- A service credential is answered the members' ids. Who they are it reads with
  `admin.users:read`.
- `admin.groups:write` does not include reading; ask for both when you need both.
- A group may carry a [role of an application](application-roles.md). Adding someone
  to it then gives them the role, so it takes the right to give roles
  (`403 group_carries_roles`). Taking someone out does not. Whoever gives the role
  can let the tenant's people managers add to the group all the same.
- Groups hold accounts, not other groups. A deleted account leaves its groups; a
  suspended one stays in them.

## 2. In the tokens

Register the client with the scope `groups` and ask for it:

```
scope=openid email groups
```

The ID token, the access token and `userinfo` then carry one of:

| Claim | Meaning |
|---|---|
| `"groups": ["0b6f…", "7c1e…"]` | The ids of the person's groups, `[]` for a person in none |
| `"groups_overage": true` | More than 50. Read them with `GET /api/v1/users/{id}/groups` |
| neither | Not told: the scope was not granted, or the groups could not be read. Do not take it for "in no group" |

The groups are read again at every refresh, so in an access token they are as old
as the token at most; `userinfo` says what the access token does. An application
that copies them into a session of its own and never refreshes has no such bound.
To act sooner, listen to the events. Authway.NET, which sends no events, reads
the groups anew for `userinfo` too. In a token got by exchanging a
[delegation](delegation.md) there is no `groups`.

On a screen, an administrator changes groups in the console, and the tenant's
[people managers](account.md#the-people-page) on the people page, where the
tenant's setting `people_managers_edit_groups` is on.

## 3. When something changes

[Webhook events](webhooks.md): `group.created`, `group.updated` and
`group.deleted` carry the group's id, name and description;
`group.member_added` and `group.member_removed` carry the group's id and the
account's:

```json
{
  "resource": { "type": "group", "id": "0b6f…" },
  "actor": { "type": "service_client" },
  "member": { "type": "user", "id": "5c1e…" }
}
```

An application that keeps a copy closes access on `group.member_removed`,
`group.deleted` and `user.deleted`: deleting a group or an account sends that
one event, not one for each membership. Events can arrive late, twice or out of
order, so an application that must be exact reads the members when it is told.
