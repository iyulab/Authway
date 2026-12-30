# Authway on your own host

One host with Docker (Compose v2) runs the whole of Authway from images — the
same images the hosted service runs — with no access to the internet needed.

| Container | Role |
|---|---|
| `web` | The one address users and applications reach (TLS): the login UI at `/`, the console at `/console/`, and the routes to the two below |
| `api` | The Authway API — sign-in flows, administration, token endpoint |
| `hydra` | The OAuth 2.0 / OpenID Connect authorization server (Ory Hydra) |
| `postgres` | Storage. Hydra and the API share one database |
| `hydra-migrate` | Runs once at start: the authorization server's schema |

Only `web` publishes ports (80, 443).

Sign-in state that lasts minutes — a challenge between two sign-in steps, a
state value between a redirect and its callback, rate-limit counters — is
kept in the API's process, which suits the one API container here; a
restart drops only the sign-ins in progress. With `COMPOSE_PROFILES=redis`
and `AUTHWAY_REDIS_ENABLED=true` in `.env` it is kept in a `redis` container
instead. Running more than one API container needs Redis.

## Install

From a bundle made with `deploy/onprem/pack.sh` (or this directory, after
running it with `--no-images` and building the images yourself):

```sh
docker load -i images.tar        # skip where the host can pull the images
sh setup.sh                      # creates .env with every secret generated
vi .env                          # AUTHWAY_DOMAIN, AUTHWAY_TLS, mail
docker compose up -d
```

Where the host can reach GitHub's registry, it can pull a released version
instead of loading `images.tar` — name it in `.env`:

```sh
AUTHWAY_API_IMAGE=ghcr.io/iyulab/authway-api:0.20.0
AUTHWAY_WEB_IMAGE=ghcr.io/iyulab/authway-web:0.20.0
```

The images are published for each product version (`v<version>` tags,
CHANGELOG's sections).

The first start takes a minute: the API applies its database migrations.
`docker compose ps` shows `api` as healthy when it is ready.

- **`AUTHWAY_DOMAIN`** is the issuer every token names. Choose it once.
- **Certificates** — `AUTHWAY_TLS=internal` has Caddy issue the certificate from
  its own authority. Browsers and applications must trust that authority's
  root: copy it out with
  `docker compose cp web:/data/caddy/pki/authorities/local/root.crt .` and
  distribute it as your organization distributes roots. With a certificate of
  your own, place it in `./certs` and set
  `AUTHWAY_TLS=/certs/site.crt /certs/site.key`.
- **Mail** — invitations, sign-in links, address checks and password resets go
  through the SMTP server in `.env`.

## First steps

- `sh first-operator.sh you@example.com` invites the first person to administer
  the installation. The link in the mail makes their account; then they sign in
  to the console at `https://<AUTHWAY_DOMAIN>/console/`. Run it again if the
  mail did not arrive, or for another person. An operator enters a tenant for an
  hour at a time and says why; who looks after one tenant from day to day is
  better its `owner` ([console accounts](../../docs/api/console-accounts.md)).
- Scripts use `AUTHWAY_ADMIN_API_KEY` as a bearer token on `/api/v1/…`. Keep it
  safe: with it anyone can be made an operator, and it is the way back in when
  no operator can sign in.
- Create a tenant and register each application as a client — the steps are
  in [docs/api/client-management.md](../../docs/api/client-management.md).
  Applications read everything else from
  `https://<AUTHWAY_DOMAIN>/.well-known/openid-configuration`.

## Licenses

`/licenses` in the `authway-api` and `authway-web` images holds Authway's own
license and those of what is built into them: `docker compose exec web ls /licenses`.
The database, cache, authorization server and base images are their publishers'.

## Upgrade and back up

- **Upgrade**: back up, put the new bundle's files over the old ones — your
  `.env` and `certs` are not among them and stay — load (or pull) the new images
  and `docker compose up -d`. Migrations run on start and only move forward.
  Images alone are not enough: `hydra.shared.env` says which claims tokens may
  carry, and `docker-compose.yml` what the services are told. An installation
  whose console was signed in to with `AUTHWAY_ADMIN_PASSWORD` then invites its
  first operator (`first-operator.sh`); the password is no longer read.
- **Back up** the database and `.env` together — stored second factors and
  provider credentials are encrypted with keys in `.env`:
  `docker compose exec postgres pg_dump -U authway authway > authway.sql`
