# Deployment day

From an empty server to a passing `scripts/verify-live.sh`. Plan about an hour, most of it waiting. Every command runs on your laptop, in this repository, unless it says otherwise.

What runs in the end: Caddy (HTTPS, ports 80 and 443), the app, Postgres and Redis, all in Docker on one server. Only Caddy can be reached from outside.

## Checklist

### 1. Before you rent anything

- [ ] `git switch main && git pull`, `git status` shows nothing, and CI is green.
- [ ] The GitHub repository is **public**. The brief asks for it: `gh repo edit --visibility public --accept-visibility-change-consequences`
- [ ] You have an SSH key: `ls ~/.ssh/*.pub`. If not: `ssh-keygen -t ed25519`

### 2. Rent the server

- [ ] **Ubuntu 24.04**, 2 vCPU, 4 GB of memory, 40 GB of disk, near your judges. Give it your SSH **public** key when you create it.
- [ ] It must be always on. Nothing that sleeps when idle: the dispatch worker has to keep running.
- [ ] In the **firewall of the cloud provider** (also called security group), let in only these:

  | Port | From |
  |---|---|
  | 22/tcp | your own address if you can, otherwise anywhere |
  | 80/tcp | anywhere, also for the certificate |
  | 443/tcp and 443/udp | anywhere |

  Don't rely on `ufw` on the server: Docker's rules come before it.

### 3. Give it a name

Certificates are for names, not for addresses.

- [ ] **With a domain:** add an `A` record, such as `api.example.com`, that points to the server's IPv4 address. Add no `AAAA` record unless the server really answers on IPv6.
- [ ] **Without one:** use `<address>.sslip.io`, for example `203.0.113.7.sslip.io`. It needs no registration.

