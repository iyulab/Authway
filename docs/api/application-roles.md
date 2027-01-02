# Roles of an application

"Who is an editor here" is asked by every application, and each that keeps its
own table of it is one more place to change when a person moves or leaves. An
application may leave that to Authway: it **declares** its roles, the tenant's
administrators **give** them to people and [groups](groups.md), and the
application **reads** them in the token, or **asks** when it has to know on the
very next request.

It is optional. An application that declares nothing sees no difference.

What stays the application's is every rule that needs its own data (whose order
it is, what state it is in) and refusing the request. Offered when
`GET /api/v1/capabilities` says `application_roles: true`; asking, when it says
`access_evaluation: true`.

## 1. Setting it up

An administrator (in the console under **Application roles**), or a [service credential](service-clients.md) of the tenant
with `admin.applications:write`, creates the application and says which clients
are its:

```sh
curl -X POST "$API/api/v1/applications" -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "Orders", "audience": ["https://orders-api.example.com"]}'

# the client's id, not its client_id
curl -X PUT "$API/api/v1/applications/$APPLICATION/clients/$CLIENT" -H "Authorization: Bearer $TOKEN"
```

- The web screens, the mobile app and the backend are several clients of one
  application. A client is of one application at most (`409 client_taken`).
- `audience` is the application's own resource servers: what its APIs check in a
  token's `aud`. It decides which access tokens say the roles (section 4). Each
  is of one application (`409 audience_taken`).
- A name is unique in the tenant regardless of case
  (`409 application_name_taken`); a tenant has at most 100 applications.

| Call | Scope |
|---|---|
| `GET /api/v1/applications` (`?q=`), `…/{id}`, `…/{id}/roles`, `…/{id}/clients`, `…/{id}/assignments` (`?role=`) | `admin.applications:read` |
| `GET /api/v1/users/{id}/roles`, `GET /api/v1/groups/{id}/roles` | `admin.applications:read` |
| `POST /api/v1/applications`, `PUT`, `DELETE …/{id}` | `admin.applications:write` |
| `PUT`, `DELETE …/{id}/clients/{client}`, `PUT …/{id}/roles` | `admin.applications:write` |
| `PUT`, `DELETE …/{id}/roles/{role}/users/{user_id}` and `…/groups/{group_id}` | `admin.role-assignments:write` |

`admin.applications:write` is as strong as giving roles: whoever says which
client belongs where, or what a role allows, decides what people may do. Give it
to a tenant's management backend, not to a deployment.

