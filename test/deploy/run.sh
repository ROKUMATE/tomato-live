#!/usr/bin/env bash
# Tries scripts/server-setup.sh, deploy.sh, set-llm-key.sh and reset-data.sh against
# a throwaway Ubuntu 24.04 container with SSH. See README.md in this folder.
#
#   test/deploy/run.sh          everything, about 15 minutes the first time
#   test/deploy/run.sh STEP...  some of: up setup deploy broken secrets reset boot down
#
# It deploys commits, so commit your changes first. Broken commits are made in a clone
# in WORK, and never pushed.
set -euo pipefail
cd "$(dirname "$0")/../.."

work=${WORK:-${TMPDIR:-/tmp}/tomato-deploy-test}
name=tomato-test-server
host=tomato.internal # Caddy signs *.internal itself
server=root@127.0.0.1
clone=$work/clone
mkdir -p "$work"
export SSH_OPTS="-p 2222 -i $work/key -o IdentitiesOnly=yes -o UserKnownHostsFile=$work/known -o StrictHostKeyChecking=accept-new -o LogLevel=ERROR"
# curl finds the made-up name and its certificate through this folder's .curlrc.
export CURL_HOME=$work PUBLIC_TRIES=2

failed=0
ok() { printf 'PASS  %s\n' "$*"; }
bad() { printf 'FAIL  %s\n' "$*"; failed=$((failed + 1)); }
# want WHAT EXPECTED ACTUAL
want() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1: want '$2', got '$3'"; fi; }
# exits CODE LOG COMMAND... runs a command and checks how it ends.
exits() {
  local code=$1 log=$work/$2.log got=0
  shift 2
  "$@" >"$log" 2>&1 </dev/null || got=$?
  want "$(basename "$log" .log) exits with $code" "$code" "$got"
  [ "$code" = "$got" ] || tail -n 30 "$log" | sed 's/^/      /'
}
says() { if grep -q -- "$2" "$work/$1.log"; then ok "$1 says: $2"; else bad "$1 does not say: $2"; fi; }

