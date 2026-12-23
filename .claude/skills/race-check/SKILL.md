---
name: race-check
description: Prove dispatch is safe under concurrency. Runs the dispatch race tests with -race -count=20, then the simulator, then the SQL invariant queries. Use after any change to dispatch, offers, order status or rider load.
---

# race-check

**Status: stub.** The invariant queries are real and tested. The race tests and the simulator don't exist yet, so `make race` and `make sim` exit non-zero on purpose. Report them as NOT RUN, never as passing.

Run the three parts in order. Keep going after a failure, so that the report is complete.

## 1. Race tests

`make race` runs `go test -race -count=20 ./test/race/...`.

## 2. Simulator

Needs a running server (`make dev`): `make sim BASE_URL=http://localhost:8080`.

## 3. SQL invariants

Run right after the simulator, against the same database:

```sh
docker compose exec -T postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" "$POSTGRES_DB"' < test/race/invariants.sql
```

`test/race/invariants.sql` returns one row per violation, and no rows when all is well:

| `invariant` | Meaning |
|---|---|
| `two_accepted_offers` | An order has more than one ACCEPTED offer |
| `load_over_capacity` | A rider's load is above capacity or below zero |
| `load_mismatch` | `load` differs from pending offers + accepted, undelivered orders |

The query is one statement, so it sees one snapshot and is valid while dispatch is running.

## Report

| Part | Result | Evidence |
|---|---|---|
| Race tests x20 | pass / FAIL / NOT RUN | last lines of output |
| Simulator | pass / FAIL / NOT RUN | orders, assigned, delivered, stuck |
| Invariants | pass / FAIL / NOT RUN | number of rows, and the rows themselves |

An empty result against a database with no orders proves nothing: say how many orders and offers were checked.
