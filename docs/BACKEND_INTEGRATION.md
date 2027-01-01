# Backend Integration Guide

Complete guide for integrating Authway authentication into backend APIs (ASP.NET, Node.js, Go, etc.)

---

## Overview

Authway uses a **dual-endpoint architecture** where frontend and backend components connect to different endpoints:

| Component | Endpoint | Purpose |
|-----------|----------|---------|
| **Frontend** (SDK) | Authway API (`http://localhost:8080`) | Sign-in; the SDK discovers the OAuth server from it |
| **Backend** (API) | Ory Hydra (`http://localhost:4444`) | JWT token validation — **requires `access_token_strategy: "jwt"` on the client, see below** |

```
┌─────────────┐
│  Frontend   │  @authway/react or @authway/client
│   (SPA)     │  → Authway API (8080) → OAuth server for login
└─────────────┘  → Sends Bearer token to API
      │
      ↓ Authorization: Bearer {token}
┌─────────────┐
│  Backend    │  ASP.NET, Node.js, Go, etc.
│   (API)     │  → Hydra (4444) for JWT validation
└─────────────┘
      │
      ▼ Validates token via OIDC Discovery
 ┌─────────┐
 │  Hydra  │  OAuth 2.0 Server
 └─────────┘  /.well-known/openid-configuration
```

---

## ⚠️ Prerequisite: your client must issue JWT access tokens

**Read this before wiring any resource server.** Authway issues **opaque** access
tokens by default (`ory_at_…`, two segments — not a JWT). An opaque token carries
no claims and no signature a resource server can check, so the JWKS/OIDC-discovery
setup described below **will reject every token** until the calling client is
switched to the JWT format.

Opt the client in per client — there is no need to change the format for
everyone. For an application that signs users in and calls your API with
their token:

```bash
curl -X POST http://localhost:8080/api/v1/clients \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "YOUR_TENANT_ID",
    "name": "Web App",
    "public": true,
    "redirect_uris": ["https://app.example.com/"],
    "allowed_origins": ["https://app.example.com"],
    "grant_types": ["authorization_code", "refresh_token"],
    "scopes": ["openid", "profile", "email"],
    "access_token_strategy": "jwt",
    "audience": ["api"]
  }'
```

A service that calls your API on its own behalf is registered the same way,
with `"public": false` and `"grant_types": ["client_credentials"]`.