Put both in variables. (Don't call one `HOSTNAME`: your shell uses that itself.)

```sh
SERVER=root@203.0.113.7          # or ubuntu@..., if the provider gives you that user
SITE=api.example.com
dig +short $SITE                 # must print the server's address
ssh $SERVER 'echo it works'      # say yes to the fingerprint
```

### 4. Set the server up

```sh
ssh $SERVER 'bash -s' < scripts/server-setup.sh        # as root
ssh $SERVER 'sudo bash -s' < scripts/server-setup.sh   # as another user
```

- [ ] It ends with `Ready`, the versions of Docker, and a line about `/swapfile` with 2G. It can run again if something interrupts it.
- [ ] Restart once, so that kernel updates take effect: `ssh $SERVER 'sudo reboot'`. Wait a minute.

### 5. Deploy

```sh
scripts/deploy.sh $SERVER $SITE
```

- [ ] It ends with `Deployed: https://…`. The first time takes 5 to 10 minutes, because the server downloads and builds everything.

It creates `/opt/tomato/.env` on the server with random secrets, the brief's `WEBHOOK_SECRET`, `EVAL_MODE=true`, `MOCK_PAYMENTS=true` and `LLM_DAILY_LIMIT=2000`. Nobody needs to see the secrets.

### 6. The key for the language model (optional)

Without it, support answers come from templates, which is fine for the brief.

```sh
scripts/set-llm-key.sh $SERVER
```

- [ ] Paste the key when asked. Nothing appears while you do. **Never put the key in a command, a file in git, or a chat.**
- [ ] Set a spending limit for the key in the Anthropic console: with `EVAL_MODE` on, anybody can ask. `LLM_DAILY_LIMIT` counts requests, not money.
- [ ] After step 8, see if it works. `the provider answered 401` means that the key is wrong. No line at all is good:

  ```sh
  ssh $SERVER 'sudo docker logs tomato-app-1 2>&1 | grep "support answers with a template" | tail -5'
  ```

### 7. An admin account (optional)

Only an admin can open `GET /api/ops/delays` and `GET /api/ops/surge`. Choose a password of at least 12 characters, and type both lines on the server, so that they stay out of your laptop's history:

```sh
ssh -t $SERVER 'sudo nano /opt/tomato/.env'     # ADMIN_EMAIL=...  and  ADMIN_PASSWORD=...
scripts/deploy.sh $SERVER $SITE                 # the same commit again, with the new settings
```

Put the password in single quotes: `ADMIN_PASSWORD='...'`. Otherwise a `$` in it means something else.

### 8. Check it from outside

```sh
scripts/verify-live.sh https://$SITE
```

- [ ] `All 10 checks passed`, after about 13 minutes. It runs the contract tests, the judges' load (100 riders, 300 orders in 2 minutes), shows the three bonus features, looks at live events, holds 300 streams open for a minute, and tries the ports that must be closed.

Restart the server once more, and see that it comes back by itself:

```sh
ssh $SERVER 'sudo reboot'; sleep 90; curl https://$SITE/readyz
```

### 9. Before the judges come

- [ ] Put the URL into the documents and commit, `sed -i '' "s|LIVE_URL|https://$SITE|g" README.md docs/WALKTHROUGH.md` (on Linux without the `''`), and delete the comment about it in the README. Then step 5 once more, so that the server runs the commit that you hand in.
- [ ] Delete the data of your tests: `scripts/reset-data.sh $SERVER`, and type the hostname. **There is no backup.**
- [ ] `curl https://$SITE/healthz` shows the commit that you hand in: `git rev-parse HEAD`
- [ ] `https://$SITE/docs` opens in a browser, without a warning about the certificate.
- [ ] Hand in the URL and the repository.

A later version: commit, then step 5 and step 8 again. The app is away for a few seconds. Requests wait for up to 5 seconds, open streams are cut and browsers connect again by themselves.

## When something fails

### The certificate fails

`deploy.sh` exits with 2: the app runs, but `https://$SITE` doesn't answer properly. **Don't deploy again and again**: Let's Encrypt gives only a few certificates per name and week, and only a few failed tries per hour. Caddy keeps trying by itself.

```sh
dig +short $SITE                                                                  # 1. the server's address?
curl -sI http://$SITE | head -3                                                   # 2. an answer from Caddy, 308?
ssh $SERVER 'sudo docker logs tomato-caddy-1 2>&1 | grep -i -E "acme|certificate|challenge" | tail -20'   # 3. why?
```

| What you see | What to do |
|---|---|
| 1. prints nothing or another address | Correct the DNS record, wait until `dig` is right, then `ssh $SERVER 'sudo docker restart tomato-caddy-1'` |
| 1. prints the address of a proxy (Cloudflare) | Switch the proxy off for this name ("DNS only") |
| 2. hangs | The cloud firewall doesn't let port 80 or 443 in |
| `dig AAAA $SITE` prints something, but the server has no IPv6 | Delete the `AAAA` record |
| 3. says `rateLimited` or 429 | Use another name: `scripts/deploy.sh $SERVER other.example.com`. For `sslip.io`, which many people share, try `nip.io` or a domain of your own |
| curl says `unable to get local issuer certificate` | Caddy still uses its own authority, because `$SITE` ends in `.internal`, `.local` or `.localhost` |

### SSH fails

| What you see | What to do |
|---|---|
| `Connection timed out` | Wrong address, the server is still starting, or the cloud firewall doesn't let port 22 in. If you allowed only your own address, that may have changed: `curl -4 ifconfig.me` |
| `Connection refused` | It is still starting. Wait a minute |
| `Permission denied (publickey)` | Wrong user (`root`, `ubuntu`, `debian`…) or wrong key. Another key or port: `export SSH_OPTS='-i ~/.ssh/other -p 2222'`, which all scripts use |
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | Normal if you rented a new server with an old address: `ssh-keygen -R <address>`. Otherwise stop and find out why |
| `sudo: a password is required` | The scripts need `root`, or a user with `sudo` without a password |
| It stops in the middle of a deploy | The server finishes without you, or goes back. Its output is in `/opt/tomato/last-run.log`. Then run `deploy.sh` again; it says `another deployment is running` until the first one is done |

Locked out for good: use the console on the provider's website.

### The deploy rolls back

`deploy.sh` exits with 1. **The release before is still running, or is running again**, so there is no hurry. The reason is above the last line:

| What it says | What happened |
|---|---|
| `there are uncommitted changes` | Nothing was sent. Commit them, or `git stash -u` |
| `the build failed` | Nothing was changed on the server. Try `make build` here. `signal: killed` means too little memory: is there swap? `ssh $SERVER free -h` |
| `the migration failed` | The database and the app are as before. Try the migration here with `make test` |
| `went back to …` | The new release started, but didn't get ready within 3 minutes. Its log is in the output. The database keeps the new schema, so a migration must never remove what the release before needs |
| `this was the first release` | There was nothing to go back to. Correct the cause and deploy again |
| `GOING BACK FAILED TOO` | See below |
| `.env is gone, but the database is still there` | Put the file back, or do without the data, as the message says |

Look around on the server:

```sh
ssh $SERVER 'sudo docker ps -a; free -h; df -h /; sudo docker logs --tail 50 tomato-app-1'
```

To go back to an older commit by hand: `git switch --detach <commit>` and `scripts/deploy.sh $SERVER $SITE`.

### verify-live.sh fails

The end of the output is below the line of the check, and all of it in the folder that it names at the start.

| Check | Look at |
|---|---|
| Everything at once | `curl https://$SITE/readyz` |
| Contract tests: `is EVAL_MODE on?` | `.env` on the server, then deploy again |
| Contract tests: every webhook is a 401 | `WEBHOOK_SECRET` in `.env`, or the clock of the server: `ssh $SERVER timedatectl` |
| Simulator | `first offer` above 2s: the server is too slow or too far away. Use a bigger one before you change any code |
| Demo: … | It says what it expected. `Is … off on this server?`: see "Turning a feature off" |
| Track events, or streams | Something between you and the server collects data: a proxy, a VPN, Cloudflare |
| A port is open | Something other than Caddy publishes it: `ssh $SERVER 'sudo docker ps'`. Close it in the cloud firewall at once |

### Turning a feature off

If a bonus feature disturbs the main flow, turn it off without a new version: add `RATE_LIMIT=false`, `BATCHING=false` or `SURGE=false` to `/opt/tomato/.env`, and deploy the same commit again. That takes a minute. The demo and the contract test of that feature then fail, and nothing else.

```sh
ssh -t $SERVER 'sudo nano /opt/tomato/.env'
scripts/deploy.sh $SERVER $SITE
```

Too many 429s for testers who share one address? `/api/auth/*` allows 60 per minute and address, and `/api/eval/actors` 120. The limits are in `internal/ratelimit/ratelimit.go`.

## Taking it down

The server costs money until you **delete** it. Stopping it is not enough with most providers.

1. If you want to keep the data: `ssh $SERVER 'sudo docker exec tomato-postgres-1 pg_dump -U tomato -Fc tomato' > tomato.dump`. It has the names and email addresses of everybody who registered.
2. Delete the Anthropic key in the console. It was on that server.
3. Delete the server on the provider's website, **with** its disk, its snapshots and its fixed address. Each of them may cost extra.
4. Delete the DNS record. Otherwise whoever gets the address next also gets your name.
5. `ssh-keygen -R <address>`

To stop everything but keep the server: `ssh $SERVER 'sudo docker compose -p tomato stop'`, and later `scripts/deploy.sh` again.
