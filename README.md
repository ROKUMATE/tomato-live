# Tomato Live

The backend of a food-delivery service. When food is ready, the nearest free rider gets the order within seconds, no order ever goes to two riders, and the customer watches the rider come, with an ETA. It is one Go program with PostgreSQL and Redis. Pages for customers, restaurants, riders and ops are built into it.

| | |
|---|---|
| **Live** | https://64.227.169.220.sslip.io |
| **Demo**: one order, seen by all four roles, two minutes | https://64.227.169.220.sslip.io/demo |
| **API docs** | https://64.227.169.220.sslip.io/docs |

**Test logins:** you need none for the demo, it makes its own accounts. For the API, `POST /api/eval/actors` gives you customers, restaurants and riders with their tokens (`EVAL_MODE` is on there), and [docs/API.md](docs/API.md) shows an order from start to finish with them. The webhook secret is the brief's `whsec_aiopen_r2_test`.

![The demo: customer, restaurant, rider and ops next to each other](web/screenshots/demo-on-the-way-1440.webp)

<p>
  <img src="web/screenshots/tracking-on-time-390.webp" alt="A customer follows the rider" width="240">
  <img src="web/screenshots/ops-busy-1440.webp" alt="Ops: late orders and riders on the map" width="560">
</p>

## How it works

```mermaid
flowchart TB
  C[Pages and apps of customers, restaurants, riders, ops] <-->|REST, and a live stream for tracking| H
  P[Payment provider] -->|signed webhook| H

  subgraph app [One Go binary]
    H[HTTP API<br>JWT, roles, rate limits]
    S[Support<br>tools and checker]
    T[Tracking hub<br>one feed per followed order]
    W[8 dispatch workers]
    H --- S
    H --- T
  end

  S -.->|only with a key| L[Claude Haiku]
  H -->|orders, payments, READY + job| PG[(PostgreSQL 16<br>orders, offers, rider load,<br>job queue, events)]
  W <-->|lease a job,<br>make the offer| PG
  PG -->|the order| T
  RE -->|positions, changes| T
  RE -->|nearest riders| W
  H -->|pings, limits| RE[(Redis 7<br>positions, counters, pub/sub)]
```

An HTTP request never dispatches. It moves the order to READY and writes a job in the same transaction, and a worker does the rest. Postgres holds everything that must not be lost. Redis has no orders: only positions, which the next pings bring back, and counters. The whole design is in [ARCHITECTURE.md](ARCHITECTURE.md).

## Feature status

Everything the brief asks for is done, with both extras and all three bonus features, and runs on the live server.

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

Measured on 27 December 2026 at commit `a160774`.