`audience` names the API the client's tokens are for — the identifier your API
validates `aud` against (`"api"` in the examples below). A client registered
for none gets tokens with an empty `aud`, which an API that checks its audience
refuses. A client gets its registered audience in every access token — one
that signs users in and a machine-to-machine client alike; a token request
that names some of them (`audience` parameter) gets those only. See
[client management](api/client-management.md#clients-whose-tokens-go-to-an-api-audience).

A client may name them with the standard `resource` parameter instead
(RFC 8707 resource indicators, which MCP clients send). Each value must be one
of the client's registered audiences written exactly — `https://api.example`
and `https://api.example/` are different — and an absolute URI; anything else
is refused with `invalid_target`. Named at the authorization request, it fixes
the `aud` of every token of that sign-in, refreshed ones included; a code
exchange or refresh that sends `resource` must name the same resource servers.
Getting it wrong can cost the sign-in: such a code exchange, or such a refresh
by a client with credentials, may spend the code or the refresh token and hand
over no token. Send the values the authorization request sent, or none.

Existing clients can be switched with `PUT /api/v1/clients/{id}`
(`"access_token_strategy": "jwt"`), or in the Admin Console under
**Access Token Format**. Sending `""` clears the setting and returns the client to
the deployment-wide default.

**The trade-off is real**: a JWT is validated offline, so it stays valid until it
expires — signing the user out or deleting the account does not reach a token
your API has already been handed. Opt in for the clients whose tokens an API of
yours receives, and keep access tokens short-lived where that matters.

**When an API must know at once** that a user signed out or an account was
deleted, it asks about each token instead of trusting it until it expires
(token introspection, RFC 7662):

```bash
curl -u "$CLIENT_ID:$CLIENT_SECRET" -d "token=$ACCESS_TOKEN"   https://<authway-api>/api/v1/oauth2/introspect
# → {"active": true, "sub": "…", "client_id": "…", "scope": "openid …", "exp": …,
#    "tenant_id": "…", "email": "…", "name": "…", "auth_time": …}
# → {"active": false}      once the token is expired, revoked, or not yours to ask about
```

- The API authenticates as a **confidential client of the same tenant** (register
  one with `client_credentials` for the API itself), with HTTP Basic or with
  `client_id`/`client_secret` in the form. It is told about tokens issued to
  clients of its own tenant only.
- It works for opaque and JWT tokens alike. Standard middleware does this for
  you (ASP.NET `AddOAuth2Introspection`, Spring `opaqueToken()`), pointed at
  the URL above.
- `active: false` is the only answer for a token that is not good; a `503`
  means the provider could not check just now — do not treat that as a logout.
- Every request costs a call to the provider. Cache an `active: true` answer
  for a few seconds if your API is busy; the price is being that many seconds
  late to notice a logout.
- `GET /api/v1/capabilities` says `token_introspection: true` where it is offered.

A client whose tokens an API validates **offline** needs
`access_token_strategy: "jwt"`; an opaque token can only be introspected.

What a JWT access token contains, and how to verify one knowing only the
issuer, is part of the contract — the *resource server profile*
([`JwtAccessToken`](../packages/contract/openapi.yaml)) — and is the same from
every Authway provider.

Verify which format you got:

```bash
# 3 segments (xxx.yyy.zzz) = JWT.  Starts with ory_at_ = opaque.
echo "$ACCESS_TOKEN" | awk -F. '{print NF" segments"}'
```

### Where the claims are

Registered claims (`sub`, `iss`, `aud`, `exp`, `iat`, `client_id`, and the
granted scopes as the space-separated string `scope`) are top-level, and so
are **Authway's own claims**:

| Claim | Meaning |
|-------|---------|
| `tenant_id` | The tenant the user belongs to |
| `email`, `name` | The user's address and display name |
| `auth_time` | Unix time the user last signed in — unchanged by refreshing the token or reusing an open session |
| `amr` | How the user signed in, as in the ID token below. Where `capabilities` says `access_evaluation` |
| `roles` | The user's [roles in your application](api/application-roles.md), when the scope `roles` was granted and the token is for your own resource servers only |

```json
{
  "sub": "b1e2…",
  "client_id": "my_app",
  "exp": 1770000000,
  "tenant_id": "662667c1…",
  "email": "u@example.com",
  "name": "U",
  "auth_time": 1769996400,
  "amr": ["pwd", "otp", "mfa"]
}
```

Read them at the top level. That is what the contract
([`TokenClaims`](../packages/contract/openapi.yaml)) describes, and it is the
same from every Authway provider.

The **ID token** is for the application the user signed in to, and says of them
what it asked for: `email` and `email_verified` with the scope `email`, `name`
with `profile`. `userinfo` answers the same. An access token always carries
`email` and `name`. The ID token's `amr` is there from every provider — how the user signed in: `pwd` (password), `otp`
(authenticator code), `mfa` (more than one factor), `email` (emailed link),
`fed` (another identity provider). An application that requires a second
factor checks for `mfa` in `amr`; one that requires a recent sign-in asks for
it with `max_age` and checks `auth_time`.

These are the claims Authway vouches for. Any other claim in a token was
stored for the user by the tenant's administrator or backend
([claims API](api/claims.md)); Authway carries it and does not vouch for what
it means.

The token also carries an `ext` object repeating its session claims — that is
how this provider's authorization server (Ory Hydra) shapes tokens, and how the
introspection endpoint answers. Do not write code against `ext` for the claims
above.

**Your own custom claims** (set through the claims API) are a different
matter: they appear under `ext` only, unless the deployment lists their names
in `HYDRA_ALLOWED_TOP_LEVEL_CLAIMS` (comma separated), which mirrors them to
the top level as well. Claim names are your service's domain vocabulary, so
they live in deployment configuration, never in Authway's code.

Whichever claims you read, decode a real token and look before writing the
mapping code.

### A client's own token

A service that calls your API on its own behalf (`client_credentials`) gets a
token about itself, verified the same way — issuer, keys, your identifier in
`aud`. Its `sub` is the client's `client_id`, it carries the client's
`tenant_id`, and none of a user's claims (`email`, `name`, `auth_time`):

```json
{
  "sub": "orders-backend",
  "client_id": "orders-backend",
  "aud": ["api"],
  "scope": "",
  "tenant_id": "662667c1…"
}
```

- **Tell it from a user's token by `sub` = `client_id`.** A `client_id` never
  has the form of a user's id, so the two cannot be confused.
- **Check `tenant_id` when your API serves one tenant.** `aud` says the token is
  for your API, not whose client asked: clients of different tenants may be
  registered for the same audience.
- Its `scope` holds the scopes the token request named (`scope` parameter),
  among those the client is registered for — none when it names none.

The contract describes it as
[`JwtClientAccessToken`](../packages/contract/openapi.yaml).

---

## Signing users in to a server-side web app

The sections below are about **APIs** that receive a bearer token. A web
application that renders pages on the server is a different role — a *relying
party*: the browser signs in at Authway, and the application keeps its own
session. [`samples/asp-sample`](../samples/asp-sample) is a complete, small
ASP.NET Core example; what it does applies to any server framework.

- **Configure from discovery.** Give your OpenID Connect library the issuer
  (the `issuer` of the deployment's `/.well-known/openid-configuration`) and
  let it find every endpoint. Do not hard-code endpoint paths.
- **Register a confidential client** (`"public": false`) with the
  application's callback as a `redirect_uri` and its signed-out callback as a
  `post_logout_redirect_uri`. Keep the secret out of tracked files.
- **Use the authorization code flow with PKCE, and leave `state` and `nonce`
  checking on.** Authway returns both; a library that validates them needs no
  special configuration.
- **Identify the user by `iss` + `sub`, never by `email`.** A tenant may let
  people [change their address](api/account.md#8-changing-the-address), and an
  address one person left can later be another's. `sub` is the user's id in Authway,
  stable for the life of the account. Do not look users up by `email`.
- **Open your own session from your own user record.** Find (or create) your
  user for that `iss` + `sub`, and sign in a principal built from your record.
  Do not copy the ID token's claims into the session wholesale: roles and
  permissions in your application are your application's decision. If you do
  read a claim from the token — `tenant_id`, `email_verified`, or one your
  backend stores through the [claims API](api/claims.md) — read that one claim
  by name.
- **Keep tokens out of the session cookie** unless you call an API for the
  user; then keep them server-side. The ID token alone is enough to sign out.
- **Sign out at both ends**: end your session, then send the browser to the
  provider's `end_session_endpoint` with `id_token_hint` and your
  `post_logout_redirect_uri`.

---

## ASP.NET Integration

### 1. Install NuGet Packages

```bash
dotnet add package Microsoft.AspNetCore.Authentication.JwtBearer
```

### 2. Configure appsettings.json

**Development (appsettings.Development.json)**:
```json
{
  "Authway": {
    "Authority": "http://localhost:4444",
    "Audience": "api"
  },
  "Cors": {
    "AllowedOrigins": ["http://localhost:5173", "http://localhost:3000"]
  }
}
```

**Production (appsettings.Production.json)**:
```json
{
  "Authway": {
    "Authority": "https://oauth.authway.in",
    "Audience": "api"
  },
  "Cors": {
    "AllowedOrigins": ["https://yourdomain.com"]
  }
}
```

### 3. Configure Authentication (Program.cs)

```csharp
using Microsoft.AspNetCore.Authentication.JwtBearer;
using Microsoft.IdentityModel.Tokens;

var builder = WebApplication.CreateBuilder(args);

// Add Authentication
builder.Services.AddAuthentication(JwtBearerDefaults.AuthenticationScheme)
    .AddJwtBearer(options =>
    {
        // ✅ Use the OAuth server (issuer), not the Authway API
        var authority = builder.Configuration["Authway:Authority"];
        if (!string.IsNullOrEmpty(authority))
        {
            options.Authority = authority;  // http://localhost:4444 or https://oauth.authway.in
            options.Audience = builder.Configuration["Authway:Audience"] ?? "api";
            options.RequireHttpsMetadata = !builder.Environment.IsDevelopment();

            options.TokenValidationParameters = new TokenValidationParameters
            {
                ValidateIssuer = true,
                ValidIssuer = authority,
                ValidateAudience = true,  // ✅ Required in production
                ValidAudience = builder.Configuration["Authway:Audience"] ?? "api",
                ValidateLifetime = true,
                ClockSkew = TimeSpan.FromMinutes(5)  // Allow 5 min clock skew
            };
        }

        // Optional: Add event handlers for debugging
        options.Events = new JwtBearerEvents
        {
            OnAuthenticationFailed = context =>
            {
                var logger = context.HttpContext.RequestServices
                    .GetRequiredService<ILogger<Program>>();
                logger.LogWarning("JWT authentication failed: {Error}",
                    context.Exception?.Message);
                return Task.CompletedTask;
            }
        };
    });

// Add Authorization
builder.Services.AddAuthorization();

// Add CORS
var corsOrigins = builder.Configuration
    .GetSection("Cors:AllowedOrigins")
    .Get<string[]>() ?? new[] { "http://localhost:5173" };

builder.Services.AddCors(options =>
{
    options.AddDefaultPolicy(policy =>
    {
        policy.WithOrigins(corsOrigins)
              .AllowAnyMethod()
              .AllowAnyHeader()
              .AllowCredentials();
    });
});

builder.Services.AddControllers();

var app = builder.Build();

// Configure middleware
app.UseCors();
app.UseAuthentication();
app.UseAuthorization();

app.MapControllers();

app.Run();
```

### 4. Create Protected Endpoints

```csharp
using Microsoft.AspNetCore.Authorization;
using Microsoft.AspNetCore.Mvc;

[ApiController]
[Route("api/[controller]")]
public class UsersController : ControllerBase
{
    [HttpGet("me")]
    [Authorize]  // Requires valid JWT token
    public IActionResult GetCurrentUser()
    {
        var userId = User.FindFirst("sub")?.Value;
        var email = User.FindFirst("email")?.Value;
        var name = User.FindFirst("name")?.Value;

        return Ok(new
        {
            id = userId,
            email = email,
            name = name,
            claims = User.Claims.Select(c => new { c.Type, c.Value })
        });
    }

    [HttpGet("public")]
    public IActionResult GetPublicData()
    {
        return Ok(new { message = "This is public data" });
    }
}
```

### 5. Calling the administration API

A .NET backend that registers applications, invites users, stores claims or receives
webhooks can use `Authway.Client` ([clients/csharp](../clients/csharp/README.md)): it reads
refusals as problem details and verifies Standard Webhooks deliveries. Signing users in
and validating tokens stay with the ASP.NET handlers above.

---

## Node.js Integration

### 1. Install Dependencies

```bash
npm install express express-jwt jwks-rsa cors
```

### 2. Configure Express Server

```javascript
const express = require('express');
const { expressjwt: jwt } = require('express-jwt');
const jwksRsa = require('jwks-rsa');
const cors = require('cors');

const app = express();

// CORS configuration
app.use(cors({
  origin: process.env.FRONTEND_URL || 'http://localhost:5173',
  credentials: true
}));

// JWT validation middleware
const checkJwt = jwt({
  secret: jwksRsa.expressJwtSecret({
    cache: true,
    rateLimit: true,
    jwksRequestsPerMinute: 5,
    jwksUri: `${process.env.AUTHWAY_AUTHORITY || 'http://localhost:4444'}/.well-known/jwks.json`
  }),

  // Validate audience and issuer
  audience: process.env.AUTHWAY_AUDIENCE || 'api',
  issuer: process.env.AUTHWAY_AUTHORITY || 'http://localhost:4444',
  algorithms: ['RS256']
});

// Public endpoint
app.get('/api/public', (req, res) => {
  res.json({ message: 'This is public data' });
});

// Protected endpoint
app.get('/api/me', checkJwt, (req, res) => {
  res.json({
    id: req.auth.sub,
    email: req.auth.email,
    name: req.auth.name,
    claims: req.auth
  });
});

// Error handling
app.use((err, req, res, next) => {
  if (err.name === 'UnauthorizedError') {
    res.status(401).json({ error: 'Invalid token' });
  } else {
    next(err);
  }
});

const PORT = process.env.PORT || 8080;
app.listen(PORT, () => {
  console.log(`Server running on port ${PORT}`);
});
```

### 3. Environment Variables (.env)

```bash
# Development
AUTHWAY_AUTHORITY=http://localhost:4444
AUTHWAY_AUDIENCE=api
FRONTEND_URL=http://localhost:5173
PORT=8080

# Production
# AUTHWAY_AUTHORITY=https://oauth.authway.in
# AUTHWAY_AUDIENCE=api
# FRONTEND_URL=https://yourdomain.com
```

---

## Go Integration

### 1. Install Dependencies

```bash
go get github.com/golang-jwt/jwt/v5
go get github.com/lestrrat-go/jwx/v2/jwk
```

### 2. Create JWT Middleware

```go
package main

import (
    "context"
    "fmt"
    "net/http"
    "strings"
    "time"

    "github.com/golang-jwt/jwt/v5"
    "github.com/lestrrat-go/jwx/v2/jwk"
)

type JWTMiddleware struct {
    jwksURL  string
    audience string
    issuer   string
}

func NewJWTMiddleware(authority, audience string) *JWTMiddleware {
    return &JWTMiddleware{
        jwksURL:  fmt.Sprintf("%s/.well-known/jwks.json", authority),
        audience: audience,
        issuer:   authority,
    }
}

func (m *JWTMiddleware) Validate(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        authHeader := r.Header.Get("Authorization")
        if authHeader == "" {
            http.Error(w, "Missing authorization header", http.StatusUnauthorized)
            return
        }

        tokenString := strings.TrimPrefix(authHeader, "Bearer ")

        // Parse token
        token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
            // Fetch JWKS
            ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
            defer cancel()

            set, err := jwk.Fetch(ctx, m.jwksURL)
            if err != nil {
                return nil, err
            }

            keyID, ok := token.Header["kid"].(string)
            if !ok {
                return nil, fmt.Errorf("missing kid in token header")
            }

            key, ok := set.LookupKeyID(keyID)
            if !ok {
                return nil, fmt.Errorf("key not found")
            }

            var rawKey interface{}
            if err := key.Raw(&rawKey); err != nil {
                return nil, err
            }

            return rawKey, nil
        })

        if err != nil || !token.Valid {
            http.Error(w, "Invalid token", http.StatusUnauthorized)
            return
        }

        // Validate claims
        claims, ok := token.Claims.(jwt.MapClaims)
        if !ok {
            http.Error(w, "Invalid claims", http.StatusUnauthorized)
            return
        }

        // Check audience
        aud, ok := claims["aud"].([]interface{})
        if !ok || len(aud) == 0 || aud[0].(string) != m.audience {
            http.Error(w, "Invalid audience", http.StatusUnauthorized)
            return
        }

        // Check issuer
        iss, ok := claims["iss"].(string)
        if !ok || iss != m.issuer {
            http.Error(w, "Invalid issuer", http.StatusUnauthorized)
            return
        }

        // Add claims to context
        ctx := context.WithValue(r.Context(), "claims", claims)
        next.ServeHTTP(w, r.WithContext(ctx))
    })
}
```

### 3. Use Middleware

```go
package main

import (
    "encoding/json"
    "net/http"
    "os"
)

func main() {
    authority := os.Getenv("AUTHWAY_AUTHORITY")
    if authority == "" {
        authority = "http://localhost:4444"
    }

    audience := os.Getenv("AUTHWAY_AUDIENCE")
    if audience == "" {
        audience = "api"
    }

    jwtMiddleware := NewJWTMiddleware(authority, audience)

    // Public endpoint
    http.HandleFunc("/api/public", func(w http.ResponseWriter, r *http.Request) {
        json.NewEncoder(w).Encode(map[string]string{
            "message": "This is public data",
        })
    })

    // Protected endpoint
    http.Handle("/api/me", jwtMiddleware.Validate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        claims := r.Context().Value("claims").(jwt.MapClaims)

        json.NewEncoder(w).Encode(map[string]interface{}{
            "id":     claims["sub"],
            "email":  claims["email"],
            "name":   claims["name"],
            "claims": claims,
        })
    })))

    http.ListenAndServe(":8080", nil)
}
```

---

## Logout Flow Integration

### Frontend Logout Implementation

```typescript
// @authway/client
await client.logout({
  returnTo: 'https://yourdomain.com'  // must be one of the client's post_logout_redirect_uris
})

// @authway/react
const { logout } = useAuth()
await logout({ returnTo: 'https://yourdomain.com' })
```

### Where Logout Can Return To

`returnTo` (sent as `post_logout_redirect_uri`) must exactly match one of the
client's registered `post_logout_redirect_uris`; the authorization server checks
it before the logout starts and sends the browser there afterwards. Without
`returnTo`, the browser lands on the authorization server's default page.

```json
{
  "client_id": "your-client-id",
  "post_logout_redirect_uris": [
    "https://yourdomain.com",
    "https://yourdomain.com/signout-callback"
  ]
}
```

When a client is created without `post_logout_redirect_uris`, its
`redirect_uris` are used. Wildcard patterns are not supported — register each
address, including each local development port.

### Backend Session Management

While Authway handles OAuth logout, your backend may need additional cleanup:

```csharp
// ASP.NET
app.MapPost("/api/auth/logout", async (HttpContext context) =>
{
    // Clear backend session/cookies if any
    await context.SignOutAsync(CookieAuthenticationDefaults.AuthenticationScheme);

    return Results.Ok(new { message = "Logged out successfully" });
});
```

```javascript
// Node.js Express
app.post('/api/auth/logout', (req, res) => {
  // Clear session if using express-session
  req.session.destroy()

  res.json({ message: 'Logged out successfully' })
})
```

---

## Common Issues & Solutions

### Issue 1: "Unable to obtain configuration" from the Authway API

**Error**:
```
IDX20803: Unable to obtain configuration from:
'http://localhost:8080/.well-known/openid-configuration'
```

**Cause**: Using the Authway API URL as Authority. (Where the API serves the
provider's metadata, the library instead reports that the document's issuer
does not match the Authority — the same mistake.)

**Solution**: Use Hydra OAuth endpoint instead

```diff
- options.Authority = "http://localhost:8080";  // ❌ Authway API
+ options.Authority = "http://localhost:4444";  // ✅ Hydra
```

### Issue 2: "Audience validation failed"

**Error**:
```
IDX10214: Audience validation failed. Audiences: 'xxx'.
Did not match: validationParameters.ValidAudience
```

**Cause**: The client that obtained the token is not registered for your API,
so the token's `aud` is empty (or names another API).

**Solution**: Put your API's identifier in the client's `audience` — the same
value your API validates against:

```bash
curl -X PUT http://localhost:8080/api/v1/clients/<client id> \
  -H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{ "audience": ["api"] }'
```

Tokens issued after that carry it; the application's authorization request
does not change. See [client management](api/client-management.md#clients-whose-tokens-go-to-an-api-audience).
Do not turn audience validation off: it is what keeps another application's
token out of your API.

### Issue 3: CORS errors

**Error**:
```
Access to fetch at 'https://api.example.com' from origin 'https://app.example.com'
has been blocked by CORS policy
```

**Solution**: Configure CORS to allow frontend origin

```csharp
// ASP.NET
builder.Services.AddCors(options =>
{
    options.AddDefaultPolicy(policy =>
    {
        policy.WithOrigins("https://app.example.com")
              .AllowAnyMethod()
              .AllowAnyHeader()
              .AllowCredentials();
    });
});
```

---

## Testing

### 1. Get Access Token

Use frontend to login and get access token, or use curl:

```bash
# Login via Authway (returns authorization code)
curl "http://localhost:4444/oauth2/auth?client_id=your-client-id&response_type=code&redirect_uri=http://localhost:3000&scope=openid%20profile%20email&audience=api"

# Exchange code for token, at the token_endpoint discovery names
curl -X POST "http://localhost:8080/oauth2/token" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -d "grant_type=authorization_code&code=YOUR_CODE&redirect_uri=http://localhost:3000&client_id=your-client-id&code_verifier=YOUR_VERIFIER"
```

### 2. Test Protected Endpoint

```bash
curl -H "Authorization: Bearer YOUR_ACCESS_TOKEN" \
  http://localhost:8080/api/me
```

### 3. Verify Token Claims

```bash
# Decode JWT (use jwt.io or jq)
echo "YOUR_ACCESS_TOKEN" | cut -d '.' -f 2 | base64 -d | jq
```

Expected claims:
```json
{
  "iss": "http://localhost:4444",
  "sub": "user-id",
  "aud": ["api"],
  "exp": 1234567890,
  "iat": 1234567890,
  "email": "user@example.com",
  "name": "User Name"
}
```

---

## Security Best Practices

### 1. Always Validate Audience

```csharp
// ✅ Required in production
ValidateAudience = true,
ValidAudience = "api"
```

### 2. Use HTTPS in Production

```csharp
// ✅ Enforce HTTPS
options.RequireHttpsMetadata = !builder.Environment.IsDevelopment();
```

### 3. Configure Clock Skew

```csharp
// Allow 5 minutes clock skew between servers
ClockSkew = TimeSpan.FromMinutes(5)
```

### 4. Implement Rate Limiting

```csharp
// ASP.NET
builder.Services.AddRateLimiter(options =>
{
    options.GlobalLimiter = PartitionedRateLimiter.Create<HttpContext, string>(context =>
        RateLimitPartition.GetFixedWindowLimiter(
            partitionKey: context.User.Identity?.Name ?? context.Request.Headers.Host.ToString(),
            factory: _ => new FixedWindowRateLimiterOptions
            {
                PermitLimit = 100,
                Window = TimeSpan.FromMinutes(1)
            }));
});
```

### 5. Log Authentication Failures

```csharp
options.Events = new JwtBearerEvents
{
    OnAuthenticationFailed = context =>
    {
        var logger = context.HttpContext.RequestServices
            .GetRequiredService<ILogger<Program>>();
        logger.LogWarning("Authentication failed: {Error}", context.Exception?.Message);
        return Task.CompletedTask;
    }
};
```

---

## Production Deployment Checklist

- [ ] Use HTTPS (`RequireHttpsMetadata = true`)
- [ ] Set correct Authority URL (`https://oauth.authway.in`)
- [ ] Enable audience validation (`ValidateAudience = true`)
- [ ] Configure CORS with specific origins (not `*`)
- [ ] Implement rate limiting
- [ ] Add authentication logging
- [ ] Set appropriate clock skew (5-10 minutes max)
- [ ] Use environment variables for secrets
- [ ] Configure token expiration policies
- [ ] Test with production Authway endpoints

---

## Next Steps

- **[OAuth Best Practices](./FEATURES.md#oauth--jwt-best-practices)** - Security guidelines
- **[Client Registration](./SETUP.md#client-registration)** - Register OAuth clients
- **[SDK Reference](./SDK_REFERENCE.md)** - Frontend integration
- **[Samples](../samples/)** - Working examples

---

## Support

- **Issues**: [GitHub Issues](https://github.com/iyulab/authway/issues)
- **Documentation**: [https://github.com/iyulab/authway/docs](README.md)
