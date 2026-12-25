---
name: race-check
description: Prove dispatch is safe under concurrency. The dispatch race tests with -race -count=20, the simulator and the SQL invariant queries, run on GitHub by heavy.yml. Use after any change to dispatch, offers, order status or rider load.
---

# race-check

**On GitHub, by default.** The laptop overheats (CLAUDE.md "Laptop"). `heavy.yml` runs all three parts on the pushed commit, so commit and push first:

```sh
gh workflow run heavy.yml --ref "$(git branch --show-current)"
gh run list --workflow heavy.yml --limit 1        # its id, after a few seconds
gh run watch ID --exit-status                     # about 20 minutes
gh run view ID --log                              # or --log-failed
```

Fill in the report below from that log, and give the run's address. Jobs `race (on)` and `race (off)` are part 1, job `sim` is parts 2 and 3.

**Here, only if the user asks.** Run the three parts in order. Keep going after a failure, so that the report is complete.

## 1. Race tests

`make race > race.txt 2>&1` takes about 7 minutes and needs Docker. Then the same with `FLAGS=off`, which turns the bonus features off. Not both at once: they would slow each other down. `RACE_COUNT=3` is what CI runs; it is no replacement for 20 after a change to the protocol.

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
| `TestBatchWhileTheFirstOrderEnds` | The first order of a pair is cancelled or delivered while the second is offered or accepted: 0 deadlocks |
| `TestOneSlotForTwoOrdersOfARestaurant` | Batching wants two orders on one rider, and the guard lets one in |
| `TestDeadlocksAreCounted` | The deadlock counter that the first test trusts does move |

Each `TestEverybodyAtOnce` logs what its run contained. A run that "had no ..., so it proves nothing" is a FAIL of the test, not of dispatch: make the load harder, don't delete the check.

After a change to a guard (`load < capacity`, the CHECK on `riders.load`, `one_live_offer`, the order lock), prove that the test still notices: remove the guard in a **scratch copy** of the repo, never in the working tree, and see `TestEverybodyAtOnce` fail.

## 2. Simulator

Needs a running server (`make dev`) with `EVAL_MODE=true`. This is the judges' load, and takes about 5 minutes:

```sh
make sim BASE_URL=http://localhost:8080 ARGS="--riders 100 --orders 300 --duration 2m"
```

Run it twice without wiping the database: the second run proves that leftovers don't matter. A short version, as in CI: `ARGS="--riders 20 --orders 60 --duration 20s --speed 200 --wait 3m"`. Other flags: `ARGS=-h`.

It knows the server by its HTTP API only, so it runs against a deployment too. It exits with 1, and that is a FAIL, on any violation, 5xx or lost order. It then names the orders and riders:

| Violation | Meaning |
|---|---|
| `double_assignment` | Accepts of two offers for one order were both answered with 200 |
| `over_capacity` | A rider held more accepted orders than their capacity |
| `lost_order` | An order was created and not delivered in time. READY without a rider at the end: dispatch dropped it, or `--wait` was too short for the load |
| `duplicate_create`, `one_order_for_two_creates` | Idempotent creation is broken |
| `wrong_batch` | An offer names another order that its rider had not accepted |
| `late_accept_won` | An accept 31s after the offer was seen got a 200 |
| `wrong_status`, `wrong_rider` | At the end the server says something else than it told us during the run |
| `missed_status`, `status_out_of_order` | A customer who follows their order did not see every status once, in order |
| `no_location` | A rider moved and pinged, and the follower saw no location within 5s |
| `no_stream`, `stream_ended_early`, `stream_not_ended` | The stream did not open, closed before the last status, or stayed open after it |
| `unexpected_answer` | A request got a status it should not get. The detail has the answer |

What to read besides the result:
- `first offer`, `a rider was free`: this is dispatch itself. Above about 2s something is wrong, even if the run passed. Up to 1.1s is the riders' polling.
- `it had to wait for a rider` is about supply, not speed.
- `REPEATS` and `OFFERS … expired` must not be 0, or the run was too gentle.

## 3. SQL invariants

Run after the simulator, against the same database.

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
| Simulator, both runs | pass / FAIL / NOT RUN | orders created and delivered, violations, p95 of the first offer when a rider was free |
| Invariants | pass / FAIL / NOT RUN | number of rows, and the rows themselves; how many orders and offers were checked |
