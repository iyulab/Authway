# Authway.NET — the single-tenant .NET edition — as one image: the server and
# its sign-in screens on one address. It needs a database (PostgreSQL or SQL
# Server) and, outside development, a proxy that ends TLS in front of it; see
# deploy/dotnet/README.md.
#
# Build from the repository root:
#   docker build -f deploy/dotnet/Dockerfile -t authway-dotnet .

# The login UI as packages/ui builds it for one origin: reaching the API on the
# page's own address.
FROM node:24-alpine AS screens
WORKDIR /src
COPY apps/branding/auth-ui/package.json apps/branding/auth-ui/package-lock.json apps/branding/auth-ui/
RUN cd apps/branding/auth-ui && npm ci --no-audit --no-fund
COPY apps/branding/auth-ui/ apps/branding/auth-ui/
COPY packages/ui/ packages/ui/
# The screen is compiled against the contract's types.
COPY packages/contract/schema.d.ts packages/contract/schema.d.ts
RUN node packages/ui/build.mjs --no-install --only=login

# The server. Its messages are the files of packages/mail, built into it from
# where they sit in the repository.
FROM mcr.microsoft.com/dotnet/sdk:11.0 AS server
WORKDIR /src
# Built for the image's own platform: the publication then holds that platform's
# files alone, not the Windows ones some packages also bring.
ARG TARGETARCH
COPY apps/dotnet/global.json apps/dotnet/nuget.config apps/dotnet/.editorconfig apps/dotnet/Directory.Build.props apps/dotnet/Directory.Packages.props apps/dotnet/
COPY apps/dotnet/src/Authway.Data/Authway.Data.csproj apps/dotnet/src/Authway.Data/
COPY apps/dotnet/src/Authway.Data.Postgres/Authway.Data.Postgres.csproj apps/dotnet/src/Authway.Data.Postgres/
COPY apps/dotnet/src/Authway.Data.SqlServer/Authway.Data.SqlServer.csproj apps/dotnet/src/Authway.Data.SqlServer/
COPY apps/dotnet/src/Authway.Server/Authway.Server.csproj apps/dotnet/src/Authway.Server/
RUN dotnet restore apps/dotnet/src/Authway.Server/Authway.Server.csproj -a $TARGETARCH
COPY packages/mail/ packages/mail/
COPY apps/dotnet/src/ apps/dotnet/src/
RUN dotnet publish apps/dotnet/src/Authway.Server/Authway.Server.csproj -c Release -a $TARGETARCH --self-contained false \
        --no-restore -o /out \
    && rm -f /out/web.config
# What the packages in it are licensed under. A license nobody has looked at
# stops the build.
COPY deploy/dotnet/notices.cs deploy/dotnet/notices.cs
RUN dotnet run deploy/dotnet/notices.cs -- /out/Authway.Server.deps.json /root/.nuget/packages /licenses/third-party-server.txt

FROM mcr.microsoft.com/dotnet/aspnet:11.0
WORKDIR /app
COPY --from=server /out/ /app/
COPY --from=screens /src/packages/ui/login/ /app/ui/
# This program's license and those of what the image adds to its base: the
# server's packages and what the sign-in screens are bundled from. .NET's own
# are in /usr/share/dotnet.
COPY LICENSE /licenses/LICENSE
COPY --from=server /licenses/ /licenses/
COPY --from=screens /src/packages/ui/login/third-party-licenses.txt /licenses/third-party-screens.txt
# The image's own settings; everything else (the database, the admin key, the
# proxy, mail) is the installation's, given as environment variables.
ENV ASPNETCORE_HTTP_PORTS=8080 \
    Authway__Ui__Directory=/app/ui \
    DOTNET_NOLOGO=1
EXPOSE 8080
# The image's unprivileged user; nothing under /app is written at run time, so
# the container can run with a read-only root file system.
USER $APP_UID
ENTRYPOINT ["dotnet", "Authway.Server.dll"]
