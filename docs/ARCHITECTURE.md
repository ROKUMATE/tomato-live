# ARCHITECTURE: Tomato Live

Read BRIEF.md first. This file fixes the design decisions. Change one only for a concrete reason, and record it in CONTEXT.md.

## 1. What the problem is really testing

The API is ordinary CRUD. The hard part is four races and one arithmetic trap.

| # | Trap | What goes wrong if you miss it | Our answer |
|---|---|---|---|
| 1 | **300 orders vs 200 slots.** 100 riders × capacity 2 = 200. | At least 100 orders find no free rider. If dispatch drops them, they are never delivered. | A dispatch job lives until its order leaves READY. "No rider" means retry in 1s, never fail. |
| 2 | Two workers pick the same nearest rider | Rider goes over capacity | A slot is reserved by a conditional `UPDATE` when the offer is **made**, not when it is accepted |
| 3 | Accept arrives as the offer times out | Two riders both get a 200 | Accept checks the database clock itself. It doesn't matter whether the expiry job has run yet. |
| 4 | Cancel races with accept | Rider holds a cancelled order, slot leaks | Every order mutation locks the order row first |
| 5 | Webhook retried in parallel | Double processing | Event id is a primary key, inserted in the same transaction as its effect |
| 6 | Rate limiting by IP | The judges' 100 riders share one IP, so you throttle your own evaluation | Limit by token subject, with generous limits |
| 7 | Leftover riders and orders from an earlier test run | They steal the offers, or the riders, of the next test | Every call to `/api/eval/actors` is a batch, and batches keep to themselves. Riders who really pinged rank above riders who were only seeded (section 6) |

## 2. Shape

One Go binary, clear modules. Postgres holds the truth. Redis holds only what can be rebuilt in seconds.

```
 customer / restaurant / rider / ops (React, embedded in the binary)
        │ REST + SSE
 ┌──────▼──────────────────────── tomato (single Go binary) ────────────────┐
 │ httpapi ─ auth ─ ratelimit                                               │
 │   ├─ orders    state machine, idempotency ──┐ same tx: READY + job       │
 │   ├─ payments  HMAC webhook                 │                            │
 │   ├─ riders    ping ──────────► Redis only  │                            │
 │   ├─ track     SSE hub ◄── Redis pub/sub    │                            │
 │   └─ support   LLM + tools + checker        ▼                            │
 │ dispatch worker × 8  ◄──── dispatch_jobs (Postgres queue, SKIP LOCKED)   │
 └──────┬───────────────────────────────┬───────────────────────────────────┘
   PostgreSQL 16                     Redis 7
   orders, offers, riders.load       geo:riders, riders:seen, rider:{id}
   jobs, events, payments            pub/sub: order:{id}, rider:{id}:loc
```

### Why these choices

| Decision | Chosen | Rejected | Reason |
|---|---|---|---|
| Queue | `dispatch_jobs` table with `FOR UPDATE SKIP LOCKED` | Redis Streams, Asynq, Kafka | Marking READY and enqueuing commit together, so a crash can't lose a job. A separate broker needs an outbox to match that. |
| Queue library | ~150 lines of our own | River | River's scheduled jobs are promoted by a periodic sweep, so a 30s expiry can fire late. One row per order is also free dedupe. |
| Assignment lock | Postgres row locks + partial unique index | Redis Redlock | The lock and the data it protects sit in one system. Redlock can expire mid-write. |
| Locations | Redis GEO + sorted set | PostGIS | Pings are overwrites of tiny values. In Postgres each one is a dead tuple to vacuum. |
| Realtime | SSE | WebSocket | Traffic is one-way, it's named in the contract, and it needs no upgrade handling at the proxy |
| Hosting | One always-on VM with Docker Compose | Serverless or sleeping free tiers | The worker must run constantly and SSE connections are long-lived |

**Production** is `docker-compose.prod.yml` on top of `docker-compose.yml`. Caddy ends HTTPS and is the only container that publishes ports, because Docker's firewall rules come before those of `ufw`. It neither collects nor compresses `/api/orders/*/track`, and it never logs a query, since that route takes a token there. A release is an image and a folder named after its commit. `scripts/deploy.sh` builds on the server, migrates, starts, and checks `/readyz` and the commit in `/healthz`. If that fails, the release before starts again, on the new schema. So **a migration must leave a schema that the release before can work with.**

**Go stack:** Go (latest stable), chi, pgx v5, sqlc, goose migrations, go-redis v9, golang-jwt v5, slog, testcontainers-go.
**Web:** Vite, React, TypeScript, Tailwind, TanStack Query, MapLibre GL with OpenFreeMap tiles (no API key).

**Pages** (`httpapi/pages.go`). Only `/`, `/login`, `/demo`, `/rider`, `/restaurant`, `/ops` and `/orders/{id}` return HTML. Every other unknown path keeps the JSON 404. Files with a hash in their name are cached for a year, `index.html` never. A `Content-Security-Policy` allows our own server and the tiles, nothing else. A binary that was built without Node has no pages and says so in its log. The token lives in `sessionStorage`; a link can bring one in its fragment (`#t=…`), which never reaches a server and is removed from the address at once. `/demo` keeps its tokens there too, creates its accounts through `/api/eval/actors` and `/api/eval/viewer`, and plays its riders from the visitor's tab.

