#!/usr/bin/env bash
# Shows on any deployment how the server gives two orders of a restaurant to one rider.
# Takes under a minute and needs Go.
#
#   scripts/demo-batching.sh https://api.example.com
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/lib.sh

[ $# = 1 ] || die "usage: scripts/demo-batching.sh BASE_URL, like: scripts/demo-batching.sh https://api.example.com"
exec go run ./cmd/demo batching "$1"