inside() { docker exec "$name" "$@"; }
in_app() { inside docker exec tomato-app-1 "$@"; }
running() { { in_app wget -q -O - http://127.0.0.1:8080/healthz 2>/dev/null || true; } | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
sha() { git -C "$clone" rev-parse HEAD; }
sql() { inside docker exec tomato-postgres-1 psql -qtAU tomato tomato -c "$1"; }
site() { curl -fsS --max-time 10 "https://$host$1" "${@:2}"; }
field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }

up() {
  down
  [ -f "$work/key" ] || ssh-keygen -q -t ed25519 -N '' -f "$work/key"
  rm -f "$work/known"
  docker build -q -t "$name" test/deploy >/dev/null
  docker network create "$name" >/dev/null
  docker run -d --name "$name" --hostname "$name" --network "$name" --privileged --cgroupns=private \
    --tmpfs /run --tmpfs /run/lock -v "$name:/var/lib/docker" -v "$name-images:/var/lib/containerd" \
    -p 127.0.0.1:2222:22 -p 127.0.0.1:8443:443 "$name" >/dev/null
  docker cp -q "$work/key.pub" "$name:/tmp/key.pub"
  inside install -D -m 600 -o root -g root /tmp/key.pub /root/.ssh/authorized_keys
  local i
  for i in $(seq 30); do
    # shellcheck disable=SC2086 # a list of options
    if ssh $SSH_OPTS "$server" true 2>/dev/null; then ok "SSH answers"; return; fi
    sleep 1
  done
  bad "no SSH after $i seconds"
}

down() {
  docker rm -fv "$name" >/dev/null 2>&1 || true
  docker volume rm "$name" "$name-images" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
}

state() {
  inside sh -c 'cat /etc/fstab /etc/security/limits.d/90-tomato.conf /etc/systemd/system/docker.service.d/90-tomato.conf \
    /etc/apt/apt.conf.d/20auto-upgrades /etc/apt/sources.list.d/docker.list; stat -c "%n %s %a" /swapfile; docker --version; systemctl show docker -p ActiveEnterTimestamp'
}

run_setup() {
  # shellcheck disable=SC2086 # a list of options
  ssh $SSH_OPTS "$server" 'bash -s' <scripts/server-setup.sh >"$work/$1.log" 2>&1 || { bad "$1 failed"; tail -n 20 "$work/$1.log"; }
}

setup() {
  local before
  run_setup setup-1
  before=$(state)
  run_setup setup-2
  want "the second setup changes nothing, and does not restart Docker" "$before" "$(state)"
  want "one line for the swap" 1 "$(inside grep -c /swapfile /etc/fstab)"
  want "open files for Docker" 1048576 "$(inside systemctl show docker --property LimitNOFILE --value)"
  want "security updates are on" "enabled" "$(inside systemctl is-enabled unattended-upgrades)"
  if inside unattended-upgrade --dry-run >"$work/upgrades.log" 2>&1; then ok "unattended-upgrade --dry-run works"; else bad "unattended-upgrade --dry-run"; fi
}

fresh_clone() {
  rm -rf "$clone"
  git clone -q --no-hardlinks . "$clone"
  git -C "$clone" config user.name test
  git -C "$clone" config user.email test@example.com
}
commit() { git -C "$clone" add -A; git -C "$clone" commit -q --allow-empty -m "$1"; }

place_order() {
  local actors
  actors=$(site /api/eval/actors -d '{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.97,"lng":77.59}}')
  local customer=${actors#*\"customers\":} kitchen=${actors#*\"restaurants\":}
  kitchen=${kitchen%%\}*}
  printf '%s' "$customer" | field token >"$work/token"
  site /api/orders -H "Authorization: Bearer $(cat "$work/token")" -H "Idempotency-Key: $RANDOM$RANDOM" \
    -d "{\"restaurant_id\":\"$(printf '%s' "$kitchen" | sed 's/.*"id":"\([^"]*\)".*/\1/')\",\"items\":[{\"name\":\"Dosa\",\"quantity\":1,\"price\":100}],\"dropoff\":{\"lat\":12.98,\"lng\":77.59}}" |
    sed 's/.*"id":"\([0-9a-f-]*\)".*/\1/' >"$work/order"
}
same_order() {
  local got
  got=$(site "/api/orders/$(cat "$work/order")" -H "Authorization: Bearer $(cat "$work/token")" 2>&1) || true
  if [[ $got == *"$(cat "$work/order")"* ]]; then ok "$1: the old order is still there"; else bad "$1: the old order is gone: $got"; fi
}

deploy() {
  fresh_clone
  rm -f "$work/.curlrc"
  printf 'connect-to = "%s:443:127.0.0.1:8443"\n' "$host" >"$work/.curlrc"
  echo x >"$clone/new-file"
  exits 1 deploy-uncommitted "$clone/scripts/deploy.sh" "$server" "$host"
  rm "$clone/new-file"
  says deploy-uncommitted "uncommitted changes"
  exits 1 deploy-without-hostname "$clone/scripts/deploy.sh" "$server"

  # The root of this server's certificates exists only after the first deploy. So the
  # first one also shows what happens when the certificate is not good.
  exits 2 deploy-first "$clone/scripts/deploy.sh" "$server" "$host"
  says deploy-first "The certificate fails"
  want "the first commit runs" "$(sha)" "$(running)"
  [ -n "$(running)" ] || { echo "nothing to go on with. Logs: $work"; exit 1; }
  inside docker cp tomato-caddy-1:/data/caddy/pki/authorities/local/root.crt /tmp/root.crt >/dev/null
  docker cp -q "$name:/tmp/root.crt" "$work/root.crt"
  printf 'cacert = "%s"\n' "$work/root.crt" >>"$work/.curlrc"
  place_order

  local env
  env=$(inside sha256sum /opt/tomato/.env)
  commit "second release"
  local visitors follower
  watch_site & visitors=$!
  # An open stream must not hold Caddy up. The token goes in a header, not in the log.
  site "/api/orders/$(cat "$work/order")/track" -N --max-time 600 -H "Authorization: Bearer $(cat "$work/token")" >/dev/null 2>&1 & follower=$!
  exits 0 deploy-second "$clone/scripts/deploy.sh" "$server" "$host"
  sleep 2
  kill "$visitors" "$follower" 2>/dev/null || true
  wait "$visitors" "$follower" 2>/dev/null || true
  local gap
  gap=$(longest_gap)
  if [ "$gap" -le 5 ]; then ok "the site was away for at most ${gap}s during a deploy"; else bad "the site was away for ${gap}s during a deploy"; fi
  want "the second commit runs" "$(sha)" "$(running)"
  same_order "after the second deploy"
  want ".env is for root only" "600 root" "$(inside stat -c '%a %U' /opt/tomato/.env)"
  # Only SITE_HOST is written again, and it is the same.
  want ".env has the same secrets" "$env" "$(inside sha256sum /opt/tomato/.env)"
  exits 0 deploy-again "$clone/scripts/deploy.sh" "$server" "$host"
  ports
}

# watch_site notes the second of every good answer, longest_gap reads that.
watch_site() {
  : >"$work/answers"
  while :; do
    if site /readyz >/dev/null 2>&1; then date +%s >>"$work/answers"; fi
    sleep 0.3
  done
}
longest_gap() { awk 'NR > 1 && $1 - last > gap { gap = $1 - last } { last = $1 } END { print (NR < 10 ? 999 : gap + 0) }' "$work/answers"; }

ports() {
  local port got
  for port in 443 5432 6379 8080; do
    if docker run --rm --network "$name" alpine:3.24 nc -z -w 3 "$name" "$port" 2>/dev/null; then got=open; else got=closed; fi
    if [ "$port" = 443 ]; then want "port 443, seen from another machine" open "$got"; else want "port $port, seen from another machine" closed "$got"; fi
  done
}

# broken_deploy NAME SAYS deploys a commit that must not stay.
broken_deploy() {
  local good
  good=$(running)
  commit "$1"
  exits 1 "deploy-$1" "$clone/scripts/deploy.sh" "$server" "$host"
  says "deploy-$1" "$2"
  want "$1: the good commit runs" "$good" "$(running)"
  same_order "$1"
  git -C "$clone" reset -q --hard HEAD~1
}

# lose_connection cuts SSH while a release starts that never gets ready. Nobody is
# there to help, so the server has to go back by itself.
lose_connection() {
  local good new pid i
  good=$(running)
  commit lost-connection
  new=$(sha)
  "$clone/scripts/deploy.sh" "$server" "$host" >"$work/deploy-lost-connection.log" 2>&1 </dev/null &
  pid=$!
  for i in $(seq 300); do
    if grep -q '==> Starting' "$work/deploy-lost-connection.log"; then break; fi
    sleep 1
  done
  sleep 3
  inside pkill -9 -f 'sshd: root@notty' || bad "there was no connection to cut"
  wait "$pid" || true
  for i in $(seq 100); do
    if inside grep -q 'which is running again' /opt/tomato/last-run.log; then break; fi
    sleep 2
  done
  want "lost connection: the release was really tried" 1 "$(inside grep -c "Starting ${new:0:12}" /opt/tomato/last-run.log)"
  want "lost connection: the good commit runs" "$good" "$(running)"
  same_order "lost connection"
  git -C "$clone" reset -q --soft HEAD~1
}

broken() {
  printf 'package main\n\nfunc {\n' >"$clone/cmd/tomato/broken.go"
  broken_deploy does-not-compile "the build failed"

  printf -- '-- +goose Up\nCREATE TABLE half (id int);\nSELECT 1/0;\n' >"$clone/db/migrations/00099_broken.sql"
  broken_deploy bad-migration "the migration failed"
  want "nothing is left of the bad migration" "" "$(sql "SELECT tablename FROM pg_tables WHERE tablename = 'half'")"

  # A schema that the release before doesn't know, and an app that never gets ready.
  printf -- '-- +goose Up\nCREATE TABLE later (id int);\n' >"$clone/db/migrations/00099_later.sql"
  sed -i.bak 's/return rdb.Ping(ctx).Err()/return errors.New("broken on purpose")/' "$clone/cmd/tomato/main.go"
  rm "$clone/cmd/tomato/main.go.bak"
  lose_connection
  broken_deploy never-ready "went back to"
  want "the new schema stays" "later" "$(sql "SELECT tablename FROM pg_tables WHERE tablename = 'later'")"

  echo 'nonsense {' >>"$clone/deploy/Caddyfile"
  broken_deploy bad-caddyfile "went back to"

  commit "good again"
  exits 0 deploy-good-again "$clone/scripts/deploy.sh" "$server" "$host"
  want "the good commit runs" "$(sha)" "$(running)"
}

secrets() {
  # The key is made up. The listing of processes is taken all the time, on both sides.
  local key="sk-ant-test-$RANDOM$RANDOM$RANDOM" watcher
  (while :; do ps axww -o command; docker exec "$name" ps axww -o args 2>/dev/null; done >"$work/ps.log" 2>/dev/null) &
  watcher=$!
  if printf '%s\n' "$key" | "$clone/scripts/set-llm-key.sh" "$server" >"$work/set-key.log" 2>&1; then ok "set-llm-key.sh"; else bad "set-llm-key.sh"; cat "$work/set-key.log"; fi
  kill "$watcher"; wait "$watcher" 2>/dev/null || true
  want "the key is in .env" 1 "$(inside grep -c "^ANTHROPIC_API_KEY=$key\$" /opt/tomato/.env)"
  want ".env is still for root only" "600 root" "$(inside stat -c '%a %U' /opt/tomato/.env)"
  # shellcheck disable=SC2016 # for the shell in the container
  want "the app has the key" "$key" "$(in_app sh -c 'printf %s "$ANTHROPIC_API_KEY"')"
  if [ "$(grep -c set-llm-key "$work/ps.log")" = 0 ]; then bad "the listing of processes saw nothing, so it proves nothing"; fi
  want "the key is in no process, on no side" 0 "$(grep -c -- "$key" "$work/ps.log" || true)"
  want "the key is in no output" 0 "$(grep -c -- "$key" "$work/set-key.log" || true)"
  want "the key is in no log or history on the server" "" \
    "$(inside sh -c "journalctl --no-pager | grep -l -- $key; grep -rl -- $key /var/log /root /tmp /home 2>/dev/null; for c in \$(docker ps -aq); do docker logs \$c 2>&1 | grep -- $key; done" || true)"
  if echo 'not;a;key' | "$clone/scripts/set-llm-key.sh" "$server" >"$work/bad-key.log" 2>&1; then bad "nonsense was taken for a key"; else ok "nonsense is not taken for a key"; fi
  want "the key before it is still there" 1 "$(inside grep -c "^ANTHROPIC_API_KEY=$key\$" /opt/tomato/.env)"
  same_order "after the new key"
}

reset() {
  if echo wrong.example.com | "$clone/scripts/reset-data.sh" "$server" >"$work/reset-wrong.log" 2>&1; then bad "a wrong hostname was accepted"; else ok "a wrong hostname is refused"; fi
  same_order "after the refused reset"
  local env
  env=$(inside sha256sum /opt/tomato/.env)
  if echo "$host" | "$clone/scripts/reset-data.sh" "$server" >"$work/reset.log" 2>&1; then ok "reset-data.sh"; else bad "reset-data.sh"; tail "$work/reset.log"; fi
  want "no orders are left" 0 "$(sql 'SELECT count(*) FROM orders')"
  want "Redis is empty" 0 "$(inside docker exec tomato-redis-1 redis-cli dbsize | tr -dc 0-9)"
  want "the secrets stay" "$env" "$(inside sha256sum /opt/tomato/.env)"
  if site /readyz >/dev/null; then ok "the site works, with the certificate from before"; else bad "the site is down after the reset"; fi
}

# boot restarts the container, and with it systemd, Docker and everything in it. That
# is as near to a reboot as a container gets.
boot() {
  place_order
  local before i
  before=$(running)
  docker restart "$name" >/dev/null
  for i in $(seq 60); do
    if site /readyz >/dev/null 2>&1; then break; fi
    sleep 2
  done
  want "after the restart the same commit runs by itself (try $i)" "$before" "$(running)"
  same_order "after the restart"
}

[ $# -gt 0 ] || set -- up setup deploy broken secrets reset boot down
for step in "$@"; do
  case $step in
    up | setup | deploy | broken | secrets | reset | boot | down) printf '\n== %s\n' "$step"; "$step" ;;
    *) echo "unknown step $step" >&2; exit 2 ;;
  esac
done
echo
if [ "$failed" != 0 ]; then echo "$failed checks FAILED. Logs: $work"; exit 1; fi
echo "All checks passed. Logs: $work"