## 3. Repository layout

```
cmd/tomato/main.go        serve | migrate
cmd/sim/main.go           simulator (G2)
cmd/demo                  shows each bonus feature on a running server
internal/httpapi          router, middleware, error envelope, openapi.yaml, /docs
internal/auth             JWT, roles
internal/orders           state machine, idempotency, service
internal/payments         signature, webhook, mock provider
internal/riders           location store, offers endpoints
internal/dispatch         queue, worker, candidate search
internal/surge            where riders are scarce
internal/ratelimit        limits per account and per IP address
internal/track            SSE hub, ETA
internal/support          tools, LLM client, checker, delay classifier
internal/evalhooks        /api/eval/actors and /api/eval/viewer (EVAL_MODE only)
internal/platform         config, pg, redis, clock
db/migrations, db/queries
deploy/                   Caddyfile, and the part of the scripts that runs on the server
scripts/                  server setup, deploy, live checks, demos
test/deploy               a container that stands in for the server, to try the scripts
web/                      frontend, built into the binary with go:embed. src/ is the code, e2e/ the browser tests, dist/ the build (not in git)
test/contract             black-box tests against BASE_URL
test/race                 dispatch race tests
docs/                     BRIEF.md, ARCHITECTURE.md, API.md (by example), DEPLOY.md, WALKTHROUGH.md
CONTEXT.md                living state, decisions, what's next
```

## 4. Data model

`riders.id` and `restaurants.id` equal the user's id, so the ids from `/api/eval/actors` work everywhere.

- `users(id uuid pk, role, name, email unique null, password_hash null, eval_batch uuid null)`: `eval_batch` says which call to `/api/eval/actors` made the user, and is NULL for real accounts
- `customers(id pk → users, lat, lng)`: the stored address. There is a row only when the customer gave one
- `restaurants(id pk → users, lat, lng, prep_minutes, menu jsonb)`
- `orders.prep_minutes` is the kitchen's plan as it was at ACCEPTED, `rider_assigned_at` when the rider said yes. Both are NULL on orders from before migration 00007
- `riders(id pk → users, capacity int, load int default 0, CHECK (load BETWEEN 0 AND capacity))`
- `orders(id, customer_id, restaurant_id, rider_id null, status, payment_status, items jsonb, total numeric(12,2), pickup_lat/lng, drop_lat/lng, idempotency_key, request_hash, placed_at, accepted_at, ready_at, picked_up_at, delivered_at, cancelled_at, promised_at, batched_with null, prep_minutes null, rider_assigned_at null)` with `UNIQUE (customer_id, idempotency_key)`
- `order_events(id bigserial, order_id, type, from_status, to_status, actor_role, actor_id, data jsonb, at)`: append-only, feeds the timeline, support answers and delay reasons
- `offers(id, order_id, rider_id, status, distance_m, created_at, expires_at, responded_at, batched_with null, surge_ratio null, surge)`, status `PENDING | ACCEPTED | DECLINED | EXPIRED | REVOKED`
- `dispatch_jobs(order_id pk, run_at, ready_at, waiting)`, with an index in the order in which workers lease (section 7)
- `payment_events(id text pk, order_id, amount, received_at)`

The index that makes double assignment impossible even if the code has a bug:

```sql
CREATE UNIQUE INDEX one_live_offer ON offers(order_id)
  WHERE status IN ('PENDING','ACCEPTED');
```

`riders.load` = pending offers + accepted, undelivered orders. An offer reserves the slot, so accepting never changes `load`, and an accepted offer can never exceed capacity.

## 5. Order state machine

| From → To | Who | Extra condition |
|---|---|---|
| PLACED → ACCEPTED | payment webhook, or the order's restaurant | payment succeeded, else 409 `PAYMENT_REQUIRED` |
| ACCEPTED → READY | the order's restaurant | inserts the dispatch job in the same tx |
| READY → PICKED_UP | the assigned rider | `rider_id` set |
| PICKED_UP → DELIVERED | the assigned rider | releases one `load` |
| PLACED, ACCEPTED → CANCELLED | customer, restaurant, admin | if paid: `payment_status = REFUND_DUE` |
| READY → CANCELLED | restaurant, admin | revokes the live offer, releases `load` |

Everything else is 409 `ILLEGAL_TRANSITION`. After PICKED_UP nothing can cancel. Wrong role or someone else's order is 403.

**Accept ambiguity.** The brief doesn't say who moves PLACED to ACCEPTED. The webhook does it automatically (`AUTO_ACCEPT_ON_PAYMENT=true`). A restaurant that then posts ACCEPTED on an already ACCEPTED order gets a 200 no-op, so both readings of the brief pass. This is the only same-state no-op. READY twice is a 409.

An assigned order stays READY with `rider_id` set. Don't invent an ASSIGNED status, because the brief lists the legal ones. Send a `rider_assigned` event instead.

**Idempotent create.** `INSERT ... ON CONFLICT (customer_id, idempotency_key) DO NOTHING RETURNING *`. No row back means someone else won: read theirs. Same `request_hash` returns the original order with 201 and `Idempotency-Replayed: true`. A different hash is 422 `IDEMPOTENCY_KEY_REUSED`. Missing header is 400.

