# Tomato Live: working rules

Backend for a food-delivery dispatcher, in Go. One binary; Postgres holds the truth, Redis only what can be rebuilt.

## Where truth lives

1. `docs/BRIEF.md`: the organiser's text. Wins every conflict. Never edit it.
2. `docs/ARCHITECTURE.md`: our design. Change a decision only for a concrete reason, recorded in `CONTEXT.md`.
3. `CONTEXT.md`: current state, decisions, gaps, what's next. Read it at the start of every session.

## Commands

| Command | What it does |
|---|---|
| `make dev` | Build and start app, Postgres and Redis in Docker; creates `.env` on first run |
| `make test` | All Go tests with `-race`. Real Postgres and Redis through testcontainers |
| `make race` | Dispatch race tests, `-race -count=20`, with the bonus features on. `FLAGS=off` turns them off |
| `make lint` | golangci-lint, plus the `now()` ban in `db/` |
| `make contract` | Black-box tests in `test/contract` against `BASE_URL` (default `http://localhost:8080`). |
| `make sim` | Simulator against `BASE_URL`, flags in `ARGS="--riders 100 --orders 300"`. Exits 1 on a double assignment, an overloaded rider, a lost order, a follower who misses something, a wrong batch, or a 5xx. `--clusters` sends bursts from a few restaurants |
| `scripts/demo-{ratelimit,batching,surge}.sh BASE_URL` | Shows one bonus feature on any deployment, in under a minute |
| `make build` | `bin/tomato` and `bin/sim` |
| `make prod` | The production stack here, at `https://localhost` with Caddy's own certificate. `make prod-down` deletes it with its data |
| `make shellcheck` | All scripts |
| `make web` | Build the pages into `web/dist` (Node). `make build` without it gives a server without pages |
| `make web-dev` | The pages with reloading, using the API of `BASE_URL` |
| `make web-test` | Types, lint and unit tests of the pages |
| `make web-e2e` | Playwright against `BASE_URL`; one file with `ARGS=home.spec.ts`. `SHOTS=folder TILES=live … ARGS=shots.spec.ts` takes the pictures |
| `make web-generate` | The pages' types from `openapi.yaml`. Run it after every change there; CI checks with `web-generate-check` |
| `test/deploy/run.sh` | The deploy scripts against a container that stands in for the server |

Also: `make generate` (sqlc), `make down`, `make logs`.
Set `TEST_DATABASE_URL` and `TEST_REDIS_URL` together to run the tests without Docker.

## Laptop

The laptop overheats at full load, so the heavy checks run on GitHub.

- Here, run only the tests of what changed: `go test -race ./changed/package -run Name`, `make web-test`, or one Playwright file (`make web-e2e ARGS=home.spec.ts`). Also `make lint`.
- Never here, unless the user asks: `make test`, `make race`, `make contract`, `make sim`, `make prod`, `test/deploy/run.sh`, or all of `make web-e2e`. CI runs them (`.github/workflows/ci.yml`). The race suite 20 times and the big simulation are in `heavy.yml`, started by hand: `gh workflow run heavy.yml --ref BRANCH`. `browsers.yml` has the pages' tests in Firefox and WebKit, also by hand.
- One heavy command at a time. Run `make down` when the server isn't needed.
- Collect fixes and push once, not after each fix.

## Hard rules

- Dispatch never runs inside an HTTP handler. Handlers write a `dispatch_jobs` row; workers do the rest.
- Pings never write to Postgres.
- Lock order is order, offer, rider. At most one rider row per transaction. Lock the order before inserting any row that refers to it.
- `orders.status` changes only through `orders.Transition`.
- Money is `money.Money` (whole paise). No float arithmetic.
- Expiry uses `clock_timestamp()`, never `now()`, and never the Go clock.
- Batching and surge change only which riders are looked at, and in what order. Never the locks, the capacity guard or `one_live_offer`.
- Publish (Redis pub/sub) only after the transaction commits.
- Every error goes through the one envelope: return or write a `respond.APIError`. Never call `http.Error`.
- The caller's id and role come from the JWT (`auth.PrincipalFrom`), never from a body, query or model output.
- No secrets in git. New config goes in `internal/platform/config` and `.env.example`.
- SQL lives in `db/queries` and goes through sqlc. Commit the generated code; never edit it by hand.
- `web/DESIGN.md` decides how pages look. No raw colours in components, only the names in `web/src/theme.css`. No token in a URL.
- Migrations are append-only once merged: add a new file, don't edit an old one.

## Git

- One branch per step, named `step-N-name`. Push the branch, but never merge until the user asks.
- Conventional commit messages (`feat:`, `fix:`, `test:`, `docs:`, `chore:`, `ci:`).

## Done means

- Tests written, and passing with `-race` in CI.
- `internal/httpapi/openapi.yaml` updated (a test fails if a route is missing).
- `CONTEXT.md` rewritten to match reality.
- Committed with conventional commit messages, and the branch pushed.

## STEP REPORT

Every step ends with a STEP REPORT printed in the chat:

1. Repo URL, branch, commit SHA.
2. CI run URL and result.
3. Each requirement, with the test that proves it.
4. The real last 30 lines of `make test` and of `make lint`, taken from the CI logs (jobs `test` and `lint`), saying so.
5. Anything skipped or different from `ARCHITECTURE.md`, and why.
6. Known problems.

Never write "passing" for something that did not run, here or in CI.

## Finishing a step

When a step's code and tests are written, run the `finish-step` skill without being asked. Its report is the STEP REPORT, so don't print one before it. Don't run it for plans, questions or small edits.
