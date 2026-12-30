#!/usr/bin/env sh
# Starts the Authway.NET image the way an installation runs it — outside
# development, behind a proxy that ends TLS, as its unprivileged user on a
# read-only root file system — on a fresh database, and checks what a person
# and an application reach:
#
#   sh deploy/dotnet/smoke.sh [image] [postgres|sqlserver]
#                                  (default authway-dotnet:local postgres)
#
# Among the checks: the server publishes a signing key outside development.
# The proxy is played by the requests' X-Forwarded-* headers. Everything it
# starts is removed when it ends, whether it passed or not.
set -eu

image=${1:-authway-dotnet:local}
database=${2:-postgres}
name=authway-dotnet-smoke-$$
port=${AUTHWAY_SMOKE_PORT:-18080}
key=smoke-admin-key-$$
host=auth.example.test
base=http://localhost:$port

cleanup() {
	status=$?
	if [ "$status" -ne 0 ]; then docker logs "$name" 2>&1 | tail -60 || true; fi
	docker rm -f "$name" "$name-db" >/dev/null 2>&1 || true
	docker network rm "$name" >/dev/null 2>&1 || true
	docker volume rm "$name-keys" >/dev/null 2>&1 || true
	exit "$status"
}
trap cleanup EXIT INT TERM

docker network create "$name" >/dev/null
# MSYS_NO_PATHCONV keeps Git Bash on Windows from turning /tmp into a Windows path.
case $database in
postgres)
	docker run -d --name "$name-db" --network "$name" -e POSTGRES_USER=authway -e POSTGRES_PASSWORD=authway \
		-e POSTGRES_DB=authway postgres:17-alpine >/dev/null
	provider=PostgreSql ready=
	connection="Host=$name-db;Database=authway;Username=authway;Password=authway"
	query() { docker exec "$name-db" psql -U authway -d authway -Atc "$1"; }
	;;
sqlserver)
	docker run -d --name "$name-db" --network "$name" -e ACCEPT_EULA=Y -e MSSQL_SA_PASSWORD=Smoke-test-1 \
		mcr.microsoft.com/mssql/server:2022-latest >/dev/null
	provider=SqlServer ready=master
	connection="Server=$name-db;Database=authway;User Id=sa;Password=Smoke-test-1;TrustServerCertificate=true"
	# -I: quoted names, as in the other database.
	query() {
		MSYS_NO_PATHCONV=1 docker exec "$name-db" /opt/mssql-tools18/bin/sqlcmd -C -b -I -h -1 -W \
			-U sa -P Smoke-test-1 -d "${2:-authway}" -Q "SET NOCOUNT ON; $1"
	}
	;;
*) echo "unknown database: $database"; exit 2 ;;
esac
i=0
until query 'SELECT 1' "$ready" >/dev/null 2>&1; do
	i=$((i + 1)); [ "$i" -lt 90 ] || { echo "the database did not start"; exit 1; }; sleep 1
done

start() { # more arguments of docker run
	MSYS_NO_PATHCONV=1 docker run -d --name "$name" --network "$name" --read-only --tmpfs /tmp -p "$port:8080" \
		-e ASPNETCORE_ENVIRONMENT=Production \
		-e "Authway__Database__Provider=$provider" \
		-e "ConnectionStrings__Authway=$connection" \
		-e "Authway__Admin__ApiKey=$key" \
		-e "Authway__Ui__BaseUrl=https://$host" \
		-e Authway__Proxy__ForwardedHeaders=true \
		-e Authway__Proxy__KnownNetworks__0=0.0.0.0/0 \
		"$@" "$image" >/dev/null
	i=0
	until [ "$(curl -s -o /dev/null -w '%{http_code}' "$base/health")" = 200 ]; do
		i=$((i + 1)); [ "$i" -lt 90 ] || { echo "the server did not answer /health"; exit 1; }; sleep 1
	done
}
start

fail=0
expect() { # what, wanted, got
	if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: got '$3', want '$2'"; fail=1; fi
}
https() { curl -s -H "X-Forwarded-Proto: https" -H "X-Forwarded-Host: $host" "$@"; }

expect "runs as its unprivileged user" yes "$([ "$(docker exec "$name" id -u)" != 0 ] && echo yes || echo no)"
expect "cannot write its files" no "$(docker exec "$name" sh -c 'touch /app/probe 2>/dev/null && echo yes || echo no')"
expect "it carries its license and those of what is in it" "LICENSE third-party-screens.txt third-party-server.txt" \
	"$(MSYS_NO_PATHCONV=1 docker exec "$name" sh -c 'cd /licenses && find . -type f -size +1k | sort | sed "s|^./||" | xargs')"
expect "it carries no files of another platform" "" \
	"$(MSYS_NO_PATHCONV=1 docker exec "$name" sh -c 'find /app -path "*/runtimes/*" -o -iname "*sni*.dll" | xargs')"
expect "a page over http goes to https" "308 https://$host/sign-in" \
	"$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' -H 'X-Forwarded-Proto: http' -H "X-Forwarded-Host: $host" "$base/sign-in")"
expect "a page over https is the login screen" 200 "$(https -o /dev/null -w '%{http_code}' "$base/sign-in")"
expect "an https answer carries HSTS" yes "$(https -D - -o /dev/null "$base/sign-in" | grep -qi '^strict-transport-security' && echo yes || echo no)"
expect "the screen finds the API on its own address" 'window.__AUTHWAY_CONFIG__ = {"apiUrl":""};' "$(https "$base/config.js")"
expect "the issuer is the address people use" "\"issuer\": \"https://$host/\"" \
	"$(https "$base/.well-known/openid-configuration" | grep -o '"issuer": *"[^"]*"' | sed 's/": *"/": "/')"
# Outside development the server must have made its signing keys (they live in the database).
jwks=$(https "$base/.well-known/openid-configuration" | grep -o '"jwks_uri": *"[^"]*"' | sed 's/.*"\(https:[^"]*\)"/\1/; s|^https://[^/]*||')
expect "it publishes a signing key" yes "$(https "$base$jwks" | grep -q '"kid"' && echo yes || echo no)"
expect "the administration key works" 200 "$(https -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $key" "$base/api/v1/tenants")"
expect "the first start logged no failure" 0 "$(docker logs "$name" 2>&1 | grep -c -E '^(fail|crit):' || true)"

# Started again with a certificate for its keys, it brings the ones it has under it and goes on with them.
ring() { query "SELECT count(*) FROM data_protection_keys WHERE \"Xml\" $1 LIKE '%encryptedSecret%'"; }
kids() { https "$base$jwks" | grep -o '"kid": *"[^"]*"' | sort; }
before=$(kids)
expect "without a certificate the key ring is stored as it is" 0 "$(ring '')"
MSYS_NO_PATHCONV=1 openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=authway-keys -keyout - -out - 2>/dev/null |
	openssl pkcs12 -export -passout pass:smoke |
	MSYS_NO_PATHCONV=1 docker run -i --rm -v "$name-keys:/keys" postgres:17-alpine sh -c 'cat >/keys/authway.pfx && chmod 444 /keys/authway.pfx'
docker rm -f "$name" >/dev/null
start -v "$name-keys:/keys:ro" -e Authway__Keys__Certificate__File=/keys/authway.pfx -e Authway__Keys__Certificate__Password=smoke
expect "with a certificate it keeps its signing keys" "$before" "$(kids)"
expect "and none of the ring is stored without it" 0 "$(ring NOT)"
expect "the start with a certificate logged no failure" 0 "$(docker logs "$name" 2>&1 | grep -c -E '^(fail|crit):' || true)"

exit "$fail"
