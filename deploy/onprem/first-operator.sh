#!/bin/sh
# Invites somebody to operate this installation: they get a mail, choose how to
# sign in, and the console is theirs.
#
#   sh first-operator.sh you@example.com
#
# Run it again to send the mail again, or for another person. The API is asked
# from inside its own container, so the admin key stays there.
set -eu
cd "$(dirname "$0")"

email=${1:?usage: first-operator.sh <email address>}
case $email in
*[!A-Za-z0-9.@_+-]* | "" | @* | *@) echo "not an email address this script takes: $email" >&2; exit 2 ;;
esac

docker compose exec -T api sh -c '
	curl -sS -w "\n%{http_code}\n" -X POST http://localhost:8080/api/v1/console/invitations \
		-H "Authorization: Bearer $AUTHWAY_ADMIN_API_KEY" -H "Content-Type: application/json" \
		-d "{\"email\":\"$1\",\"role\":\"operator\"}"' sh "$email" | {
	answer=$(cat)
	status=$(printf '%s\n' "$answer" | tail -n 1)
	case $status in
	201) echo "$email is invited: the link in the mail makes the account. No mail? Check the mail settings in .env and run this again." ;;
	200) echo "$email has an account already and is an operator now." ;;
	*) printf '%s\n' "$answer" >&2; exit 1 ;;
	esac
}
