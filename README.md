# Tomato Live

The backend of a food-delivery service. When food is ready, the nearest free rider gets the order within seconds, no order ever goes to two riders, and the customer watches the rider come, with an ETA. It is one Go program with PostgreSQL and Redis. Pages for customers, restaurants, riders and ops are built into it.

| | |
|---|---|
| **Live** | LIVE_URL |
| **Demo**: one order, seen by all four roles, two minutes | LIVE_URL/demo |
| **API docs** | LIVE_URL/docs |

<!-- On deployment day: replace LIVE_URL in this file and in docs/WALKTHROUGH.md, and make the repository public. -->

For your tests: `EVAL_MODE` is on there, so `POST /api/eval/actors` creates accounts, and the webhook secret is the brief's `whsec_aiopen_r2_test`.

![The demo: customer, restaurant, rider and ops next to each other](web/screenshots/demo-on-the-way-1440.webp)

<p>
  <img src="web/screenshots/tracking-on-time-390.webp" alt="A customer follows the rider" width="240">
  <img src="web/screenshots/ops-busy-1440.webp" alt="Ops: late orders and riders on the map" width="560">
</p>

## How it works

```mermaid
flowchart LR
  C[Customer] & K[Restaurant] & R[Rider] & O[Ops] -->|REST| H
  H -->|live stream, SSE| C
  P[Payment provider] -->|signed webhook| H

  subgraph app [One Go binary]
    H[HTTP API<br>JWT, roles, rate limits]
    T[Tracking hub<br>one feed per followed order]
    W[8 dispatch workers]
    S[Support<br>tools and checker]
    H --- T
    H --- S
  end

  H -->|orders, payments,<br>READY + job in one transaction| PG[(PostgreSQL 16<br>orders, offers, rider load,<br>dispatch_jobs, events)]
  PG -->|lease a job, SKIP LOCKED| W
  W -->|reserve a slot, make the offer| PG
  H -->|pings, one Lua script| RE[(Redis 7<br>positions, limits, pub/sub)]
  RE -->|nearest riders| W
  RE -->|positions, order changed| T
  PG -->|the order's state| T
  S -.->|only with a key| L[Claude Haiku]
```

An HTTP request never dispatches. It moves the order to READY and writes a job in the same transaction, and a worker does the rest. Postgres holds everything that must not be lost. Redis has no orders: only positions, which the next pings bring back, and counters. The whole design is in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## What the brief asks for