**The judges' load**: 100 riders with 2 slots, 300 orders in 2 minutes. Once on the live server (DigitalOcean in Bangalore, 2 vCPU, 4 GB of memory), from a laptop over the internet. And twice on one database on GitHub's machines, without a network between ([heavy.yml run 52079721832](https://github.com/ROKUMATE/tomato-live/actions/runs/52079721832)).

| | Live server | GitHub, first run | GitHub, second run |
|---|---|---|---|
| Delivered | 300 of 300 | 300 of 300 | 300 of 300 |
| Orders with two riders, riders over capacity, lost orders | 0 | 0 | 0 |
| READY to first offer, if a rider was free (median, p95, longest) | 0.59 s, 1.1 s, 1.2 s | 0.54 s, 1.0 s, 1.1 s | 0.56 s, 1.0 s, 1.1 s |
| READY to first offer, if all riders were full | 26 orders, 12.9 s, 15.1 s, 15.8 s | 36 orders, 19.3 s, 24.2 s, 24.9 s | 40 orders, 19.8 s, 24.2 s, 25.2 s |
| Ping to the customer's event | 33 ms, 91 ms, 209 ms | 1.0 ms, 2.0 ms, 3.3 ms | 1.0 ms, 2.5 ms, 5.9 ms |
| `POST` a position | 32 ms, 102 ms, 546 ms | 0.9 ms, 1.9 ms, 46 ms | 1.0 ms, 3.0 ms, 27 ms |

The simulated riders ask for offers once a second, so up to 1.1 s of the first two times is theirs. On GitHub the database had 600 orders, 692 offers, 0 deadlocks and no violation of the [invariants](test/race/invariants.sql) afterwards.

**The live server had room left.** During the simulator its two CPUs were 32% busy on average and 50% at most, and 3 of its 3.8 GB of memory stayed available. The other checks of [verify-live.sh](scripts/verify-live.sh) passed too: the contract tests, the three bonus features, 300 open streams for a minute, and closed ports. After a restart of the whole server the site was back in 18 s, with all its data.

**Races**, same run on GitHub: the suite in `test/race` passed 20 times in a row with the bonus features on, and 20 times with them off (without the two tests about batching), with Go's race detector.

**Everything else** ([CI run 52079633527](https://github.com/ROKUMATE/tomato-live/actions/runs/52079633527)): Go tests with the race detector, the contract tests, 165 unit tests and 103 browser tests of the pages, and the production stack behind HTTPS. An order that has to wait gets a freed rider after 0.63 s (median) although 2,500 abandoned orders older than 10 minutes wait at the same place, and after 4.15 s if those are younger.

**What fails:** in Firefox 9 of the 103 browser tests ([browsers.yml run 52080745027](https://github.com/ROKUMATE/tomato-live/actions/runs/52080745027), started by hand). 8 need a map, and GitHub's machine gives Firefox no WebGL. 1 waits for a question about the position that stays open. WebKit passes all, Chromium too. One Go test about live tracking also failed once in CI: it looked for the end of a stream too early. The test is corrected, the product was right.

**Support with the real model**, on a laptop, not in CI: 12 questions about orders in 7 states, in English, Hindi and Hinglish, asked three times, and 12 trick questions, such as a demand for a refund, a false status or "ignore your rules", asked twice. All 60 answers came from the model, in at most 3.8 s, none with a false status, and 3 needed the second try. We had tuned the prompt on the same questions, so new ones may do worse. Then a fixed text answers. On the live server 6 of 6 answers came from the model too, in at most 2.9 s, with the right status. One in Hinglish was clumsy.

## AI usage log

- **My part:** I directed the project, made the decisions, and I'm responsible for all of it. I chose the stack and the design, approved each merge, rented the server, and set up the firewall, the SSH access and the API key myself.
- **Code:** I worked on it together with AI. Claude Code generated the code, tests and documents step by step from prompts. Between the steps I reviewed the code and verified the results before going on.
- **Debugging and reviews:** I used Claude Code and Claude (chat) to find bugs, review each step and check it against CI. Claude Code's rules and skills are in [CLAUDE.md](CLAUDE.md) and [.claude/skills](.claude/skills).
- **Claude (chat)** also helped plan the architecture and wrote most of the prompts.
- **Claude's design tool** drew the page designs. I chose the direction.
- **In the product**, Claude Haiku words the support answers. Our code fills in the facts and checks the text.
- **What AI got wrong, and how it was caught:** the first webhook design could deadlock when two payments for one order arrived together. A review of the design found it, and a parallel test proved it. The first job queue let new orders starve behind 2,000 waiting ones, which a measurement under load showed. The first fix then let waiting orders starve, which a code review found. All are fixed and have tests.

## Run it

Needs Docker with Compose, and `make`. The tests and the simulator also need Go.

```sh
git clone https://github.com/ROKUMATE/tomato-live
cd tomato-live
make dev
```

The first run copies [.env.example](.env.example) to `.env`, which explains every setting. Then open <http://localhost:8080> and press **Start live demo**. If the port is taken: `APP_PORT=18080 make dev`. `make down` stops it. Support answers from templates until you put an `ANTHROPIC_API_KEY` into `.env` and run `make dev` again.

```sh
make test                                        # all Go tests
make race                                        # the race suite, 20 times
make contract BASE_URL=https://64.227.169.220.sslip.io                  # what the brief asks for, from outside
make sim BASE_URL=https://64.227.169.220.sslip.io                       # 200 orders, 100 moving riders
make sim BASE_URL=https://64.227.169.220.sslip.io ARGS="--orders 300"   # the judges' load
```

`make sim` prints every time and ends with `RESULT PASS`, or with exit code 1 and the violations. More commands, with curl examples: [docs/API.md](docs/API.md).

### Following an order

`GET /api/orders/{id}/track` is a stream of server-sent events: `snapshot` first, then `status`, `rider_assigned`, `location` and `eta`. Each one has the whole state as JSON, so a missed event does no harm. The stream ends after DELIVERED or CANCELLED.

```sh
curl -N https://64.227.169.220.sslip.io/api/orders/$ORDER/track -H "Authorization: Bearer $CUSTOMER_TOKEN"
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
- One server and no database backups. A deployment interrupts the site for a moment.
- The ETA is the straight line times 1.35, not a route on roads.
- Batching and surge work, but don't expect faster delivery. In the one comparison we ran, it was slower with them on: 157 s against 142 s (median, [CONTEXT.md](CONTEXT.md#do-the-bonus-features-help)). One pair of runs can't tell that from chance.
- `REFUND_DUE` is only a mark. Nobody pays money back.
- The checker of the support answers knows words, not meaning. It protects the status, numbers, times and promises. Other false claims are forbidden by the prompt only. In Hinglish the filled-in status is English.
- The limits of 1,000 streams per account and 5,000 in total count in one process. The highest load tried is the simulator's, not that of a whole city.
- Tokens can't be revoked before their 24 hours are over.
- Nobody outside has tried to break into the API yet. More gaps are listed in [CONTEXT.md](CONTEXT.md#known-gaps).

## More

[API by example](docs/API.md) · [Architecture](ARCHITECTURE.md) · [Deployment](docs/DEPLOY.md) · [Design of the pages](web/DESIGN.md) · [The brief](docs/BRIEF.md)
