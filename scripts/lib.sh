# shellcheck shell=bash
# What the scripts share. Sourced, not run. They have to work with the bash 3.2 of
# macOS, so no associative arrays, and no "${empty[@]}" with set -u.

# shellcheck disable=SC2034 # the scripts use it
root=/opt/tomato # on the server

say() { printf '\n==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# on_server SERVER COMMAND... runs a command as root. SSH_OPTS may hold more options
# for ssh, like "-p 2222 -i ~/.ssh/tomato".
on_server() {
  local server=$1; shift
  # shellcheck disable=SC2086,SC2029 # SSH_OPTS is a list, and $* is meant to be filled in here
  ssh -o ConnectTimeout=15 -o ServerAliveInterval=15 ${SSH_OPTS:-} "$server" \
    "if [ \"\$(id -u)\" = 0 ]; then $*; else sudo -n $*; fi"
}

# check_server SERVER stops with an explanation when there is no way in.
check_server() {
  case $1 in -* | *[[:space:]]*) die "'$1' is not a server, use user@address" ;; esac
  # Not our stdin: ssh would eat what is typed for a question that comes later.
  on_server "$1" true </dev/null || die "can't log in to $1 as root or with sudo. See 'SSH fails' in docs/DEPLOY.md"
}

check_hostname() {
  case $1 in
    *[!a-zA-Z0-9.-]* | -* | .* | *..* | *. | "") die "'$1' is not a hostname. Leave out https:// and any path" ;;
    localhost | *.*) ;;
    *) die "'$1' is not a full hostname, like api.example.com" ;;
  esac
}
