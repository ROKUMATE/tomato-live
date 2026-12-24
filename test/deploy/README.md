# A stand-in for the server

`run.sh` tries the scripts of `scripts/` against a container that looks like a new Ubuntu 24.04 server: systemd, SSH, no Docker. It needs Docker, bash and a free port 2222 and 8443. Commit first, because `deploy.sh` sends commits.

```sh
test/deploy/run.sh                  # everything
test/deploy/run.sh up setup deploy  # up to a running deployment
test/deploy/run.sh down             # remove the container
```

What a container can't prove, because it shares the kernel of the machine around it: that the swap is really used (`swapon` is a stub in here), a reboot with a kernel start, and automatic updates of the kernel. The certificate is Caddy's own. These are on the list in [CONTEXT.md](../../CONTEXT.md).
