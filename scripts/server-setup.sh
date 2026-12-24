#!/usr/bin/env bash
# Prepares an empty Ubuntu 24.04 server: Docker, 2 GB swap, more open files, and
# automatic security updates. It changes only what is missing, so it can run twice.
#
#   ssh root@SERVER 'bash -s' < scripts/server-setup.sh
#   ssh ubuntu@SERVER 'sudo bash -s' < scripts/server-setup.sh
#
# It sets no firewall: Docker's rules come before those of ufw. Use the firewall of
# your cloud provider, see docs/DEPLOY.md.
set -euo pipefail

say() { printf '\n==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# put FILE writes stdin to FILE, and succeeds only if that changed something.
put() {
  local new
  new=$(cat)
  if [ -f "$1" ] && [ "$(cat "$1")" = "$new" ]; then return 1; fi
  mkdir -p "$(dirname "$1")"
  printf '%s\n' "$new" >"$1"
}

# All in a function: bash reads the script from stdin as it goes, and so would apt.
main() {
  [ "$(id -u)" = 0 ] || die "needs root"
  # shellcheck source=/dev/null
  . /etc/os-release
  [ "$ID $VERSION_ID" = "ubuntu 24.04" ] || die "this is $PRETTY_NAME, not Ubuntu 24.04"
  export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a
  # A new server installs updates of its own at first, so wait for the lock.
  local apt=(apt-get -y -q -o DPkg::Lock::Timeout=600)

  say "Docker"
  if docker compose version >/dev/null 2>&1; then
    docker --version
  else
    "${apt[@]}" update
    "${apt[@]}" install ca-certificates curl openssl
    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu $VERSION_CODENAME stable" \
      >/etc/apt/sources.list.d/docker.list
    "${apt[@]}" update
    "${apt[@]}" install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  fi

  say "Open files"
  # For containers the limit comes from Docker, for logins from PAM.
  printf '%s\n' '* soft nofile 65536' '* hard nofile 1048576' 'root soft nofile 65536' 'root hard nofile 1048576' |
    put /etc/security/limits.d/90-tomato.conf || true
  if printf '%s\n' '[Service]' 'LimitNOFILE=1048576' | put /etc/systemd/system/docker.service.d/90-tomato.conf; then
    systemctl daemon-reload
    systemctl restart docker
  fi
  systemctl enable --now docker >/dev/null 2>&1

  say "Swap"
  if [ -n "$(swapon --show --noheadings)" ]; then
    echo "there is some already"
  else
    if [ ! -f /swapfile ]; then
      fallocate -l 2G /swapfile.new
      chmod 600 /swapfile.new
      mkswap /swapfile.new >/dev/null
      mv /swapfile.new /swapfile
    fi
    swapon /swapfile || echo "WARNING: no swap. A build may run out of memory" >&2
  fi
  if [ -f /swapfile ] && ! grep -q '^/swapfile ' /etc/fstab; then echo '/swapfile none swap sw 0 0' >>/etc/fstab; fi

  say "Automatic security updates"
  dpkg -s unattended-upgrades >/dev/null 2>&1 || { "${apt[@]}" update; "${apt[@]}" install unattended-upgrades; }
  # They never reboot the server by themselves, which would end every open stream.
  printf '%s\n' 'APT::Periodic::Update-Package-Lists "1";' 'APT::Periodic::Unattended-Upgrade "1";' |
    put /etc/apt/apt.conf.d/20auto-upgrades || true
  systemctl enable --now unattended-upgrades >/dev/null 2>&1

  say "Ready"
  docker --version
  docker compose version
  echo "Open files: $(systemctl show docker --property LimitNOFILE --value)"
  swapon --show
  systemctl is-enabled docker unattended-upgrades
}

main </dev/null