| | How it works | Code | Test |
|---|---|---|---|
| **M1** Auth, roles | JWT for 24 hours, four roles, input checked field by field, one error format on every route | [auth](internal/auth/middleware.go), [respond](internal/httpapi/respond/respond.go) | [`TestProtectedRoutes`](internal/httpapi/api_test.go), [`TestErrorsOutsideHandlersUseTheEnvelope`](internal/httpapi/api_test.go) |
| **M2** Orders | One function changes a status, with the order locked. A unique key per customer stops duplicates | [transition.go](internal/orders/transition.go), [create.go](internal/orders/create.go) | [`TestEveryTransition`](internal/httpapi/orders_test.go), [`TestParallelCreatesWithOneKeyMakeOneOrder`](internal/httpapi/orders_test.go) |
| **M3** Locations | A ping is one Lua script in Redis and never touches Postgres. 60 s of silence is offline | [ping.lua](internal/riders/ping.lua), [store.go](internal/riders/store.go) | [`TestPingNeverTouchesPostgres`](internal/httpapi/riders_test.go), [`TestSilentRidersAreOfflineWithoutTheSweeper`](internal/riders/store_test.go) |
| **M4** Dispatch | A queue in Postgres. The nearest rider with room within 5 km, then 8 km, gets an offer for 30 s, then the next one. The slot is reserved when the offer is made | [steps.go](internal/dispatch/steps.go), [dispatch.sql](db/queries/dispatch.sql) | [`TestEverybodyAtOnce`](test/race/race_test.go), [`TestNearestFirstThenTheNext`](test/race/race_test.go) |
| **M5** Tracking | Server-sent events with status, position and ETA. Every event holds the whole state | [hub.go](internal/track/hub.go), [eta](internal/track/eta/eta.go) | [`TestFollowAnOrderFromPlacedToDelivered`](internal/httpapi/track_test.go), [`Test500ClientsOn100Orders`](internal/httpapi/track_test.go) |
| **M6** Payments | HMAC over the raw body, 5 minutes of tolerance. The event's id is a primary key, written together with its effect. Only a payment gets an order accepted | [signature.go](internal/payments/signature.go), [webhook.go](internal/payments/webhook.go) | [`TestWebhookRejects`](internal/httpapi/payments_test.go), [`TestSameEventInParallelCountsOnce`](internal/httpapi/payments_test.go) |
| **M7** Support | A language model calls tools and words the answer. Our code fills in the status, the ETA and the reason, and refuses a text that claims another status. Why an order is late is decided by rules, and ops read it at `GET /api/ops/delays` | [llm.go](internal/support/llm.go), [check.go](internal/support/check.go), [delay.go](internal/support/delay.go) | [`TestInventedStatusIsReplaced`](internal/httpapi/support_test.go), [`TestToolsCheckAccess`](internal/httpapi/support_test.go), [`TestDelayRules`](internal/support/delay_test.go) |
| **G1** Race tests | Two copies of the app on one database, offers of 0.6 s, late accepts, cancels, workers that die | [test/race](test/race/race_test.go) | [`TestEverybodyAtOnce`](test/race/race_test.go), [`TestWorkerDiesBeforeCommitting`](test/race/race_test.go) |
| **G2** Simulator | 100 riders who move, over HTTP only. It fails on a double assignment, an overloaded rider or a lost order | [cmd/sim](cmd/sim/run.go) | [`TestBrief`](test/contract/contract_test.go) (`G2_simulator`) |
| **Bonus** Batching | A rider who is about to fetch an order gets the next one from that restaurant too, if the customers are within 1.5 km (3 km in a surge) | [search.go](internal/dispatch/search.go) | [`TestBatching`](internal/dispatch/batching_test.go), [`TestETAOfAPair`](internal/track/route_test.go) |
| **Bonus** Surge | Where at least 5 orders wait, and more than 1.5 for each free slot, the search goes up to 12 km instead of 8 | [surge.go](internal/surge/surge.go) | [`TestSurgeReachesFurther`](internal/dispatch/surge_test.go), [`TestWhenItSurges`](internal/surge/grid_test.go) |
| **Bonus** Rate limits | A bucket per account, or per address before login. 429 with `Retry-After` | [ratelimit.go](internal/ratelimit/ratelimit.go) | [`TestFloodIsLimitedAndThenWorksAgain`](internal/httpapi/limits_test.go), [`TestEveryRouteHasItsLimit`](internal/httpapi/limits_test.go) |

[`TestBrief`](test/contract/contract_test.go) checks everything but the races and the ops report from outside, against any server with `EVAL_MODE=true`. The bonus features have a flag each, and a script that shows them live: `scripts/demo-batching.sh`, `demo-surge.sh` and `demo-ratelimit.sh`, each followed by the URL.

## The three questions

