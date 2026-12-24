# CONTEXT

Living state. Rewrite it at the end of every step; don't append.

## Current state

Steps 1 (foundation), 2 (orders, payments, eval actors) and 3 (rider locations, dispatch) are built. Step 3 is on branch `step-3-dispatch`. Tracking (M5) and support (M7) don't exist yet: those packages hold only a `doc.go`.

Working:
- Accounts, 24h JWTs and the guards in `internal/auth`. Error envelope, health checks, `/docs`, graceful shutdown.
- **Orders** (`internal/orders`): idempotent create, reads, lists, restaurants with menus. `orders.Transition` is the only code that changes a status.
- **Payments** (`internal/payments`): signed webhook, and a mock provider that calls it over HTTP.
- **Riders** (`internal/riders`): pings into Redis by a Lua script, nearest search, sweeper; list, accept and decline offers.
- **Dispatch** (`internal/dispatch`): the worker of ARCHITECTURE section 7. `steps.go` holds one function per transaction, `search.go` the choice of riders, `dispatch.go` the loop.
- **Eval actors** (`internal/evalhooks`), only with `EVAL_MODE=true`. Riders are placed within 1 km of `near`.
- **Race suite** in `test/race` (G1), two copies of the app on one database. `make race` runs it 20 times.
- CI: lint, sqlc check, tests with `-race`, the race suite 3 times, build, `make dev`, and `make contract FINISHED_ONLY=1`.

`make contract` without that flag stays red until M5 and M7 have behaviour tests. `make sim` still exits non-zero: the simulator (G2) isn't written.

## Decisions

- **Webhook lock order (changed ARCHITECTURE section 9).** The order is locked before the payment event is inserted. The insert's foreign key takes KEY SHARE on the order, so with the old sequence two events for one order each held KEY SHARE and waited for the other's FOR UPDATE: a deadlock, and a 500. `TestTwoEventsPerOrderInParallelDoNotDeadlock` failed with 40P01 on the old sequence. The same trap waits for anything that inserts an offer, event or job before locking its order.
- **Order of checks on a status change:** not yours 403, then impossible move 409, then wrong role 403, then unpaid 409.
- **Request hash** covers the whole JSON body, even fields we ignore, but not spacing or key order. A replay is looked up before pricing, so a menu change can't break a retry.
- **Default menu price** is that of the menu's first dish. An item given by name takes the client's price in EVAL_MODE, and the menu's otherwise.
- **An address sent as text** in `delivery_address` is ignored and the stored address is used. In `dropoff`, `delivery_location` or `drop` it is a 400, or ignored in EVAL_MODE (the user's choice).
- **A numeric `id` in an order item** stands for its digits. Clients may send ids of their own there, which used to be ignored.
- **Menus** come from an optional `menu` at registration (the user's choice). The server numbers the dishes `m1`, `m2`…
- **Cancelling and accepting leave the dispatch job** for the worker to delete, as section 7 step A says.
- **Waiting orders retry on the next whole second (changed ARCHITECTURE section 7, step B.5; the user's choice).** With "+1s" each one kept its own phase, so `ORDER BY ready_at` had nothing to compare and a newer order could take the slot an older one was waiting for. `TestLongestWaitingOrderGoesFirst`.
- **The search goes on past 50 riders while it sees only seeded ones** (section 6). `TestCandidatesBehindACrowd`.
- **Seeded beats refused:** a rider who declined or missed this order ranks after a seeded rider who has not had it. Section 7 says to skip them while anyone else is available.
- **`no_rider_available` once per waiting spell** is decided by a query, from the last offer's time. No extra column.
- **`rider:{id}` has no hash until the first real ping.** M5 must handle an assigned rider without one: seeded riders can accept without ever pinging.
- **Pings need the role rider or admin**, not only the right id, or a customer could appear on the map under their own id.
- **Postgres ends transactions idle for 10s** (`pg.Connect`), so a host that vanishes can't hold an order's lock.
- **Every Redis call has a time limit** (`ContextTimeoutEnabled` in `platform/redis`). Without it, a Redis that hangs held `/api/eval/actors` for over 40s.
- **Mock payments** use event id `evt_mock_<order id>`, so paying twice is a replay. The route exists only with `MOCK_PAYMENTS=true` (off in code, on in `.env.example`), because it lets customers pay without money. The judges' deployment needs it on. Found by the security review.
- **Lists** use `limit` and an opaque `cursor`, and need a token.
- **Register:** restaurants must send `location`. Admins come only from `ADMIN_EMAIL` and `ADMIN_PASSWORD`.
- **`RequireRole` does not imply admin**; `RequireOwner` and `RequireSelf` let admins through.
- **The main race must also pass on a small CI runner.** It failed there with the invariants intact: with `-race` on 2 slow CPUs, pings took over 1s (503) and dispatch ticks over 5s (the lease). So `make test` runs `test/race` last and by itself, riders in that test poll every 100–200ms and ping every 5s, and its lease is 30s. A 5xx or a logged error still fails it. To reproduce a slow runner, pin Postgres, Redis and the test binary to one CPU with `docker run --cpuset-cpus`.
- **A job goes as soon as its order is found finished**, also in the offer and retry steps, not only in settle. Before, an order cancelled in the middle of a tick left its job until the lease ended. `TestOrderFinishedDuringATick`.
- **Pools:** `DB_MAX_CONNS` is 30; compose Postgres allows 200 connections. Tests need a server that allows about 300 (the containers allow 500).
- **Packages beyond the section 3 layout:** `httpapi/respond`, `httpapi/page`, `menu`, `platform/{money,geo,logging,reqid,pg/dbgen}`, `testkit`.

## Known gaps

- **READY orders are never dropped, also those left over from an earlier test run.** They have waited longest, so they go first, and take the riders of the next run if it is in the same place. Wipe the database before the judges' run. The contract tests avoid it by giving each city a random place.
- **Too many waiting orders starve new ones.** Every waiting order is retried every second, the longest-waiting first, so they use the workers up. Measured with one copy, 8 workers, Docker on a laptop, and no rider near the waiting orders: a new order was offered within 0.12s with 300 waiting and 0.3s with 1,000, but not within 20s with 2,000. More `DISPATCH_WORKERS` or another copy move the limit. The real fix is to back off for orders that have waited for minutes, which changes "every second, forever": the user's decision.
- **Many workers at one hotspot lose many races.** They all pick the nearest free rider, one transaction each, and queue on that rider's row. On one slow CPU with `-race`, slow ticks tried 8 full riders on average and 23 at most, and took up to 5s. It is safe, and an order whose tick runs out of time is tried again when its lease ends. Reloading the free riders after 1 lost race instead of 10 was tried and did not help.
- Nothing is published to Redis when an order changes. M5 needs `order:{id}`, after the commit.
- The race test that restarts Redis needs Docker. It is skipped when `TEST_REDIS_URL` is set.
- `promised_at` is never set. The ETA step needs to decide it, and "why is it late?" depends on it.
- Menus can't be changed after registration.
- Tokens can't be revoked. No rate limits yet (section 11).
- The server has a 30s write timeout. The SSE route must clear it with `http.NewResponseController(w).SetWriteDeadline(time.Time{})`.

## What's next

Step 4: live tracking and ETA (M5), ARCHITECTURE section 8. Publish `order:{id}` after the commit of every transition, assignment, expiry and cancellation. `rider:{id}:loc` is already published by every ping, and the channel carries the store's key prefix.