**Create body.** The brief doesn't define it, so accept a documented shape plus common aliases, and ignore unknown fields:

```json
{"restaurant_id": "…", "items": [{"name": "Masala Dosa", "quantity": 2, "price": 120}], "dropoff": {"lat": 12.97, "lng": 77.59}}
```

Aliases: `restaurantId`; `menuItemId`, `item_id`, `id` (for `menu_item_id`); `qty`; `unit_price`, `unitPrice`; `delivery_location`, `delivery_address`, `drop`, `dropoff_location`, `destination`, `location`, `address`; and `latitude`, `longitude`, `lon` in every position. Missing dropoff uses the customer's stored address (`customers`), and with neither it is a 400. A `delivery_address` or `address` sent as text has no coordinates, so it is ignored like an unknown field. Text in any of the others is a mistake: a 400, except in EVAL_MODE, which ignores it. An object without any coordinate, like `{"street": "12 MG Road"}`, counts as text. `menu_item_id` always uses the server's menu price. Client-supplied prices are honoured only in EVAL_MODE, and an item with no price there uses the restaurant's default menu price, which is that of the first dish on its menu. Outside EVAL_MODE, unknown items are a 400. Say this in the README, since trusting client prices in production would be a real bug.

**Two ways to write the same thing.** The brief leaves these open, so on every route both work:

- **A number may also be text**, `"2"` for `2`: positions, quantities, prices, counts, capacities, and the webhook's `amount`. What isn't a number stays a 400 (`"two"`, `"null"`, `1.5` dishes), and money stays exact. The webhook's event `id` may be a number.
- **A path under `/api/` may end in a slash.** It is taken off before routing, so the rights of a viewer and the rate limits see the same path.
- **A role may be in capitals** at registration. Admin and viewer are refused in any spelling.

Not accepted, because a guess could be wrong: a webhook amount in paise, which is a 422 `AMOUNT_MISMATCH`.

## 6. Rider locations

One Lua script per ping, one round trip, **zero Postgres writes**. Tested on Redis 7:

```lua
-- KEYS: geo:riders, riders:seen, rider:{id}, riders:seeded   ARGV: id, lat, lng, now_ms
local id, lat, lng, now = ARGV[1], tonumber(ARGV[2]), tonumber(ARGV[3]), tonumber(ARGV[4])
local p = redis.call('HMGET', KEYS[3], 'lat', 'lng', 'ts', 'v')
if p[3] and tonumber(p[3]) > now then return 0 end
local v = tonumber(p[4] or '5.5')
if p[3] and now - tonumber(p[3]) >= 1000 and now - tonumber(p[3]) < 60000 then
  local dy = (lat - tonumber(p[1])) * 111320
  local dx = (lng - tonumber(p[2])) * 111320 * math.cos(math.rad(lat))
  local inst = math.sqrt(dx*dx + dy*dy) * 1000 / (now - tonumber(p[3]))
  if inst < 30 then v = 0.7 * v + 0.3 * inst end
end
redis.call('GEOADD', KEYS[1], lng, lat, id)
redis.call('ZADD', KEYS[2], now, id)
redis.call('SREM', KEYS[4], id)
redis.call('HSET', KEYS[3], 'lat', lat, 'lng', lng, 'ts', now, 'v', v)
redis.call('EXPIRE', KEYS[3], 3600)
redis.call('PUBLISH', KEYS[3] .. ':loc', cjson.encode({lat=lat, lng=lng, ts=now, v=v}))
return 1
```

- `now_ms` is server time. Never trust the phone's clock.
- The script is sent by its SHA, and in full when Redis has forgotten it, as after a restart. Latitudes beyond ±85.05 are a 400, because Redis GEO refuses them. When Redis doesn't answer within a second, the ping is a 503.
- The store takes a key prefix, used for every key and channel. It is empty in production; tests share one Redis and each has its own.
- **Offline** = `riders:seen` score older than 60s. Dispatch checks this at query time, so it's right even if the sweeper is late. A sweeper every 5s removes stale members from `geo:riders`, `riders:seen` and `riders:seeded`. It is one Lua script: if it read first and deleted later, it could remove a rider who pinged in between.
- **Nearest:** `GEOSEARCH geo:riders FROMLONLAT lng lat BYRADIUS 5000 m ASC COUNT 50 WITHDIST`, drop offline riders, then keep those with `load < capacity` from Postgres. If all 50 are full, double COUNT and search again. After two empty rounds, or as soon as the whole circle has been seen, widen the radius to 8 km, and in a surge to 12 km (section 11). A rider who can take two orders on one trip goes to the front of their rank.
- **Seeded riders.** `/api/eval/actors` doesn't tell the tests where riders are. In EVAL_MODE, place new riders within 1 km of `near`, mark them seen now, and add them to `riders:seeded`. Rank them after every rider who has really pinged. A real ping removes the mark. So when the search finds only seeded riders it goes on doubling COUNT: 50 seeded riders next to the restaurant could otherwise hide the one who pings, just behind them. Seeding writes no `rider:{id}` hash, or the jump from the made-up position to the first ping would count as speed.
- **Isolation between test runs.** The judges may call `/api/eval/actors` many times at one place. So every call is a batch, and an order belongs to the batch of its restaurant. Riders of the same batch come first, before refused and seeded are even looked at, and the search goes on past strangers, up to 8 km, to find one. Riders of another batch are used only while the order has been READY for less than 60s, or when its own batch has no riders at all. So leftover orders don't take the riders of the next test, leftover riders don't get its orders while it has a free rider, and a test that creates riders and restaurants in two calls still works. An account without a batch, so every real one, matches everybody: in production the rule does nothing. It decides only which riders a search returns. The locks and the guards are the same.
- **Redis loss:** every rider pings again within 5s, so the index rebuilds itself. No order or assignment lives only in Redis.

