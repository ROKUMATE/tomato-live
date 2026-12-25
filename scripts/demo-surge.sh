#!/usr/bin/env bash
# Shows on any deployment how the server asks riders further away where they are scarce.
# Takes under a minute and needs Go.
#
#   scripts/demo-surge.sh https://api.example.com
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/lib.sh

[ $# = 1 ] || die "usage: scripts/demo-surge.sh BASE_URL, like: scripts/demo-surge.sh https://api.example.com"
exec go run ./cmd/demo surge "$1"
