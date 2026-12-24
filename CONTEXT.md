# CONTEXT

Living state. Rewrite it at the end of every step; don't append.

## Current state

Steps 1 (foundation), 2 (orders, payments, eval actors), 3 (rider locations, dispatch) and 4 (two queue fixes, simulator) are built. Step 4 is on branch `step-4-simulator`. Tracking (M5) and support (M7) don't exist yet: those packages hold only a `doc.go`.

Working:
- Accounts, 24h JWTs and the guards in `internal/auth`. Error envelope, health checks, `/docs`, graceful shutdown.
- **Orders** (`internal/orders`): idempotent create, reads, lists, restaurants with menus. `orders.Transition` is the only code that changes a status.
- **Payments** (`internal/payments`): signed webhook, and a mock provider that calls it over HTTP.
- **Riders** (`internal/riders`): pings into Redis by a Lua script, nearest search, sweeper; list, accept and decline offers.
- **Dispatch** (`internal/dispatch`): the worker of ARCHITECTURE section 7. `steps.go` holds one function per transaction, `search.go` the choice of riders, `dispatch.go` the loop.
- **Eval actors** (`internal/evalhooks`), only with `EVAL_MODE=true`. Riders are placed within 1 km of `near`.
- **Race suite** in `test/race` (G1), two copies of the app on one database. `make race` runs it 20 times.
- **Simulator** in `cmd/sim` (G2), over HTTP only. `history.go` is its record, `check.go` the rules, both free of I/O. The linter forbids it and `test/contract` to import `internal/`.
- CI: lint, sqlc check, tests with `-race`, the race suite 3 times, build, `make dev`, a short simulation, and `make contract FINISHED_ONLY=1`.

`make contract` without that flag stays red until M5 and M7 have behaviour tests.

## Decisions

- **New orders go before waiting ones** (`dispatch_jobs.waiting`, section 7; the user's choice). With 2,500 waiting orders and 8 workers a new one is offered within about 0.02s. Before, it got no offer within 20s. `TestNewOrderIsNotStarved`.
- **Waiting orders take turns** (`LeaseJob`, section 7). Among them the one that has been due for longest goes first, and the longest-waiting one only within the same second. With `ready_at` alone, 600 leftovers of an earlier run at the same place kept 8 workers so busy that an order that had waited once was never tried again, although a rider of its own batch was free. `TestEveryWaitingOrderGetsItsTurn`.
- **Every call to `/api/eval/actors` is a batch** (`users.eval_batch`, section 6; the user's choice). It outranks refused and seeded, and riders of another batch count as a last resort for the 5 km circle too, so the search looks up to 8 km for a rider of the order's own batch first. `TestLeftoverRidersComeLast`, `TestLeftoverOrdersLeaveTheNextTestAlone`, `TestBatchesThatStillMatch`.
- **The two fixes share migration 00003.** Neither touches a lock or a guard.
- **Simulator, lost orders:** every order that is created and not delivered when `--wait` is over counts as lost, also one that still waits for a rider. From outside there is no telling a slow dispatch from one that dropped the order.
- **Simulator, no false alarms:** a rider holds an order from the answer to the accept until the request that ends it is sent. The server held it for longer on both sides.
- **Simulator, `--speed`** is in metres per second, 25 by default, about three times as fast as a scooter in town, so that a run takes minutes.
- **Simulator, `--seed`** repeats the choices, not the ids: event ids are global, so a second run with the same ones would never pay its orders.
- **`G2_simulator` in the contract tests** uses riders who answer every offer, to stay under a minute. The runs in CI and in `race-check` have riders who don't.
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

- **READY orders are never dropped.** Leftovers of old test runs are tried again and again for ever. New orders don't notice, but every waiting order has to share the workers with them. Measured with 8 workers, Docker on a laptop, and all leftovers at the same place: a waiting order got a rider who had become free within about 1.5s with 1,000 leftovers, and 7s with 2,500.
- **A leftover rider can still cost an order 30s.** When all riders of its own batch are full, an order in its first minute as READY may be offered to a rider of an earlier run who was seen within the last minute. Nobody answers. It follows from the 60s rule, and ends a minute after the earlier run. The other way round, a leftover order can take a rider of the new run during its own first minute.
- **Batches can't help when riders and restaurants come from separate calls.** Such an order has no riders of its own, so everybody nearby will do, leftovers included.
- **In a lasting shortage new orders win.** They are tried at once and go first, so an old order can wait until the stream of new ones thins out.
- **Many workers at one hotspot lose many races.** They all pick the nearest free rider, one transaction each, and queue on that rider's row. On one slow CPU with `-race`, slow ticks tried 8 full riders on average and 23 at most, and took up to 5s. It is safe, and an order whose tick runs out of time is tried again when its lease ends. Reloading the free riders after 1 lost race instead of 10 was tried and did not help.
- Nothing is published to Redis when an order changes. M5 needs `order:{id}`, after the commit.
- The race test that restarts Redis needs Docker. It is skipped when `TEST_REDIS_URL` is set.
- `promised_at` is never set. The ETA step needs to decide it, and "why is it late?" depends on it.
- Menus can't be changed after registration.
- Tokens can't be revoked. No rate limits yet (section 11).
- The server has a 30s write timeout. The SSE route must clear it with `http.NewResponseController(w).SetWriteDeadline(time.Time{})`.

## What's next

Step 5: live tracking and ETA (M5), ARCHITECTURE section 8. Publish `order:{id}` after the commit of every transition, assignment, expiry and cancellation. `rider:{id}:loc` is already published by every ping, and the channel carries the store's key prefix. The simulator could then subscribe to a few orders as their customers do.