Scaling answer: 4,000 riders every 5s is 800 writes/s. This script did about 67,000/s in `redis-benchmark` on a 2-core box. Beyond one node, shard `geo:riders` by city zone and query the neighbouring zones.

## 7. Dispatch protocol

**Rules**
1. Lock order is always order → offer → rider.
2. A transaction touches **at most one** rider row. That is why trying the next candidate starts a new transaction, and why there are no deadlocks.
3. All expiry checks use `clock_timestamp()`. `now()` is frozen at transaction start, so an accept that waited on a lock would look on time when it isn't.
4. Pub/sub messages go out only after commit.

**Lease a job** (8 workers; poll every 200ms, plus an in-process nudge after READY commits)

```sql
UPDATE dispatch_jobs SET run_at = clock_timestamp() + interval '5 seconds'
WHERE order_id = (
  SELECT order_id FROM dispatch_jobs WHERE run_at <= clock_timestamp()
  ORDER BY waiting, CASE WHEN waiting THEN run_at END, ready_at LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING order_id;
```

If a worker dies, the lease runs out and another picks the order up. `ready_at` serves the longest-waiting order first when slots are scarce.

**Why `waiting` comes first.** An order that found nobody free is tried again every second. With 2,000 of those, oldest first, 8 workers never got to a new order, even when a rider stood at its door. So the job remembers how its last try ended: finding nobody sets `waiting`, and an offer, an open offer or a decline clears it. Orders that aren't waiting go first. Waiting ones still go longest-waiting first among themselves. The price: while slots are scarce and new orders keep coming, a new order can take a slot that an older one was waiting for.

**Why `run_at` comes next for waiting orders.** They all come due on the same whole second, so `ready_at` decides, as long as the workers can try all of them within that second. When there are more, the oldest are due again before the rest had a turn. If they went first again, the rest would never be tried, even with a free rider next door. That happens as soon as the oldest can't be served at all, like the leftovers of a test run whose riders are gone (section 6). So an order that has been due for longer goes first, and every waiting order gets its turn.

**Tick, step A (settle), one tx**
1. `SELECT status, rider_id FROM orders WHERE id=$1 FOR UPDATE`. Not READY, or already has a rider: delete the job, done.
2. Live PENDING offer not yet expired: set `run_at = expires_at`, done.
3. Expired: mark it EXPIRED and `UPDATE riders SET load = load - 1`.

**Tick, step B (offer), one tx per candidate, nearest first**
1. Lock the order again and re-check READY with no rider. If that is no longer so, delete the job, done.
2. `UPDATE riders SET load = load + 1 WHERE id=$1 AND load < capacity RETURNING id`. No row: roll back, next candidate.
3. Insert the offer with `expires_at = clock_timestamp() + 30s`, set the job's `run_at` to match, commit.
4. Unique violation on `one_live_offer`: roll back and stop. Another worker already offered it.
5. No candidate at all: a transaction of its own locks the order, deletes the job if the order is finished, does nothing if it has a live offer by now, and sets `waiting`, and `run_at` to the **next whole second** of the database clock. An order that has been READY for over 10 minutes gets the next second whose last digit fits its id, so its turn comes every 10 seconds.

**Why the next whole second (changed from `clock_timestamp() + 1s`).** Ordering by `ready_at` can only choose between orders that are due at the same time. With +1s each waiting order keeps a phase of its own. A has waited 10 minutes and is due at 1.0 and 2.0. B has waited 2 seconds and is due at 1.9. A slot frees at 1.5, B wakes up alone at 1.9 and takes it, and A finds nobody at 2.0. This can go on for ever. When all of them are due on the second, the longest-waiting order is leased first. What remains is the price above: a brand-new READY order is tried at once, before all of them.

**Why old orders come only every 10 seconds.** Orders are never dropped, so the leftovers of old test runs are tried for ever. Every second, 2,500 of them are more than 8 workers can do, and any order that waits has to queue among them. After 10 minutes a second more or less no longer matters, so such an order comes every 10 seconds, on a second that the last byte of its id picks. That spreads them evenly, about 250 on each. Measured on GitHub's machines (`make measure`, 2,500 leftovers at the same place, two machines): a waiting order got a rider who became free after 7.6 to 8.2s before (median), and after 1.0 to 1.8s now. The price: an old order may see a free rider up to 10 seconds later, and a younger waiting order can take that rider first. The order of leasing, the locks and the guards are the same, and a decline or an expired offer is still followed up at once.

