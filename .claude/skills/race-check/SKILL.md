---
name: race-check
description: Prove dispatch is safe under concurrency. Runs the dispatch race tests with -race -count=20, then the simulator, then the SQL invariant queries. Use after any change to dispatch, offers, order status or rider load.
---

# race-check

Run the three parts in order. Keep going after a failure, so that the report is complete.

**The simulator (G2) doesn't exist yet**, so `make sim` exits non-zero on purpose. Report it as NOT RUN, never as passing, until `cmd/sim` is written.

## 1. Race tests

`make race > race.txt 2>&1` takes about 5 minutes and needs Docker. `RACE_COUNT=3` is what CI runs; it is no replacement for 20 after a change to the protocol.

What the tests prove, in `test/race/race_test.go`:

| Test | Proves |
|---|---|
| `TestEverybodyAtOnce` | 300 orders for 200 slots, two copies of the app: one rider per order, nobody over capacity, no leaked slot, every order finished, 0 deadlocks |
| `TestLateAcceptWithoutWorkers` | A late accept is a 409 even when nothing has expired the offer |
| `TestNearestFirstThenTheNext` | Nearest first, then the second nearest |
| `TestSilentRiderGetsNoOffers` | Offline is decided without the sweeper |
| `TestOrderWaitsForTheFirstRider` | No rider: the order waits, and is offered within 2s of the first ping |
| `TestWorkerDiesAfterLeasing`, `TestWorkerDiesBeforeCommitting` | A dead worker costs time, not an order or a slot |
| `TestRedisRestart` | Dispatch recovers when riders ping again |
| `TestRidersWhoPingBeatSeededRiders` | Seeded riders come last, even 60 of them |
| `TestDeadlocksAreCounted` | The deadlock counter that the first test trusts does move |

Each `TestEverybodyAtOnce` logs what its run contained. A run that "had no ..., so it proves nothing" is a FAIL of the test, not of dispatch: make the load harder, don't delete the check.

After a change to a guard (`load < capacity`, the CHECK on `riders.load`, `one_live_offer`, the order lock), prove that the test still notices: remove the guard in a **scratch copy** of the repo, never in the working tree, and see `TestEverybodyAtOnce` fail.

## 2. Simulator

Needs a running server (`make dev`): `make sim BASE_URL=http://localhost:8080`.

## 3. SQL invariants

Run after the simulator, against the same database. Without a simulator, run them after `make contract` instead, and say so.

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

An empty result against a database with no orders proves nothing, so count what was checked, and the deadlocks with it:

```sh
docker compose exec -T postgres sh -c 'psql -X -U "$POSTGRES_USER" "$POSTGRES_DB" -c "SELECT (SELECT count(*) FROM orders) AS orders, (SELECT count(*) FROM offers) AS offers, (SELECT count(*) FROM offers WHERE status = '"'ACCEPTED'"') AS accepted, (SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()) AS deadlocks"'
```

## Report

| Part | Result | Evidence |
|---|---|---|
| Race tests x20 | pass / FAIL / NOT RUN | last lines of output |
| Simulator | pass / FAIL / NOT RUN | orders, assigned, delivered, stuck |
| Invariants | pass / FAIL / NOT RUN | number of rows, and the rows themselves; how many orders and offers were checked |
