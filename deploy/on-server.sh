#!/usr/bin/env bash
# The part of the scripts that runs on the server, as root. Every release brings its
# own copy. Don't call it yourself: scripts/ has a script for each command.
#
#   on-server.sh deploy SHA HOSTNAME
#   on-server.sh llm-key            the key comes from stdin
#   on-server.sh hostname
#   on-server.sh reset HOSTNAME
#
# /opt/tomato/.env              secrets, made here and never sent anywhere
# /opt/tomato/releases/<sha>    code, compose files and Caddyfile of a release
# /opt/tomato/current           link to the release that runs
# /opt/tomato/last-run.log      output of the last command, also if the connection broke
set -euo pipefail

root=/opt/tomato
env_file=$root/.env
project=tomato

say() { printf '\n==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# compose SHA ARGS... runs docker compose with the files and the image of a release.
compose() {
  local dir=$root/releases/$1
  local version=$1
  shift
  VERSION=$version docker compose -p "$project" --env-file "$env_file" \
    -f "$dir/docker-compose.yml" -f "$dir/docker-compose.prod.yml" "$@"
}

current() { if [ -L "$root/current" ]; then basename "$(readlink "$root/current")"; fi; }
setting() { sed -n "s/^$1=//p" "$env_file"; }

# set_setting NAME VALUE replaces one line of .env. The new file takes the place of
# the old one in one step, so there is never half a file. printf is part of bash, so
# the value is in no list of processes.
set_setting() {
  local new
  new=$(mktemp "$env_file.XXXXXX") # mode 600
  { grep -v "^$1=" "$env_file" || true; printf '%s=%s\n' "$1" "$2"; } >"$new"
  mv "$new" "$env_file"
}

create_env() {
  if [ -e "$env_file" ]; then
    chmod 600 "$env_file"
    return
  fi
  # Postgres keeps the password it was created with.
  if docker volume inspect "${project}_postgres-data" >/dev/null 2>&1; then
    die "$env_file is gone, but the database is still there and needs its old password. Put the file back, or delete the data with: docker volume rm ${project}_postgres-data"
  fi
  say "Creating $env_file with new secrets"
  local new
  new=$(mktemp "$env_file.XXXXXX")
  {
    echo "# Made by scripts/deploy.sh. All settings: .env.example. After a change, deploy again."
    echo "JWT_SECRET=$(openssl rand -hex 32)"
    echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
    echo "# From docs/BRIEF.md, so that the judges can sign events."
    echo "WEBHOOK_SECRET=whsec_aiopen_r2_test"
    echo "EVAL_MODE=true"
    echo "MOCK_PAYMENTS=true"
    echo "LLM_DAILY_LIMIT=2000"
    echo "ANTHROPIC_API_KEY="
  } >"$new"
  mv "$new" "$env_file"
}

# runs SHA waits until the app is ready, and checks that it is that release.
runs() {
  local answer=""
  for _ in $(seq 1 30); do
    if compose "$1" exec -T app wget -q -T 3 -O /dev/null http://127.0.0.1:8080/readyz 2>/dev/null; then
      answer=$(compose "$1" exec -T app wget -q -T 3 -O - http://127.0.0.1:8080/healthz) || answer=""
      if [[ $answer == *"\"version\":\"$1\""* ]]; then return 0; fi
    fi
    sleep 2
  done
  echo "/readyz or /healthz is wrong, the last version was: ${answer:-no answer}" >&2
  return 1
}

# start SHA replaces one part after the other. A single "up" for everything takes Caddy
# away first and brings it back last, so nobody would hold requests while the app is
# replaced. The migration has run already, so --no-deps leaves it out.
start() {
  local part
  for part in "postgres redis" app caddy; do
    # shellcheck disable=SC2086 # a list of services
    compose "$1" up --detach --wait --wait-timeout 180 --quiet-pull --no-deps $part || return 1
  done
}

deploy() {
  local sha=$1 host=$2 previous
  previous=$(current)
  export SITE_HOST=$host # wins over the one in .env, which is that of the running release
  create_env

  # Until "Starting", nothing here touches the app that runs.
  say "Building ${sha:0:12}"
  compose "$sha" build --quiet app || die "the build failed. Nothing was changed"
  say "Migrating the database"
  compose "$sha" run --rm -T migrate || die "the migration failed. The app was not changed"

  say "Starting ${sha:0:12}"
  if start "$sha" && runs "$sha"; then
    set_setting SITE_HOST "$host"
    ln -sfn "$root/releases/$sha" "$root/current"
    clean_up "$sha" "$previous"
    say "The server runs ${sha:0:12}"
    return
  fi

  say "${sha:0:12} does not work. Its last log lines:"
  compose "$sha" logs --no-color --tail 40 app caddy || true
  if [ -z "$previous" ]; then
    compose "$sha" stop app caddy || true
    die "this was the first release, so there is nothing to go back to"
  fi
  unset SITE_HOST
  say "Going back to ${previous:0:12}"
  # Without the migration: the old one would not know the new schema. That is why a
  # migration must leave a schema that the release before can work with.
  if start "$previous" && runs "$previous"; then
    die "went back to ${previous:0:12}, which is running again"
  fi
  die "GOING BACK FAILED TOO. The server is down"
}

# clean_up keeps the release that runs and the one before.
clean_up() {
  local dir sha
  for dir in "$root"/releases/*/; do
    sha=$(basename "$dir")
    if [ "$sha" != "$1" ] && [ "$sha" != "$2" ]; then
      docker image rm "tomato-live:$sha" >/dev/null 2>&1 || true
      rm -rf "${root:?}/releases/$sha"
    fi
  done
  docker image prune --force >/dev/null || true
  docker builder prune --force --filter until=72h >/dev/null 2>&1 || true
}

running_release() {
  local sha
  sha=$(current)
  [ -n "$sha" ] || die "nothing is deployed here yet. Run scripts/deploy.sh first"
  echo "$sha"
}

llm_key() {
  local sha key
  sha=$(running_release)
  IFS= read -r key || true
  # Nothing else may be in a key, and $ or a quote would mean something in .env.
  case $key in "" | *[!A-Za-z0-9_-]*) die "that is not an API key. Nothing was changed" ;; esac
  set_setting ANTHROPIC_API_KEY "$key"
  # A restart would keep the old environment, so the container is made anew.
  compose "$sha" up --detach --wait --no-deps app
  runs "$sha"
}

reset() {
  local sha
  sha=$(running_release)
  [ "$1" = "$(setting SITE_HOST)" ] || die "that is not the hostname of this server. Nothing was deleted"
  say "Deleting all data"
  compose "$sha" rm --stop --force --volumes app migrate redis postgres
  docker volume rm "${project}_postgres-data" >/dev/null
  say "Starting again, empty"
  compose "$sha" up --detach --wait --wait-timeout 180
  runs "$sha"
}

[ "$(id -u)" = 0 ] || die "needs root"
mkdir -p "$root/releases"
if [ "${1:-}" != hostname ]; then
  exec 9>"$root/.lock"
  flock --nonblock 9 || die "another deployment is running"
  # When the connection breaks, writing to it would end this script half way, with a
  # broken release running or none at all. tee -p goes on without the connection.
  exec > >(umask 077 && exec tee -p "$root/last-run.log" 9>&-) 2>&1
fi
case ${1:-} in
  deploy) deploy "$2" "$3" ;;
  llm-key) llm_key ;;
  hostname) running_release >/dev/null && setting SITE_HOST ;;
  reset) reset "$2" ;;
  *) die "unknown command" ;;
esac