If 10 candidates in a row turn out to be full, or the list ends, the free riders are loaded again. A worker gives up after 5s, when its lease ends. When Redis doesn't answer, the order is tried again in the same way, but that is not recorded as "no rider".

**Decline, one tx:** lock the order, move the offer from PENDING to DECLINED (same conditions as accept), `load - 1`, `run_at = clock_timestamp()`. After the commit, nudge a worker.

**Events.** `rider_assigned`, `offer_declined`, `offer_expired`, and `no_rider_available`. The last one is written only if there is none since the order's last offer: one per waiting spell, not one per retry.

**Who wins.** Everything about one order waits for its row lock, so the second one always sees what the first one did.

| Pair | Decided by | The loser gets |
|---|---|---|
| Accept, expiry | order lock, then `expires_at > clock_timestamp()` | accept: 409 `OFFER_EXPIRED`. Expiry: sees `rider_id`, deletes the job |
| Accept, cancel | order lock | accept: 409 `OFFER_NOT_AVAILABLE`. If accept was first, the cancel revokes it and PICKED_UP is a 409 |
| Two workers, one order | `SKIP LOCKED` and `run_at`; after a lapsed lease, `one_live_offer` | another job, or a full rollback |
| Two orders, a rider's last slot | rider row lock and `load < capacity`, which Postgres checks again after the wait | 0 rows, next candidate |
| Worker dies after leasing | `run_at` | the order waits for at most 5s |
| Deliver, new offer | rider row lock | the offer may see the old load and go to the next rider; it never overbooks |
| Decline, expiry | order lock, then `status = 'PENDING'` | decline: 409 `OFFER_EXPIRED`. The slot is released once, by whoever closed the offer |

Step B locks the rider before it inserts the offer. That is not a breach of rule 1: only a transaction that holds the same order lock could wait for that insert. A host that vanishes in the middle of a transaction would keep its locks until TCP notices, so Postgres ends transactions that are idle for 10s.

A rider who declined or timed out on this order is skipped while anyone else of their batch (section 6) is available. If nobody else is, they can be offered it again after 15s, as a new offer id.

**Accept, one tx**

```sql
SELECT status, rider_id FROM orders WHERE id = $order FOR UPDATE;
UPDATE offers SET status='ACCEPTED', responded_at=clock_timestamp()
 WHERE id=$offer AND rider_id=$rider AND status='PENDING' AND expires_at > clock_timestamp()
 RETURNING id;                       -- no row → 409 OFFER_EXPIRED / OFFER_NOT_AVAILABLE
UPDATE orders SET rider_id=$rider, batched_with=$offer.batched_with
 WHERE id=$order AND status='READY' AND rider_id IS NULL;
```

The same rider repeating a successful accept gets 200 with the same body, because phones retry. `GET /riders/:id/offers` returns only PENDING offers that haven't expired by the database clock.

**What was tested.** This exact locking protocol was run against Postgres 16 with 100 riders, 300 orders arriving at once at 5 hotspots, 20 workers, every accept sent three times in parallel, 12% ignored offers, 12% accepts around the deadline, and 15 cancels. Offer timeout was shortened to 0.6s to force more races. Over 5 runs: 0 double assignments, 0 capacity breaches, 0 deadlocks, 0 leaked slots, 0 stuck orders. A naive read-then-write version of the same run accepted 272 orders more than once and put 11 orders on a capacity-2 rider. That test used Python. The Go code passes the same scenario in `test/race`, split over two copies of the app, with the bonus features on and with them off.

## 8. Tracking and ETA

- `GET /api/orders/:id/track`: full snapshot on connect, then `status`, `rider_assigned`, `location` and `eta` events. Every event carries the whole state, so a client that misses one is still correct on the next.

```json
{"order_id":"…","status":"PICKED_UP","rider":{"id":"…","lat":12.97,"lng":77.59,"updated_at":"…","stale":false},"eta_seconds":540,"eta_at":"…"}
```

- Every event also has its name as `type`, for clients that read only the data lines. It carries the rider's name, `stops_before` (how many other deliveries the rider makes first) and the time of each step. When the feed fills in a skipped status, the times of later steps are blank in it.
- **Publishing.** Whoever commits a change that customers can see publishes `changed` to `order:{id}` after the commit: a status, a payment, a rider assigned, an offer declined or expired. The message says nothing else. Subscribers read the order from Postgres, so an old or late message can't show an old status. If publishing fails, it is logged, and the request succeeds.
- **One feed per followed order**, shared by everybody who follows it, and one Redis connection per process. The feed subscribes to `order:{id}`, and to `rider:{id}:loc` once a rider is assigned. ETA is computed at the gateway, so pings never touch Postgres.
- Pub/sub can drop messages, so each feed also re-reads its order from Postgres every 5s and sends anything that changed. It also re-reads when a subscription begins, which covers the moment before it and every reconnect.
- **No status is skipped.** A payment, ACCEPTED and READY may commit within milliseconds, so one read can find several steps. The feed sends each of them, in order.
- **Slow clients.** Each client has a queue that never blocks the feed. It keeps every status, of which an order has only a few, and only the newest location and ETA. A status throws away the location that waits before it, so an old status can't follow a new one.
- `: ping` comment every 15s, `X-Accel-Buffering: no`, flush after each event. The server's read and write timeouts are off on this route. Instead every write has 10s, or a client that stops reading would hold a goroutine for ever. Send the final status, then close on DELIVERED or CANCELLED. A shutdown closes all streams first, because `http.Server.Shutdown` would wait for them.
- **A full server** refuses new streams with a 503 before it runs out of memory, and those who are connected notice nothing. The hub counts its clients under the lock that it holds for joining and leaving anyway.
- Auth by `Authorization` header, or `?access_token=` because `EventSource` can't set headers (`?token=` works too). Only this route reads those parameters, and they are taken out of the URL before anything can log it.
- Rider location is visible only to that order's customer, rider, restaurant and admins, and only until the order is finished. Otherwise a customer could follow the rider to the next one's home.
- `GET /api/orders/{id}` has the same `rider`, `eta_seconds` and `eta_at`. Without Redis, the rider has no position.

