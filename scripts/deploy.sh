#!/usr/bin/env bash
# Deploys the current commit. See docs/DEPLOY.md.
#
#   scripts/deploy.sh SERVER HOSTNAME
#   scripts/deploy.sh root@203.0.113.7 api.example.com
#
# They are arguments and not variables, because bash fills in $HOSTNAME with the
# name of your laptop when you forget it.
#
# Exit code: 0 deployed. 1 not deployed, the previous release is running (if there
# was one). 2 deployed, but https://HOSTNAME doesn't answer yet.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/lib.sh

[ $# = 2 ] || die "usage: scripts/deploy.sh SERVER HOSTNAME, like: scripts/deploy.sh root@203.0.113.7 api.example.com"
server=$1 host=$2
check_hostname "$host"
[ -z "$(git status --porcelain)" ] || die "there are uncommitted changes. Only commits are deployed, so commit or remove them first"
sha=$(git rev-parse HEAD)
check_server "$server"
on_server "$server" "docker compose version" >/dev/null 2>&1 || die "there is no Docker on $server. Run scripts/server-setup.sh there first"

say "Sending ${sha:0:12} ($(git log -1 --format=%s))"
# Under another name until all of it has arrived. A release that is there already is
# read all the same, or git would fail on a closed pipe.
git archive --format=tar HEAD | on_server "$server" \
  "sh -c 'set -e; d=$root/releases/$sha; if [ -d \$d ]; then cat >/dev/null; exit 0; fi; rm -rf \$d.part; mkdir -p \$d.part; tar -x -C \$d.part; mv \$d.part \$d'" ||
  die "could not send the code"

on_server "$server" "$root/releases/$sha/deploy/on-server.sh deploy $sha $host" ||
  die "${sha:0:12} was not deployed. The reason is above, and 'The deploy rolls back' in docs/DEPLOY.md helps"

say "Asking https://$host/healthz from here"
for _ in $(seq 1 "${PUBLIC_TRIES:-24}"); do # 2 minutes: the first certificate takes a while
  if answer=$(curl -fsS --max-time 10 "https://$host/healthz" 2>&1) && [[ $answer == *"$sha"* ]]; then
    say "Deployed: https://$host runs ${sha:0:12}"
    echo "Next: scripts/verify-live.sh https://$host"
    exit 0
  fi
  sleep 5
done
printf '\nThe server runs %s, but https://%s does not show it: %s\n' "${sha:0:12}" "$host" "$answer" >&2
echo "See 'The certificate fails' in docs/DEPLOY.md. There is no need to deploy again." >&2
exit 2
