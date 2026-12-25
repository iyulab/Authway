# Authway.NET in a container

One image runs the single-tenant .NET edition (`apps/dotnet`): the server and
its sign-in screens on one address. It brings no database and no TLS: give it
PostgreSQL or SQL Server, and put a proxy that ends TLS in front of it.

```sh
docker build -f deploy/dotnet/Dockerfile -t authway-dotnet .     # from the repository root
```

A released version is `ghcr.io/iyulab/authway-dotnet:<version>`.

## Running

The server listens on port 8080 over plain http, as its unprivileged user, and
writes nothing to its own files: it runs with a read-only root file system
given a writable `/tmp`. Its keys and the rest of its state are in the
database. Settings are environment variables (`__` for `:`); the full list is
in `apps/dotnet/README.md`.

```sh
docker run -d --name authway --read-only --tmpfs /tmp -p 8080:8080 \
  -e ConnectionStrings__Authway='Host=db;Database=authway;Username=authway;Password=…' \
  -e Authway__Admin__ApiKey='…' \
  -e Authway__Ui__BaseUrl=https://auth.example.com \
  -e Authway__Proxy__ForwardedHeaders=true \
  -e Authway__Proxy__KnownNetworks__0=10.0.0.0/8 \
  ghcr.io/iyulab/authway-dotnet:<version>
```

| Setting | Why the image needs it |
|---|---|
| `ConnectionStrings__Authway` (and `Authway__Database__Provider=SqlServer` for SQL Server) | The database; migrations are applied when the server starts. |
| `Authway__Admin__ApiKey` | Without it nothing can be administered. |
| `Authway__Ui__BaseUrl` | The address people open; mailed links point at it. |
| `Authway__Proxy__ForwardedHeaders`, `Authway__Proxy__KnownNetworks__0` | The proxy in front: the server then names the address people use and answers over the https they used. Name the network the proxy reaches the container from. |
| `Authway__Mail__Smtp__Host` and the rest of `Authway__Mail__*` | Mail. Without it invitations are answered with their link for the administrator to hand over. |
| `Authway__Keys__Certificate__File`, `Authway__Keys__Certificate__Password` | Not needed to run. A certificate (PKCS #12), mounted read-only and readable by the container's user, that the keys in the database are protected with: a copy of the database alone then does not hold them. |

`Authway__Ui__Directory` is set by the image to the sign-in screens it carries.
Outside development a page asked for over plain http is sent to https; the
API, the protocol endpoints and `/health` answer where they are called, so the
proxy's or orchestrator's probe asks `GET /health` on port 8080.

## Checking an image

`sh deploy/dotnet/smoke.sh [image]` starts it the way above on a fresh
PostgreSQL and checks the sign-in screen, the redirect to https, HSTS, the
issuer, the published signing key, the administration key, that it cannot write its files and that its
first start logged no failure, and that a certificate named later takes its
keys under it; CI runs it on every change.