**How do you prevent double assignment?** Three layers, all in Postgres:
1. Everything that changes an order [locks its row first](internal/orders/transition.go#L101), so two workers, or an accept and a cancel, go one after the other.
2. [A unique index](db/migrations/00001_init.sql#L100) allows one open or accepted offer per order. Even a bug could not store a second one.
3. A rider's slot is reserved [when the offer is made](db/queries/dispatch.sql#L85), with `load < capacity` in the same statement, and [a CHECK constraint](db/migrations/00001_init.sql#L33) behind it.

Tested by [`TestEverybodyAtOnce`](test/race/race_test.go): 300 orders, 100 riders, every order at once.

**What happens when a rider accepts after the timeout?** They get a 409 `OFFER_EXPIRED`. [The accept itself](db/queries/dispatch.sql#L131) compares the deadline with the database's clock, so it doesn't matter whether a worker has noticed the timeout yet. If both come at the same moment, the order's lock lets one go first. [`TestLateAcceptWithoutWorkers`](test/race/race_test.go), [`TestAnswerAfterTheDeadline`](internal/httpapi/riders_test.go).

**How do location writes scale?** A ping overwrites a few small values in Redis with [one script](internal/riders/ping.lua#L14), in one round trip. Nothing is appended, so memory grows with the number of riders, not of pings. When one Redis is no longer enough, the map can be split by city zone. That is planned, not built. [`TestPingNeverTouchesPostgres`](internal/httpapi/riders_test.go).

## Results

Measured on 26 December 2026 at commit `bfb8538`, on GitHub's machines. The stream limit for the whole process, a warning on the rider's page and the model's second try came after it, with tests of their own.

**The judges' load, twice on one database** ([heavy.yml run 51914494668](https://github.com/ROKUMATE/tomato-live/actions/runs/51914494668)): 100 riders with 2 slots, 300 orders in 2 minutes. GitHub shows this run as failed, because of Firefox (below). Its jobs `sim`, `race (on)` and `race (off)` passed.

| | First run | Second run |
|---|---|---|
| Delivered | 300 of 300 | 300 of 300 |
| Orders with two riders, riders over capacity, lost orders | 0 | 0 |
| READY to first offer, if a rider was free (median, p95, longest) | 0.53 s, 1.0 s, 1.1 s | 0.53 s, 1.0 s, 1.1 s |
| READY to first offer, if all riders were full | 32 orders, 9.7 s, 18.7 s, 19.2 s | 33 orders, 20.0 s, 23.4 s, 23.7 s |
| Ping to the customer's event | 1.5 ms, 4.2 ms, 9.3 ms | 1.5 ms, 3.1 ms, 7.5 ms |
| `POST` a position | 1.3 ms, 4.4 ms, 65 ms | 1.2 ms, 3.2 ms, 58 ms |

The simulated riders ask for offers once a second, so up to 1.1 s of the first two times is theirs. Afterwards the database had 600 orders, 719 offers, 0 deadlocks and no violation of the [invariants](test/race/invariants.sql).

**Races**, same run: the suite in `test/race` passed 20 times in a row with the bonus features on, and 20 times with them off (without the two tests about batching), with Go's race detector.

**Everything else** ([CI run 51912351579](https://github.com/ROKUMATE/tomato-live/actions/runs/51912351579)): Go tests with the race detector, the contract tests, 160 unit tests and 102 browser tests of the pages, and the production stack behind HTTPS. An order that has to wait gets a freed rider after 0.67 s (median) although 2,500 abandoned orders older than 10 minutes wait at the same place, and after 5.45 s if those are younger.

**What went wrong there:** in Firefox 9 of the 102 browser tests fail on GitHub's machine: 8 need a map and it has no WebGL, 1 waits for a question about the position that stays open. WebKit passes all. The CI run needed a second try, because Docker Hub answered the first with a 502.

**Support with the real model**, on a laptop, not in CI: 12 questions about orders in 7 states, in English, Hindi and Hinglish, asked three times, and 12 trick questions, such as a demand for a refund, a false status or "ignore your rules", asked twice. All 60 answers came from the model, in at most 3.8 s, none with a false status, and 3 needed the second try. We had tuned the prompt on the same questions, so new ones may do worse. Then a fixed text answers.

## Run it

Needs Docker with Compose, and `make`. The tests and the simulator also need Go.

```sh
git clone https://github.com/ROKUMATE/tomato-live
cd tomato-live
make dev
```

Then open <http://localhost:8080> and press **Start live demo**. If the port is taken: `APP_PORT=18080 make dev`. `make down` stops it. Support answers from templates until you put an `ANTHROPIC_API_KEY` into `.env` and run `make dev` again.

```sh
make test                                        # all Go tests
make race                                        # the race suite, 20 times
make contract BASE_URL=LIVE_URL                  # what the brief asks for, from outside
make sim BASE_URL=LIVE_URL                       # 200 orders, 100 moving riders
make sim BASE_URL=LIVE_URL ARGS="--orders 300"   # the judges' load
```

`make sim` prints every time and ends with `RESULT PASS`, or with exit code 1 and the violations. More commands, with curl examples: [docs/API.md](docs/API.md).

### Following an order

`GET /api/orders/{id}/track` is a stream of server-sent events: `snapshot` first, then `status`, `rider_assigned`, `location` and `eta`. Each one has the whole state as JSON, so a missed event does no harm. The stream ends after DELIVERED or CANCELLED.

```sh
curl -N LIVE_URL/api/orders/$ORDER/track -H "Authorization: Bearer $CUSTOMER_TOKEN"
```

`EventSource` can't send headers, so this one route also takes `?access_token=`. An example in JavaScript is in [docs/API.md](docs/API.md#follow-an-order-live).

## Where the brief was open

- **Who accepts an order?** The payment does. A restaurant that also posts ACCEPTED gets a 200 and changes nothing. Before the payment it is a 409.
- **Who may cancel?** The customer until READY, the restaurant and admins until PICKED_UP. A paid order is then marked `REFUND_DUE`.
- **An assigned order stays READY**, with a `rider_id`. The brief's list has no status between.
- **The amount in a webhook is in rupees.** Paise are a 422, because 24000 could also be a wrong amount.
- **Riders from `/api/eval/actors`** are placed within 1 km of `near` at once, or no order could go to them before their first ping. Riders who have really sent a position come first.
- **Each call to `/api/eval/actors` is a test run of its own.** Its orders go to its own riders first, so an earlier run doesn't disturb the next.
- **Prices sent by the client** count only with `EVAL_MODE=true`. Otherwise the menu decides. `EVAL_MODE` and `MOCK_PAYMENTS` are for tests, never for a real shop.
- **A fifth role, `viewer`**, exists only with `EVAL_MODE`. It can read the ops pages for the demo, and sees no registered person's order.
- **Late** means later than the first ETA plus 5 minutes.

## Limitations

- One Redis. While it is away, positions and dispatch stop, and nobody is rate limited. No order is lost, and the riders' next pings fill it again. [`TestRedisGoneFor10Seconds`](internal/httpapi/track_test.go) covers live tracking, [`TestLostRedisIsNotTheSameAsNoRider`](internal/dispatch/dispatch_test.go) the dispatch.
- One server and no database backups. A deployment interrupts the site for about a second, measured on a stand-in for the server.
- The ETA is the straight line times 1.35, not a route on roads.
- Batching and surge work, but don't expect faster delivery. In the one comparison we ran, it was slower with them on: 157 s against 142 s (median, [CONTEXT.md](CONTEXT.md#do-the-bonus-features-help)). One pair of runs can't tell that from chance.
- `REFUND_DUE` is only a mark. Nobody pays money back.
- The checker of the support answers knows words, not meaning. It protects the status, numbers, times and promises. Other false claims are forbidden by the prompt only. In Hinglish the filled-in status is English.
- The limits of 1,000 streams per account and 5,000 in total count in one process. The highest load tried is the simulator's, not that of a whole city.
- Tokens can't be revoked before their 24 hours are over.
- Nobody outside has tried to break into the API yet. More gaps are listed in [CONTEXT.md](CONTEXT.md#known-gaps).

## More

[API by example](docs/API.md) · [Architecture](docs/ARCHITECTURE.md) · [Deployment](docs/DEPLOY.md) · [Design of the pages](web/DESIGN.md) · [Walkthrough](docs/WALKTHROUGH.md) · [The brief](docs/BRIEF.md)