**ETA** = travel to restaurant (or remaining prep time, whichever is longer) + 2 min handoff + travel to customer + extra stops if the rider is carrying a second order. Travel = haversine × 1.35 ÷ speed, with speed the smoothed `v` clamped to 3–10 m/s so a red light doesn't push the ETA to infinity. With no rider yet, assume a 2 km approach. No ping for 20s sets `stale: true` and keeps the last ETA. Never negative, and 0 on delivery.

With two orders, the rider delivers what they carry before the next pickup, and otherwise goes by which order they accepted first. So a new order never delays an earlier one. Each stop for another customer costs its way and 2 minutes at the door. A seeded rider has no `rider:{id}` hash: their position comes from `geo:riders`, always as `stale`.

**Batched orders** (section 11) are one stop at the restaurant, one handoff there, and then the customers in the order in which the rider accepted them. That stays so between the two pickups, whichever comes first: otherwise the ETA would for a moment send the rider away with one order and back for the other. Only a rider who pings from more than 200 m away after a pickup has really left without the rest. Then the rule above applies, and what stayed behind is one stop again.

**Promise.** `orders.promised_at` is set once, when the order becomes ACCEPTED: the ETA of that moment, so with a full prep time and no rider yet, plus 5 minutes. An order is late after that.

## 9. Payment webhook

1. Read the **raw** body (max 64 KB) before parsing. Parse `t` and every `v1`.
2. HMAC-SHA256 over `"<t>.<raw body>"`, compare with `hmac.Equal`. The secret is the full string including `whsec_`.
3. `|now - t| > 300s`: 401. Bad or missing signature: 401 `INVALID_SIGNATURE`.
4. One tx. **Lock the order row first** (`FOR UPDATE`). No row: 404.
5. `INSERT INTO payment_events ... ON CONFLICT DO NOTHING`. Nothing inserted: 200 `{"received":true,"duplicate":true}` with no effect.
6. Amount ≠ total: 422 and roll back, so a corrected event with the same id can still work.
7. Already paid by another event: keep the record, change nothing, 200. Cancelled order: `REFUND_DUE`, 200. Otherwise mark paid and move PLACED to ACCEPTED.

Correctly signed events of any other type get 200 and do nothing. One without a `type` is no event, so it gets a 400.

**Why the lock comes first.** The foreign key makes the insert take a `KEY SHARE` lock on the order. Two different events for one order can both hold that lock, and then each waits for the other before it can have `FOR UPDATE`: a deadlock. Locking first also keeps the order → offer → rider rule of section 7.

Test vector, secret `whsec_aiopen_r2_test`, `t=1700000000`, body `{"id":"evt_1"}`:
`af1e9a103aaecca2c6f22e35b3ef60bc020b9dd3dbb4607e07de5c0fe2a598e6`

`POST /api/payments/mock/pay {"order_id"}` plays the provider for the demo: it signs a real event and sends it to our own webhook over HTTP. It lets customers pay without money, so the route exists only with `MOCK_PAYMENTS=true`: off by default, on in `.env.example`.

## 10. AI support

`POST /api/support/ask {"question", "order_id"?}` (aliases `message`, `query` and `orderId`). No order id: use the caller's most recent order, and if they have none, say so kindly with a 200. Someone else's or an unknown order id: 404.

**The model words the answer, our code states the facts.** The model writes placeholders, `{{status}}`, `{{eta}}` and `{{delay_reason}}`, and our code fills them in after checking the text. Response:

```json
{"answer": "…", "facts": {"order_id", "status", "eta_seconds", "promised_at", "late", "delay_reason", "delay_reasons": [{"reason", "minutes"}]}, "tool_calls": ["get_order"], "source": "llm"}
```

