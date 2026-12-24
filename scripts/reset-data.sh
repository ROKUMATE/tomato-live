#!/usr/bin/env bash
# Deletes everything in the server's Postgres and Redis: accounts, orders, all of it.
# The secrets, the certificates and the release stay. There is no backup.
#
#   scripts/reset-data.sh SERVER
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/lib.sh

[ $# = 1 ] || die "usage: scripts/reset-data.sh SERVER"
check_server "$1"
host=$(on_server "$1" "$root/current/deploy/on-server.sh hostname" </dev/null) || die "nothing is deployed on $1"
echo "This deletes ALL accounts and orders of https://$host, for good."
printf 'Type the hostname to confirm: '
IFS= read -r typed || true
[ "$typed" = "$host" ] || die "'$typed' is not $host. Nothing was deleted"
on_server "$1" "$root/current/deploy/on-server.sh reset $host" || die "the reset failed, see above"
say "https://$host is empty and running"
