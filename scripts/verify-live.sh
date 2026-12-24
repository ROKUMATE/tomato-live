#!/usr/bin/env bash
# Checks a deployment from outside, the way the judges will. Takes about 13 minutes.
#
#   scripts/verify-live.sh https://api.example.com
#
# One line per check. Exits with 1 if any of them failed, and then the end of that
# check's output is below its line. SSL_CERT_FILE may name a certificate authority
# that isn't public, as `make prod` uses.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
. scripts/lib.sh

[ $# = 1 ] || die "usage: scripts/verify-live.sh BASE_URL, like: scripts/verify-live.sh https://api.example.com"
export BASE_URL=${1%/}
if [ -n "${SSL_CERT_FILE:-}" ]; then export CURL_CA_BUNDLE=$SSL_CERT_FILE; fi # the same for curl
health=$(curl -fsS --max-time 15 "$BASE_URL/healthz") || die "$BASE_URL does not answer"
logs=$(mktemp -d)
echo "$BASE_URL runs $health"
echo "Full output: $logs"
echo

failed=0
# check NAME COMMAND... prints the line of one check.
check() {
  local name=$1 log start=$SECONDS verdict=PASS
  log="$logs/$(printf '%s' "$1" | tr -c 'A-Za-z0-9\n' '-').log"
  shift
  "$@" >"$log" 2>&1 || verdict=FAIL
  printf '%s  %s (%ss)\n' "$verdict" "$name" "$((SECONDS - start))"
  if [ "$verdict" = FAIL ]; then
    failed=$((failed + 1))
    tail -n 25 "$log" | sed 's/^/      /'
  fi
}

# The tests say "ok" when a name matches nothing, so look for the one that has to pass.
live() {
  local out
  out=$(go test -tags contract,live -count=1 -timeout 10m -v -run "^TestLive\$/^$1\$" ./test/contract/ 2>&1)
  local code=$?
  printf '%s\n' "$out"
  [ $code = 0 ] && [[ $out == *"--- PASS: TestLive/$1 "* ]]
}

# Somewhere on earth where no earlier run has left riders or orders behind.
near="$((RANDOM % 100 - 50)).$((RANDOM % 9000 + 1000)),$((RANDOM % 340 - 170)).$((RANDOM % 9000 + 1000))"

check "contract tests" go test -tags contract -count=1 -timeout 20m -v ./test/contract/
check "simulator: 100 riders, 300 orders in 2 minutes" go run ./cmd/sim --riders 100 --orders 300 --duration 2m --near "$near"
for demo in ratelimit batching surge; do check "demo: $demo" "scripts/demo-$demo.sh" "$BASE_URL"; done
check "track events arrive one at a time" live events_arrive_one_at_a_time
check "300 open streams for a minute" live many_open_streams
for port in 5432 6379 8080; do check "port $port is closed" live "port_${port}_is_closed"; done

echo
if [ "$failed" != 0 ]; then echo "$failed of 10 checks FAILED"; exit 1; fi
echo "All 10 checks passed"
