#!/usr/bin/env bash
# Shows on any deployment how the server stops a flood of requests, and nobody else notices.
# Takes under a minute and needs Go.
#
#   scripts/demo-ratelimit.sh https://api.example.com
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/lib.sh

[ $# = 1 ] || die "usage: scripts/demo-ratelimit.sh BASE_URL, like: scripts/demo-ratelimit.sh https://api.example.com"
exec go run ./cmd/demo ratelimit "$1"
