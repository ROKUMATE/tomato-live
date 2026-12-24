#!/usr/bin/env bash
# Puts your Anthropic API key on the server. Type or paste it when asked: it is not
# shown, and it is in no argument, no shell history and no log. It travels through
# SSH's stdin and is stored only in /opt/tomato/.env, which only root can read.
#
#   scripts/set-llm-key.sh SERVER
set -euo pipefail
{ set +x; } 2>/dev/null # `bash -x` would print the key
cd "$(dirname "$0")/.."
. scripts/lib.sh

[ $# = 1 ] || die "usage: scripts/set-llm-key.sh SERVER. The key is not an argument, you will be asked for it"
check_server "$1"
printf 'Anthropic API key (not shown): ' >&2
IFS= read -rs key || true
echo >&2
[ -n "$key" ] || die "no key, nothing was changed"
printf '%s\n' "$key" | on_server "$1" "$root/current/deploy/on-server.sh llm-key" || die "the key was not set"
unset key
say "The key is set and the app has restarted"
echo "docs/DEPLOY.md says how to see that it works."
