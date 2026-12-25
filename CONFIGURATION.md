# Authway Configuration Guide

Complete guide for configuring Authway in different environments.

## Quick Start

### Development (Local)

The API is the only part with settings of its own; it reads a `.env` in the
directory it is started from. The example's values match `docker-compose.yml`.

```bash
cp apps/central/api/.env.example apps/central/api/.env

./start-dev.ps1          # Windows: the backing services, the API and both UIs
```

Elsewhere, start each part as the [README](./README.md#quick-start) shows. Then:

- Console: http://localhost:3000 (the password is `AUTHWAY_ADMIN_PASSWORD` of that `.env`)
- API: http://localhost:8080
- Mail sent by the API: http://localhost:8025 (MailHog)

The two UIs need no file: in development they call the API at
`http://localhost:8080`. Set `VITE_API_URL` to have them call another.

### Production

- **On your own server**: the [on-premises bundle](./deploy/onprem/README.md).
  Its `setup.sh` makes one `.env` with every secret generated.
- **In a cloud**: [docs/DEPLOYMENT.md](./docs/DEPLOYMENT.md). Settings are the
  container's environment variables, and passwords and keys its platform's
  secrets.

## Configuration Categories

### 🔴 Required (Must Configure)

These settings **MUST** be configured for the application to run:

| Variable | Description | Default | Production Requirement |
|----------|-------------|---------|----------------------|
| `AUTHWAY_DATABASE_HOST` | PostgreSQL host | `localhost` | Production DB host |
| `AUTHWAY_DATABASE_USER` | Database user | `authway` | Secure username |
| `AUTHWAY_DATABASE_NAME` | Database name | `authway` | Production DB name |
| `AUTHWAY_DATABASE_PASSWORD` | Database password | `authway` | **Strong password required** |

### 🟡 Required in Production

These have development defaults but **MUST** be changed for production:

| Variable | Description | Default | Production Requirement |
|----------|-------------|---------|----------------------|
| `AUTHWAY_ADMIN_PASSWORD` | Admin console password | `admin123` (the example `.env` sets another) | **At least 16 characters, not an example value** — the API refuses to start otherwise |
| `AUTHWAY_ADMIN_API_KEY` | Key for the management API | Generated in development | **Random key** — the API refuses to start without it |
| `AUTHWAY_TOTP_ENCRYPTION_KEY` | Encrypts stored two-factor secrets and provider credentials (AES-256-GCM) | None (plaintext, development only) | **Base64 of exactly 32 random bytes** — the API refuses to start without it |
| `AUTHWAY_HYDRA_TOKEN_HOOK_KEY` | The key the authorization server presents when it calls the token hook (comma-separated: every one is accepted, while it is being changed) | `local-development-token-hook-key` in development | **Random key**, the same as the authorization server's `OAUTH2_TOKEN_HOOK_AUTH_CONFIG_VALUE` — the API refuses to start without it: the authorization server would issue no token ([DEPLOYMENT.md](docs/DEPLOYMENT.md)) |
| `AUTHWAY_APP_ENVIRONMENT` | Environment name | `development` | **Must be `production`** |
| `AUTHWAY_DATABASE_SSL_MODE` | DB SSL mode | `disable` | **Must be `require`** |

### 🟢 Optional (Has Sensible Defaults)

These settings have sensible defaults and can be customized as needed:

| Variable | Description | Default |
|----------|-------------|---------|
| `AUTHWAY_APP_NAME` | Application name | `Authway` |
| `AUTHWAY_APP_PORT` | Server port | `8080` |
| `AUTHWAY_REDIS_ENABLED` | Keep sign-in state in Redis; `false` keeps it in the process, for one instance only | `true` |
| `AUTHWAY_REDIS_HOST` | Redis host — with Redis enabled, the API does not start without it | `localhost` |
| `AUTHWAY_REDIS_PORT` | Redis port | `6379` |
| `AUTHWAY_CORS_ALLOWED_ORIGINS` | CORS origins | `http://localhost:3000,...` |

### ⚪ Fully Optional

These features are disabled by default and optional:

| Variable | Description | Default |
|----------|-------------|---------|
| `AUTHWAY_GOOGLE_ENABLED` | Enable Google OAuth | `false` |
| `AUTHWAY_GITHUB_ENABLED` | Enable GitHub OAuth | `false` |
| `AUTHWAY_TENANT_SINGLE_TENANT_MODE` | Single tenant mode | `false` |

## Environment Variables Reference

### Application Settings

```bash
# Application identity and behavior
AUTHWAY_APP_NAME=Authway                    # Display name
AUTHWAY_APP_VERSION=1.0.0                   # Version number
AUTHWAY_APP_ENVIRONMENT=development         # development|staging|production
AUTHWAY_APP_PORT=8080                       # HTTP port
AUTHWAY_APP_BASE_URL=http://localhost:8080      # This API's own public URL (discovery `api_server`)
AUTHWAY_APP_FRONTEND_URL=http://localhost:3001  # The auth UI's public URL
AUTHWAY_APP_CONSOLE_URL=http://localhost:3000   # The console's public URL (optional; several, separated by commas)
```

Everything a person clicks is built from `FRONTEND_URL`: invitation accept,
magic link, email verification, password reset. Pointing those at the API
returns 404, and nothing else in the system notices — only the recipient of
the mail does. `BASE_URL` and `FRONTEND_URL` are the same only where one origin
serves both the API and the login UI (the on-premises bundle).

`CONSOLE_URL` is where the console is served; console accounts sign in to it
(see [Console accounts](docs/api/console-accounts.md)). Left empty, the console
signs in with the admin password only. A console served at more than one address
lists them all, separated by commas; each one's origin is admitted to the API
without being named in `AUTHWAY_CORS_ALLOWED_ORIGINS`.

### Passkeys

```bash
AUTHWAY_WEBAUTHN_RP_ID=      # Optional. Default: the host of AUTHWAY_APP_FRONTEND_URL
```

A passkey is bound to a relying party id: a domain, here the host of the login
UI (`auth.example.com`) unless this is set to a domain above it
(`example.com`). **Changing it, or moving the login UI to a host outside it,
makes every registered passkey stop working** — decide it before users register
passkeys. Passkeys are off (and their endpoints answer `404
passkeys_unavailable`) when the login UI is at an IP address, which cannot be a
relying party id, or when the id does not cover the login UI's host.

### Breached password check

```bash
AUTHWAY_BREACHED_PASSWORD_CHECK=false   # Default: false. true turns the check on
AUTHWAY_BREACHED_PASSWORD_API_URL=https://api.pwnedpasswords.com/range/
```

With the check on, a password that is being set — accepting an invitation,
changing a password, resetting it — is refused with `400 password_breached` when it is in a known data
breach. A password that is already set is not looked at again, and signing in
never calls the service. **Off by default: a deployment asks nobody outside
itself anything until you turn this on.**

The password never leaves the deployment. Its SHA-1 hash is looked up by the
first five characters only, and the service's answer — every hash that begins
that way — is compared here; answers are kept for an hour (in Redis when it is
on, otherwise in the process). `AUTHWAY_BREACHED_PASSWORD_API_URL` is the
address the five characters are appended to: the public Pwned Passwords range
API, or **a mirror inside your network for a deployment that cannot reach the
internet**. When the service cannot be reached (it times out after two seconds,
answers an error, answers something that is not a list, or eight calls to it are already
pending and none finishes in time) the password is accepted and a warning is logged: the check must not stop anyone from signing up
or recovering an account. `capabilities.breached_password_check` tells
applications whether it is on.

### Database Configuration

```bash
# PostgreSQL connection
AUTHWAY_DATABASE_HOST=localhost             # Database server host
AUTHWAY_DATABASE_PORT=5432                  # PostgreSQL port
AUTHWAY_DATABASE_USER=authway               # Database username
AUTHWAY_DATABASE_PASSWORD=authway           # Database password
AUTHWAY_DATABASE_NAME=authway               # Database name
AUTHWAY_DATABASE_SSL_MODE=disable           # disable|require|verify-ca|verify-full
```

### Redis Configuration

The API keeps short-lived sign-in state in Redis and, with it enabled, does
not start without it — see [Redis](docs/DEPLOYMENT.md#redis). A deployment
of one instance may set `AUTHWAY_REDIS_ENABLED=false` instead.

```bash
AUTHWAY_REDIS_HOST=localhost                # Redis server host
AUTHWAY_REDIS_PORT=6379                     # Redis port
AUTHWAY_REDIS_PASSWORD=                     # Redis password (if auth enabled)
AUTHWAY_REDIS_TLS_ENABLED=false             # true for a Redis that only speaks TLS
AUTHWAY_REDIS_DB=0                          # Redis database number (0-15)
AUTHWAY_REDIS_KEY_PREFIX=                   # this deployment's share of a Redis others use too
AUTHWAY_REDIS_CLUSTER=false                 # true for a Redis Cluster (keys sharded over nodes, MOVED)
```

`AUTHWAY_REDIS_KEY_PREFIX` puts every key the deployment reads or writes
under `<prefix>:`. Set it when two deployments share one Redis — it works
where only database 0 exists, as on a clustered or managed Redis. Up to 32
letters, digits, `.`, `_` or `-`; the API refuses to start on anything else.

Tokens are issued and signed by the authorization server, not by the API, so
the API has no token secrets or lifetimes to configure.

### Email Configuration

Mail — invitations, sign-in links, verification and password reset — goes
out through any SMTP server:

```bash
AUTHWAY_EMAIL_SMTP_HOST=smtp.example.com    # SMTP server (required outside development)
AUTHWAY_EMAIL_SMTP_PORT=587                 # 587 (submission), 465 (implicit TLS), 25, …
AUTHWAY_EMAIL_SMTP_SECURITY=                # empty: TLS on 465, STARTTLS elsewhere when offered
                                            # tls | starttls (required) | none
AUTHWAY_EMAIL_SMTP_USER=                    # empty: the server is not asked to authenticate
AUTHWAY_EMAIL_SMTP_PASSWORD=
AUTHWAY_EMAIL_FROM_EMAIL=noreply@authway.in # From address
AUTHWAY_EMAIL_FROM_NAME=Authway             # From display name
```

- Each message has a plain-text and an HTML part, and a subject encoded for
  any language (RFC 2047).
- Credentials are only sent over TLS, or to a server on the same host.
- A send the server defers (4xx) or that cannot reach the server is tried
  again after 5 seconds, 30 seconds and 2 minutes; a refusal (5xx) is not.
- Outside development the API does not start with the mail server left at
  `localhost`: every emailed link would fail at its first send.
- For local development, point it at a mail capture such as MailHog
  (`localhost:1025`, which offers no TLS — auto mode sends in the clear).

Optionally, a [Sendway](https://github.com/iyulab/Sendway) deployment can
send the mail instead (`AUTHWAY_EMAIL_USE_SENDWAY=true`,
`AUTHWAY_EMAIL_SENDWAY_BASE_URL`, `AUTHWAY_EMAIL_SENDWAY_API_KEY`) — it adds
idempotent, asynchronous acceptance on top of what SMTP gives.

### Admin Console

```bash
# Admin access credentials
AUTHWAY_ADMIN_PASSWORD=admin123             # Admin console password
AUTHWAY_ADMIN_API_KEY=                      # Management API key (required outside development)
AUTHWAY_TOTP_ENCRYPTION_KEY=                # At-rest encryption key (required outside development)
AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS=      # Keys it replaced, only while changing it (see below)
```

## Configuration Validation

Authway validates configuration on startup and will **fail to start** if:

1. **Missing Required Settings**: Database host, user, or name is empty
2. **Production Security Issues**: Using default secrets in production environment
3. **Invalid Configuration**: Malformed values or conflicting settings

## Generating Secrets

### Admin API Key (32 bytes hex)

```bash
# Linux/Mac
openssl rand -hex 32

# Windows (PowerShell 7+)
[Convert]::ToHexString([System.Security.Cryptography.RandomNumberGenerator]::GetBytes(32)).ToLower()
```

### At-Rest Encryption Key (32 bytes, base64)

```bash
# Linux/Mac
openssl rand -base64 32

# Windows (PowerShell 7+)
[Convert]::ToBase64String([System.Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
```

Replacing this key outright makes everything encrypted under the old one
unreadable — two-factor enrollments and stored provider credentials. Change it
in two steps instead:

1. Set the new key as `AUTHWAY_TOTP_ENCRYPTION_KEY` and the old one as
   `AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS` (comma-separated if there is more
   than one), and restart. The API reads values sealed with either key, and
   at startup seals everything again with the new key. Its log says how many
   values it resealed and how many no configured key could read.
2. Once a startup logs nothing resealed and nothing unreadable, remove
   `AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS` and restart.

After step 2 the old key opens nothing the database holds. Backups taken
before step 1 are still sealed with it.

### Where secrets live in a deployment

Pass passwords and keys to the container as secrets of your platform (for
example Container Apps secrets referenced with `secretref:`, or a Kubernetes
Secret), not as plain environment values. A plain value is part of the app
definition: anyone who can read the app can read it, and its revision history
keeps every past value.

## Docker Compose Configuration

`docker-compose.yml` provides Postgres, Redis, MailHog and Hydra for
development. The API and the UIs run natively, so the API's environment comes
from `apps/central/api/.env` (or the shell), not from compose:

```bash
docker compose up -d

# Override for a single run
cd apps/central/api
AUTHWAY_ADMIN_PASSWORD=mypassword go run ./cmd/
```

## Production Deployment

### Security Checklist

- [ ] **Secrets**: Changed ALL default passwords and secrets
- [ ] **Keys**: Generated a unique admin API key and at-rest encryption key
- [ ] **Secret storage**: Passwords and keys passed as platform secrets, not plain environment values
- [ ] **Admin**: Set strong password (20+ characters)
- [ ] **Database**: Enabled SSL (`ssl_mode=require`)
- [ ] **HTTPS**: Using HTTPS for all URLs
- [ ] **CORS**: Restricted to specific production domains
- [ ] **SMTP**: Configured production email service

### Infrastructure Checklist

- [ ] **Database**: Production PostgreSQL with automated backups
- [ ] **Redis**: Production instance or cluster for HA
- [ ] **SSL/TLS**: Valid certificates installed
- [ ] **Monitoring**: Application logging and alerts configured
- [ ] **Backups**: Daily automated backups verified

## Troubleshooting

### Configuration Not Loading

**Problem**: Environment variables not being read

**Solution**:
1. Check that `.env` is in the directory the API is started from (`apps/central/api`)
2. Verify environment variable names start with `AUTHWAY_`
3. Restart the application after changing `.env`

### Database Connection Failed

**Problem**: Cannot connect to PostgreSQL

**Solution**:
1. Verify database is running: `docker ps` or `pg_isready`
2. Check host/port/credentials in configuration
3. Ensure database name exists
4. Check SSL mode matches server configuration

### Admin Console Login Failed

**Problem**: Admin password not working

**Solution**:
1. Check `AUTHWAY_ADMIN_PASSWORD` is set in `.env`
2. Restart backend after changing password
3. Without that setting the development password is `admin123`; outside development it must be set

## Support

For configuration help:
- Documentation: [https://docs.authway.in](https://docs.authway.in)
- GitHub Issues: [https://github.com/iyulab/authway/issues](https://github.com/iyulab/authway/issues)