A credential that gives roles can be [held to one
application](service-clients.md#holding-a-credential-to-one-application).

## 2. Declaring the roles

The application declares them itself, with the secret of its confidential client.
A deployment sends the whole document every time:

```sh
curl -X PUT "$API/api/v1/application/roles" -u "$CLIENT_ID:$CLIENT_SECRET" \
  -H "Content-Type: application/json" -d @roles.json
```

```json
{ "roles": [
  { "key": "editor", "name": "Editor", "description": "Writes and approves orders",
    "permissions": [
      { "resource": "order", "action": "write" },
      { "resource": "order", "action": "approve", "when": { "mfa": true, "max_age": 600 } }
    ] },
  { "key": "viewer", "name": "Viewer" }
] }
```

- This reaches the client's own application and gives nobody a role. A client of
  no application is `403 no_application`. An id or a secret with characters
  outside letters, digits and `-_.~` is form-encoded first, as OAuth has it.
- `key` is what tokens and code say. Changing `name` changes nothing else.
- `permissions` are for asking (section 5). Leave them out if you only read the
  token.
- `when` names what has to hold besides having the role: `max_age` (signed in at
  most this many seconds ago), `mfa` (with a second factor or a passkey),
  `account_kind` (`person` or `automation`). There are no others, and one that
  Authway does not know is refused.
- A role somebody still has cannot be left out: `409 role_assigned`, naming it in
  `roles`. Nothing of the document is taken then, so a rolled-back deployment
  leaves the newer declaration in force and may go on.
- At most 50 roles, and 500 permissions over all of them.

## 3. Giving a role

```sh
curl -X PUT "$API/api/v1/applications/$APPLICATION/roles/editor/users/$SUB" -H "Authorization: Bearer $TOKEN"
```

- Giving it twice, and taking away one that is not there, answer `204` and change
  nothing.
- A role given to a group is had by whoever is in the group. **From then on only a
  caller that may give roles can add somebody to it**: a credential with
  `admin.groups:write` alone, an agent and a people manager are answered
  `403 group_carries_roles`. Taking somebody out stays open to them.
- **A group can be opened to people managers**: give it the role with
  `{"managers_may_add": true}` (console: the application's page, beside the group).
  Where the tenant lets [people managers](account.md#the-people-page) change groups,
  they may then add to this one, which gives the role, to themselves too. Every role
  the group has must be given so; a role given to it later starts closed and closes
  the group. Agents and credentials with `admin.groups:write` alone stay refused.

  ```sh
  curl -X PUT "$API/api/v1/applications/$APPLICATION/roles/editor/groups/$GROUP" \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"managers_may_add": true}'
  ```

  Sent again with `false` it closes the group; sent again without a body it changes
  nothing. Who was added meanwhile stays in it.
- A suspended person keeps their roles and may do nothing. A deleted account,
  group or application takes its assignments with it.

## 4. In the tokens

Register the client with the scope `roles` and ask for it:

```
scope=openid email roles
```

```json
{ "sub": "5c1e…", "tenant_id": "…", "roles": ["editor"] }
```

- The keys of the person's roles **in this application**, their own and those of
  their groups. `[]` is somebody with none. No claim is not being told: the scope
  was not granted, or the client belongs to no application. Do not take it for
  "none".
- **They are read again at every refresh**, so in an access token they are at most
  as old as the token. An application that copies them into a session of its own
  and never refreshes has no such bound.
- **An access token says them only when every resource server it is for is the
  application's own** (`audience`). Otherwise another application's API would take
  your `editor` for its own. The ID token and `userinfo` are for the client itself
  and always say them. If an access token lacks them, add its `aud` values to the
  application, or ask for one resource server by name.
- [Introspection](../BACKEND_INTEGRATION.md) answers with the roles in the
  application of the client **that asks**, as they are at that moment.
- A token a program holds to act for a person ([delegation](delegation.md)) says no
  roles.

## 5. Asking

An application that must know on the next request asks, in the form of the OpenID
**AuthZEN Authorization API 1.0**:

```sh
curl -X POST "$API/access/v1/evaluation" -u "$CLIENT_ID:$CLIENT_SECRET" \
  -H "Content-Type: application/json" \
  -d '{"subject": {"type": "user", "id": "'"$SUB"'", "properties": {"auth_time": 1798414197, "amr": ["pwd"]}},
       "action": {"name": "approve"}, "resource": {"type": "order", "id": "42"}}'
```

```json
{ "decision": false, "context": { "reason": "second_factor_needed" } }
```

| `reason` | What the application does |
|---|---|
| `not_permitted` | Refuses. No role allows it, or there is no such account that may sign in |
| `sign_in_too_old` | Has the person sign in again (`prompt=login` or `max_age`) |
| `second_factor_needed` | Has them sign in again with a second factor |
| `account_kind` | Refuses: the permission is for the other kind of account |
| `acting_for_user` | Refuses: a program acts for the person, and has not got their roles |

- **`resource.id` is not judged.** Authway does not know your records. `true` is
  what is needed, not all that is needed: go on to check that it is this person's
  order.
- **Put `auth_time`, `amr` and, when it is there, `act` from the token you
  verified into `subject.properties`**, never from what a browser sent. All three
  are in the access token. A missing one, or one of another type, leaves its
  condition unmet; leaving out `act` answers for the person instead of the
  program.
- **No answer is no.** Refuse on anything but `200`. Answers are about now and are
  marked not to be stored; if you keep one, you decide how long somebody it was
  taken from goes on.
- It is about the account, not the sign-in: somebody who signed out may still be
  allowed. Whether the token is still good you check as before.
- Wrong credentials count against the address they come from, as failed sign-ins
  do. A client that authenticates with a key (`private_key_jwt`) has no secret to
  ask with.
- `GET /.well-known/authzen-configuration` at the API names the endpoint. Asking
  many things at once and searching are not offered.

Every question is a request to Authway, which the application then needs for each
of its own. One that can live with the lifetime of a token reads the claim.

## 6. When something changes

[Webhook events](webhooks.md): `role.assigned` and `role.unassigned` name the
application, the role, and the person or the group:

```json
{
  "resource": { "type": "application", "id": "0b6f…" },
  "actor": { "type": "service_client" },
  "role": { "key": "editor", "holder": { "type": "group", "id": "7c1e…" } }
}
```

They say what was done, not all that follows. Who has a role also changes with
`group.member_added`, `group.member_removed`, `group.deleted`, `user.deleted` and
`application.deleted`, and what a role allows with `application.updated`.
