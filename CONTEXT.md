# CONTEXT

Living state. Rewrite it at the end of every step; don't append.

## Current state

Steps 1 (foundation) and 2 (orders, payments, eval actors) are built. Step 2 is on branch `step-2-orders-payments`. Rider locations, dispatch, tracking and support don't exist yet: those packages hold only a `doc.go`.

Working:
- Accounts, 24h JWTs and the guards in `internal/auth`. Error envelope, health checks, `/docs`, graceful shutdown.
- **Orders** (`internal/orders`): idempotent create, reads, lists, restaurants with menus. `orders.Transition` is the only code that changes a status. READY writes a `dispatch_jobs` row, which nothing consumes yet.
- **Payments** (`internal/payments`): signed webhook, and a mock provider that calls it over HTTP.
- **Eval actors** (`internal/evalhooks`), only with `EVAL_MODE=true`. `STEP 3 HOOK` marks where to seed rider locations.
- CI: lint, sqlc check, tests with `-race`, build, `make dev`, and `make contract FINISHED_ONLY=1`.

`make contract` without that flag stays red until every brief requirement has a behaviour test. `make race` and `make sim` still exit non-zero: there is nothing to run.

## Decisions

- **Webhook lock order (changed ARCHITECTURE section 9).** The order is locked before the payment event is inserted. The insert's foreign key takes KEY SHARE on the order, so with the old sequence two events for one order each held KEY SHARE and waited for the other's FOR UPDATE: a deadlock, and a 500. `TestTwoEventsPerOrderInParallelDoNotDeadlock` failed with 40P01 on the old sequence. The same trap waits for anything that inserts an offer, event or job before locking its order.
- **Order of checks on a status change:** not yours 403, then impossible move 409, then wrong role 403, then unpaid 409.
- **Request hash** covers the whole JSON body, even fields we ignore, but not spacing or key order. A replay is looked up before pricing, so a menu change can't break a retry.
- **Default menu price** is that of the menu's first dish. An item given by name takes the client's price in EVAL_MODE, and the menu's otherwise.
- **A `delivery_address` sent as text** is ignored and the stored address is used (the user's choice). With neither, 400. The code also does this for text in `dropoff`, `delivery_location` and `drop`, which the user has not decided: open question.
- **Menus** come from an optional `menu` at registration (the user's choice). The server numbers the dishes `m1`, `m2`…
- **Cancelling leaves the dispatch job** for the worker to delete, as section 7 step A says.
- **Mock payments** use event id `evt_mock_<order id>`, so paying twice is a replay. The route exists only with `MOCK_PAYMENTS=true` (off in code, on in `.env.example`), because it lets customers pay without money. The judges' deployment needs it on. Found by the security review.
- **Lists** use `limit` and an opaque `cursor`, and need a token.
- **Register:** restaurants must send `location`. Admins come only from `ADMIN_EMAIL` and `ADMIN_PASSWORD`.
- **`RequireRole` does not imply admin**; `RequireOwner` and `RequireSelf` let admins through.
- **Pools:** `DB_MAX_CONNS` is 30; compose Postgres allows 200 connections. Tests need a server that allows about 300 (the containers allow 500).
- **Packages beyond the section 3 layout:** `httpapi/respond`, `httpapi/page`, `menu`, `platform/{money,geo,logging,reqid,pg/dbgen}`, `testkit`.

## Known gaps

- PICKED_UP and DELIVERED are tested in process with a rider assigned in the database. Over HTTP they need dispatch, so their contract test belongs to M4.
- `promised_at` is never set. The ETA step needs to decide it, and "why is it late?" depends on it.
- Menus can't be changed after registration.
- Tokens can't be revoked. No rate limits yet (section 11).
- The server has a 30s write timeout. The SSE route must clear it with `http.NewResponseController(w).SetWriteDeadline(time.Time{})`.

## What's next

Step 3: rider locations (M3) and dispatch (M4). The ping script, offline detection, the worker of section 7, the offers endpoints, seeding at `STEP 3 HOOK`, and the real race suite in `test/race`. `offerOnce` in `internal/httpapi/orders_test.go` is a stand-in for the worker: replace it.
