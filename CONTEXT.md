# CONTEXT

Living state. Rewrite it at the end of every step; don't append.

## Current state

Step 1 (foundation) is built on branch `step-1-foundation`. There is no order, payment, rider, dispatch, tracking or support logic yet: those packages hold only a `doc.go`.

Working:
- `tomato serve` and `tomato migrate [up|down|status]`; dev stack with `make dev`.
- The whole schema of ARCHITECTURE section 4, in `db/migrations/00001_init.sql`.
- Register, login, 24h JWTs, and the guards `Authenticate`, `RequireRole`, `RequireSelf`, `RequireOwner` in `internal/auth`.
- The error envelope (`internal/httpapi/respond`), request ids, JSON logs, panic recovery, `/healthz`, `/readyz`, `/docs`, graceful shutdown.
- CI: lint, sqlc check, tests with `-race`, build, and a smoke test of `make dev`.

`make race` and `make sim` exit non-zero until they have something to run. `make contract` stays red until every brief requirement has a behaviour test. CI runs none of the three yet.

## Decisions

- **Register body.** `role`, `name`, `email`, `password`. Restaurants must send `location {lat, lng}`, because orders copy their pickup point from it. Optional: `prep_minutes` (15), rider `capacity` (2, at most 10).
- **Admins** come from `ADMIN_EMAIL` and `ADMIN_PASSWORD`, applied at every start. Signup with `role: admin` is a 403. An email that belongs to a non-admin stops the server from starting.
- **`RequireRole` does not imply admin.** List `auth.Admin` where admins may act. `RequireOwner` and `RequireSelf` do let admins through.
- **Migrations** run as a one-shot compose service before the app, not inside `serve`.
- **Added to the section 3 layout:** `internal/httpapi/respond` (so modules can write errors without importing the router), `internal/platform/pg/dbgen` (sqlc output), `internal/platform/{logging,reqid}`, `internal/testkit`.
- **`payment_status`** is `PENDING`, `PAID` or `REFUND_DUE`. Section 4 doesn't list the values.
- **413 `BODY_TOO_LARGE`** exists besides the codes in section 12.
- **Tests** each get their own migrated database. Redis is shared, so use keys unique to the test.

## Known gaps

- Tokens can't be revoked, and a token outlives its user if the database is wiped.
- No rate limit on login or register yet (bonus feature, section 11).
- No real route needs a token yet, so the 401 and 403 tests use test-only routes behind the real middleware.
- Section 5 falls back to "the customer's seeded address", but section 4 has no column for one. Needs a migration in the orders or eval-hooks step.
- Section 9 inserts the payment event before it looks up the order. With the foreign key, an unknown order fails that insert with SQLSTATE 23503: map it to 404.
- The server has a 30s write timeout. The SSE route must clear it with `http.NewResponseController(w).SetWriteDeadline(time.Time{})`.

## What's next

Step 2: orders (M2) and payments (M6). State machine, idempotent create, signed webhook, and the `dispatch_jobs` insert in the READY transaction. Decide there how sqlc maps `numeric` for `orders.total`; it is `pgtype.Numeric` now.
