# A stand-in for the server, to try scripts/server-setup.sh and scripts/deploy.sh
# without renting one: Ubuntu 24.04 with systemd and SSH, and nothing else.
# test/deploy/README.md says how, and what it can't prove.
#
# The mask on systemd-binfmt matters. binfmt_misc belongs to the kernel that all
# containers share, and that service empties it when it stops. Then no image for
# another processor runs any more, on the whole machine.
FROM ubuntu:24.04
RUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv dbus openssh-server ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && ssh-keygen -A \
 && systemctl enable ssh \
 && systemctl mask systemd-binfmt.service proc-sys-fs-binfmt_misc.automount proc-sys-fs-binfmt_misc.mount \
      systemd-udevd.service systemd-modules-load.service systemd-resolved.service getty.target
# A container shares its kernel with the machine around it, and swap belongs to the
# kernel. So this only notes that it was called.
COPY swapon /usr/local/sbin/swapon
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