- **Tools:** `get_order`, `get_timeline`, `get_rider_and_eta`, `get_delay_reason`. Their only parameter is an optional `order_id`. The caller comes from the JWT and is never a parameter, and every tool checks access again, so a prompt injection can't read another customer's order. Their results hold no names, dish names, ids or coordinates, so a restaurant can't speak to the model through its menu.
- **Checker** (`check.go`). It throws a text away that has a number or a unit of time outside the placeholders, an unknown placeholder, or a word for a status that isn't the real one, in English, Hindi and Hinglish. The same goes for the real status next to "not" or "will be", for "that is not true", for "on time" about an order that is late or running late, for an ETA of an order that nobody has accepted yet, and for an answer to "where?" without `{{status}}` or to "why?" without `{{delay_reason}}`. It also throws away every offer of something that nobody here does: updates, notifications, calls, refunds, compensation, or a person who takes over (`promise.go`). It is strict on purpose: a wrong rejection costs only a nicer sentence.
- **The facts are read again after the model has answered**, and the text is checked against those. The order may have moved on in the meantime.
- **A second try.** When the checker refuses the model's first text, the model hears which rule it broke and writes once more, inside the same 8 seconds and counted by the same limits. The second text goes through the same checker, which knows nothing about tries. With the real model (`claude-haiku-5-5`, 26 December 2026) 3 of 60 answers needed it, and all 60 passed in the end.
- **Template.** After a second rejected text, a timeout (8s for everything), a provider error, more than 4 rounds of tool calls, a reached limit, or without an API key, an English text made from the same facts takes over. Still a 200, with `source: "template"`.
- **Words for the placeholders.** Hindi ones if the model wrote in Devanagari, English ones otherwise. That happens after the check, so the checker sees the same text as before.
- **Cost.** 20 questions per user in any 60 seconds, then 429 with `Retry-After`. `LLM_DAILY_LIMIT` (500) counts the requests to the model per UTC day, before they are sent, and there are no retries that it wouldn't see. The counts are in Redis. Without Redis nobody can count, so templates answer. A question has at most 500 characters, and a reply of the model 1,024 tokens.
- **Logs** never hold the question, the model's text or the API key. The provider's errors may quote the question, so only their HTTP status is logged.

**Delay reasons are rules, not LLM** (`delay.go`, a pure function). They follow the promise of section 8: whatever took longer than it had planned is a cost. No minute counts twice, so the costs add up to the delay plus the 5 minutes of slack. The main reason is the largest cost, and `ON_TIME` if the order is neither late nor running late.

| Reason | What it cost |
|---|---|
| `PAYMENT_PENDING` | From placed until paid. Only until the order is accepted, because the promise starts then |
| `RESTAURANT_SLOW` | From accepted to ready, less the prep time. Also a paid order that the restaurant has not accepted |
| `NO_RIDER_AVAILABLE` | From ready until a rider took it, less the time in which an offer was open |
| `RIDERS_NOT_RESPONDING` | The time in which offers were open that ran out or were declined |
| `RIDER_OFFLINE` | Since the rider's last ping, once that is more than `OFFLINE_AFTER` ago. If Redis knows no ping, since the assignment or since Redis started, whichever is later: it forgets everything in a restart. Not while Redis is down |
| `RIDER_SLOW` | From assigned to delivered (or to the ETA), less the handoff, the ride that was planned, and the time offline |

Each comes with its evidence ("ready at 14:02, first offer at 14:09, no free rider nearby", in UTC). An order whose food is just ready can be running late although nothing has cost time yet, because its ETA counts the way of a rider who has yet to be found. That is `NO_RIDER_AVAILABLE` too.

`GET /api/ops/delays`, for admins: the late and running-late orders of the last 24 hours, paginated, with counts per main reason over all pages. An unpaid order has no promise, so it is never there.

**Leftovers.** An open order that was placed over 60 minutes ago is one: nobody will finish the orders of an old test run. `?recent=true` on `/api/ops/delays` and on `GET /api/orders` leaves them out, and the order list then says how many there were (`leftovers`). Without it both answer as before. `GET /api/ops/riders` lists offline riders only for an order that is no leftover, and online riders always come first. Nothing is cancelled or deleted, and dispatch knows nothing about it.

## 11. Bonus features

Each one has a flag, on by default, so it can be turned off if it disturbs the main flow. None of them touches the locking protocol, the capacity guard or `one_live_offer`. Batching and surge only change which riders the search returns, and in what order.

### Rate limiting (`RATE_LIMIT`)

A token bucket in Redis, one Lua script on Redis's own clock, which holds a minute's worth of requests and refills evenly.

| Requests | Per minute | Counted by |
|---|---|---|
| `POST /api/orders` | 600 | account |
| `POST /api/riders/:id/location` | 600 | account |
| Every `GET` with a token | 30,000 | account |
| Everything else with a token | 3,000 | account |
| Login and register together | 60 | IP address |
| `POST /api/eval/actors` | 120 | IP address |
| `POST /api/payments/webhook` | none, its signature protects it | |
| `POST /api/support/ask` | its own limit, section 10 | account |

- The numbers are high because the judges' 300 orders may come from one customer at one address, and their pings from one machine.
- 429 `RATE_LIMITED` in the envelope, with `Retry-After`. Every limited route sends `RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset`: the seconds until the bucket is full again.
- At most 1,000 open tracking streams per account, counted in this process: 429 `TOO_MANY_STREAMS`.
- At most `MAX_STREAMS` (5,000) open tracking streams in the whole process, however many accounts share them: 503 `TOO_MANY_STREAMS_OPEN` with `Retry-After`. This one protects the process, so the hub counts it (section 8) and it holds with `RATE_LIMIT=false` too.
- **The client's address** is that of the connection. Behind Caddy that would be Caddy for everybody, so with `TRUSTED_PROXY=true`, which only the production stack sets, it is the **last** entry of `X-Forwarded-For`: the one that Caddy added. Everything before it came from the client. An IPv6 address counts as its /64, because one customer has all of those.
- **Without Redis nobody is refused.** The limiter waits 500ms at most, logs it, and doesn't ask again for a second. Limits protect the service, so they must not take it down.

