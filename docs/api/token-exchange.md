# Calling another API for the person who is using your service

Your service **A** is called with a person's access token and needs data of
another API, **B**, with what that person may see. Passing the token on does not
work and should not: it is for A, and B accepts only tokens for B. A exchanges it
at the token endpoint for one that B accepts (RFC 8693), whose subject is still the
person and whose actor is A.

`capabilities.access_token_exchange` is `true` where this is offered.

| What you have | What to use |
|---|---|
| The person is calling your service now | this page |
| The person is away, or you run on a schedule | [delegation](delegation.md): the person grants it once |
| Your application signs the person in itself and calls B directly | ask for a token for B at the sign-in (`resource`), no exchange |

## 1. Register the client

An administrator registers A's backend, or adds to its registration:

```http
POST /api/v1/clients
Authorization: Bearer <admin key>

{
  "tenant_id": "…",
  "name": "Service A, backend",
  "public": false,
  "grant_types": ["urn:ietf:params:oauth:grant-type:token-exchange"],
  "scopes": ["openid", "profile", "email"],
  "exchanges_tokens_for": ["https://a.example.com"],
  "audience": ["https://b.example.com"]
}
```

- `exchanges_tokens_for` — what A is: the `aud` of the tokens it is called with. A
  token for anything else is not exchanged, whoever holds it.
- `audience` — where A may go: the APIs it gets tokens for.

People are not asked, so only an administrator says this. Service credentials and
agents cannot: what they register never has it, whatever the request says. An
administrator cannot add it to a client registered with a service credential, by an
agent or from a metadata document either (`400 exchanges_tokens_for_not_allowed`) —
whoever registered it may replace its secret. Which clients those are is known for the
ones registered since 0.21; look at who holds the secret of an older one first.

## 2. Exchange the token

```http
POST {token_endpoint}
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=<the access token A was called with>
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&audience=https://b.example.com
&client_id=<client_id>&client_secret=<client_secret>
&scope=profile                           (optional)
```

The answer is that of [delegation](delegation.md#3-exchange-the-handle): an access
token for at most five minutes and no refresh token. Exchange again when you need
another; do not keep it longer than the request you are answering.

| Error | When |
|---|---|
| `invalid_client` | the client's authentication fails |
| `unauthorized_client` | the client has no `exchanges_tokens_for`, or not the grant |
| `invalid_request` | no `audience` or more than one, an `actor_token`, or another `requested_token_type` |
| `invalid_grant` | the token ended, is not for A, is not a person's, or was exchanged already; the person signed out or is suspended |
| `invalid_target` | an `audience` the client is not registered for |
| `invalid_scope` | a scope that the person's token or the client does not have, or none in common |

On `invalid_grant` answer your caller `401`: they sign in again.

## 3. At B

B validates the token as any other: issuer, signature, expiry, and that `aud`
**contains** its identifier. Then `sub` is the person, and B decides what they see as
always. `act.sub` is the service that asks: B may refuse a service it does not know,
or write it down.

The token says nothing of how the person signed in (`auth_time`, `amr`) and none of
their roles. An API that leaves its roles to Authway asks for them
([application-roles.md](application-roles.md)).

When the person signs out or is suspended, no more tokens are exchanged. One
exchanged before lasts until its five minutes are over.