### Batching (`BATCHING`)

A rider is preferred for an order when they
1. have accepted another order from the same restaurant and not picked it up yet,
2. have a free slot,
3. would bring it at most 1.5 km from where the other one goes (3 km in a surge), and
4. are at most 500 m further from the restaurant than the nearest free rider **of the same rank** (section 6), and not outside the largest circle of the search.

They go to the front of their rank, never before a better one. The search stops at the first good rider, so riders with such an order whom it has not seen are looked up by id. The 500 m keep "nearest" true for the tests and for the customer.

- `offers.batched_with` holds the other order, and `orders.batched_with` the same once the offer is accepted. `CreateOffer` looks at the other order once more in its own statement, without a lock: if it has been picked up since the search, the offer is made without the note.
- **No foreign key on `batched_with`.** Its check would lock the other order (KEY SHARE) while the transaction holds the rider's row. Delivering or cancelling that order locks the same two the other way round. With the key in place, `TestBatchWhileTheFirstOrderEnds` finds the deadlock.
- Only an accepted order makes a pair. Two orders whose offers are open at the same time can go to one rider, but nobody marks them.
- The ETA of a pair is in section 8.

### Surge (`SURGE`)

Every 2s, in the background, the meter counts in cells of about 1 km:
- **Demand:** orders that have been READY for less than 10 minutes and have no rider. Older ones are leftovers.
- **Supply:** `capacity - load` of every rider who is online, plus the slots that open offers hold. So an open offer counts on both sides: its order is still waiting and its slot still there. Otherwise the offers of a surge would make it look worse.

Each cell is judged together with the 8 around it. It surges with **at least 5** orders and more than **1.5 per slot**. Without the minimum a single order without a rider would be a surge, and reach riders outside the normal radius. The ratio is `demand / max(supply, 1)`.

Dispatch reads the latest result from memory. In a surge the search has a third circle, `DISPATCH_SURGE_RADIUS_M` (12 km), after those of 5 and 8 km, so it still takes the nearest, and goes far only when nobody nearer is free. Each offer records `surge` and `surge_ratio`. A result older than 10s counts as none: when measuring fails, dispatch works as without the feature.

`GET /api/ops/surge` (admins) lists every cell with an order or a rider. Rows of cells have different numbers of columns, so that a cell is as wide as it is high at every latitude.

## 12. API conventions

Error envelope everywhere, including 404, 405 and panics:

```json
{"error":{"code":"ILLEGAL_TRANSITION","message":"Order is DELIVERED and cannot move to ACCEPTED","details":{},"request_id":"…"}}
```

400 malformed or failed validation, 401 no or bad token, 403 wrong role or not yours, 404, 409 state conflict, 422 semantic mismatch, 429 with `Retry-After` (section 11). A rider can only use their own `:id` (admins excepted). Admins come from env config, never from public signup.

**Role `viewer`**, for the demo's look at ops. `POST /api/eval/viewer` gives such a token, only in EVAL_MODE, and without it an old one stops working. One guard in front of all routes with a token (`auth.ConfineViewer`) lets a viewer only `GET /api/orders` and `/api/ops/*`, so a route added later is closed to them. They never see people who registered: an order is there only if its customer, restaurant and rider all have an `eval_batch`, and the surge cells are counted again from such accounts alone.

A client that hangs up gets no answer, and its request is a 499 in the logs, not a 500. `GET /healthz` returns the commit that is running as `version`.

Also: `POST /api/auth/register`, `POST /api/auth/login`, `POST /api/riders/:id/offers/:offerId/decline`, `GET /api/orders` (role-scoped list), `GET /api/restaurants`, `GET /api/ops/surge`, `GET /api/ops/riders`, `GET /healthz`, `GET /readyz`.

## 13. Walkthrough answers

The long version, with a demo script and more questions, is in [WALKTHROUGH.md](WALKTHROUGH.md).

**How do you prevent double assignment?** Three layers. The order row lock serialises everything about one order. A partial unique index allows one live-or-accepted offer per order, so the database refuses a second one even if the code is wrong. And a rider's slot is reserved by a conditional update when the offer is made, backed by a CHECK constraint.

**What if a rider accepts after the timeout?** They get 409 `OFFER_EXPIRED`. The accept statement compares `expires_at` with the database clock, so it's rejected even if the worker hasn't expired the offer yet. If accept and expiry arrive together, the order lock lets one go first and the other sees the result.

**How do location writes scale?** Pings never touch Postgres. Each is one Lua call that overwrites four small Redis keys, so memory grows with riders, not pings. When one node isn't enough, shard the geo index by zone.

**Weak points to admit.** Redis is a single node, so losing it blinds dispatch for about 5s, and nobody is rate limited until it is back. ETA uses straight-line distance × 1.35, not real roads. The queue polls Postgres, which is fine at this volume but not at 100×.
