# The API by example

`/docs` on a running server describes every route. This page shows the way through them, and what the README has no room for. The examples use `http://localhost:8080`, where `make dev` runs.

## An order from start to finish

`.env.example` turns `EVAL_MODE` on, which adds a route that creates test accounts with their tokens:

```sh
curl -s localhost:8080/api/eval/actors -d '{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.97,"lng":77.59},"rider_capacity":2}'
```

Copy the ids and tokens into `RESTAURANT`, `RESTAURANT_TOKEN`, `CUSTOMER_TOKEN`, `RIDER` and `RIDER_TOKEN`. Then order, and take `ORDER` from the answer's `id`:

```sh
curl -s localhost:8080/api/orders -H "Authorization: Bearer $CUSTOMER_TOKEN" -H "Idempotency-Key: $(uuidgen)" \
  -d "{\"restaurant_id\":\"$RESTAURANT\",\"items\":[{\"name\":\"Masala Dosa\",\"quantity\":2,\"price\":120}],\"dropoff\":{\"lat\":12.98,\"lng\":77.6}}"
```

Pay, which also accepts the order, and say that the food is ready:

```sh
curl -s localhost:8080/api/payments/mock/pay -H "Authorization: Bearer $CUSTOMER_TOKEN" -d "{\"order_id\":\"$ORDER\"}"
curl -s localhost:8080/api/orders/$ORDER/status -H "Authorization: Bearer $RESTAURANT_TOKEN" -d '{"status":"READY"}'
```

Within a second the rider has an offer. `OFFER` is its `offer_id`, and it is open for 30 seconds:

```sh
curl -s localhost:8080/api/riders/$RIDER/offers -H "Authorization: Bearer $RIDER_TOKEN"
curl -s -X POST localhost:8080/api/riders/$RIDER/offers/$OFFER/accept -H "Authorization: Bearer $RIDER_TOKEN"
curl -s localhost:8080/api/orders/$ORDER/status -H "Authorization: Bearer $RIDER_TOKEN" -d '{"status":"PICKED_UP"}'
curl -s localhost:8080/api/orders/$ORDER/status -H "Authorization: Bearer $RIDER_TOKEN" -d '{"status":"DELIVERED"}'
```

Riders send their position every 5 seconds, and get no offers after 60 seconds of silence:

```sh
curl -s localhost:8080/api/riders/$RIDER/location -H "Authorization: Bearer $RIDER_TOKEN" -d '{"lat":12.971,"lng":77.591}'
```

## Follow an order live

```sh
curl -N localhost:8080/api/orders/$ORDER/track -H "Authorization: Bearer $CUSTOMER_TOKEN"
```

This is a stream of server-sent events: a `snapshot`, then `status`, `rider_assigned`, `location` and `eta` until the order is delivered or cancelled. Every event carries the whole state:

```
event: location
data: {"type":"location","order_id":"…","status":"PICKED_UP","rider":{"id":"…","lat":12.97,"lng":77.59,"updated_at":"…","stale":false},"eta_seconds":540,"eta_at":"…"}
```

In a browser, `fetch` can read the stream with the same header, as our own page does ([stream.ts](../web/src/api/stream.ts)). `EventSource` can't send headers, so for it this one route also accepts the token in the address:

```js
const events = new EventSource(`/api/orders/${id}/track?access_token=${token}`)
for (const name of ['snapshot', 'status', 'rider_assigned', 'location', 'eta'])
  events.addEventListener(name, e => {
    const order = JSON.parse(e.data)
    show(order)
    if (['DELIVERED', 'CANCELLED'].includes(order.status)) events.close() // or it connects again
  })
```

A proxy in front of the server must not buffer this route, and should not log its query. nginx obeys the `X-Accel-Buffering: no` that we send.

An account can have 1,000 streams open (then a 429), and all accounts together `MAX_STREAMS`, 5,000 unless you change it (then a 503). Both say in `Retry-After` when to try again.

## Ask about an order

```sh
curl -s localhost:8080/api/support/ask -H "Authorization: Bearer $CUSTOMER_TOKEN" -d '{"question":"Where is my order?"}'
```

It answers from the order's real data, also "why is it late?", in English, Hindi or Hinglish. The status, the ETA and the reason for a delay are always filled in by our code. A language model only words the sentence around them, and only if you set `ANTHROPIC_API_KEY` in `.env`. **Your customers' questions then go to Anthropic**, without names, addresses or ids from us. Without a key, or when the model fails, the answer is an English text made from the same facts. `source` in the answer says which it was: `llm` or `template`.

`LLM_DAILY_LIMIT` protects your credits: with `EVAL_MODE` on, anybody on the internet can create customers and ask.

## Late orders, for ops

Admins get the late orders with their reasons from `GET /api/ops/delays`, and the surge map from `GET /api/ops/surge`. The admin account comes from `ADMIN_EMAIL` and `ADMIN_PASSWORD`. Nobody can register as one.

## Isolation between test runs

You can call `/api/eval/actors` as often as you like, also at the same place, without wiping the database. Each call is a batch:

- An order goes to the riders of its restaurant's batch first, whoever else is nearer.
- Riders of another batch get it only in its first minute as READY, or when its own batch has no riders at all. The second rule is for tests that create riders and restaurants in separate calls.
- Accounts made with `/api/auth/register` belong to no batch and match everybody.

So orders left over from one test don't take the riders of the next, and riders left over don't get its orders while it has a free rider of its own. For the cleanest result, create riders and restaurants in one call.

**Never use `EVAL_MODE` in production.** Anyone can create accounts, and the server trusts the prices that clients send, so a customer could order anything for ₹1. With it off, every price comes from the restaurant's menu.

**The same goes for `MOCK_PAYMENTS`**, which lets customers pay for their orders without money. Use a private `WEBHOOK_SECRET` as well: the one in `.env.example` is public.

If your `.env` is from before orders existed, copy `WEBHOOK_SECRET`, `EVAL_MODE` and `MOCK_PAYMENTS` into it from `.env.example`.

## Bonus features

Each has a flag in `.env`, on unless it says `false`, and a script that shows it on any deployment with `EVAL_MODE=true`, in under a minute. The scripts need Go.

| Feature | Flag | See it |
|---|---|---|
| **Rate limits** per account and per IP address. 429 with `Retry-After`, and `RateLimit-*` headers on every limited route | `RATE_LIMIT` | `scripts/demo-ratelimit.sh http://localhost:8080` |
| **Batching**: a rider who is about to fetch an order also gets the next one from that restaurant, if the customers are close to each other and the rider is hardly further away than the nearest one. The ETA counts it as one trip | `BATCHING` | `scripts/demo-batching.sh http://localhost:8080` |
| **Surge**: where orders wait and riders are scarce, riders up to 12 km away are asked instead of 8 | `SURGE` | `scripts/demo-surge.sh http://localhost:8080` |

Offers and orders say `batched_with`, offers also `surge` and `surge_ratio`. The exact rules and numbers are in [ARCHITECTURE.md](../ARCHITECTURE.md#11-bonus-features), section 11.

Behind a proxy of your own, set `TRUSTED_PROXY=true`, or everybody shares the proxy's limit. Never set it without one: clients could then choose the address they are counted by.

## The simulator

```sh
make sim                                                # 200 orders, 100 moving riders, 2 minutes
make sim ARGS="--riders 100 --orders 300"               # the judges' load
make sim ARGS="--riders 60 --orders 300 --clusters"     # bursts from a few restaurants, for batching
make sim BASE_URL=https://example.com                   # any deployment with EVAL_MODE=true
make sim ARGS=-h                                        # all flags
```

Riders ping every 5 seconds, poll their offers every second, accept, ride to the restaurant and on to the customer. Some ignore an offer or accept it too late, and some requests are sent twice at once. One customer in ten follows their order live. The simulator uses only the public API, and checks what the server told it: no order for two riders, nobody over capacity, no order lost, no duplicate order, and every follower sees every status in order and the rider move. It prints response times and every 5xx with its request id, and exits with 1 if anything is wrong. For a deployment with a webhook secret of its own, set `WEBHOOK_SECRET`.

## Work on the code

Needs Go; the right version downloads itself. The pages need Node 22.12 or newer. Without Node everything else still builds, and the server has no pages.

```sh
make test    # real Postgres and Redis in containers, with the race detector
make race    # dispatch against its races, 20 times (FLAGS=off: without the bonus features)
make lint
make contract BASE_URL=http://localhost:8080   # what the brief asks for, against a running server
make web     # the pages, for the next make build; make web-dev reloads while you edit
make help    # everything else
```

To test without Docker, set `TEST_DATABASE_URL` (a user who may create databases) and `TEST_REDIS_URL`.

`make prod` starts the production stack on your own machine, at `https://localhost` with a certificate that Caddy makes up, and `make prod-down` deletes it again. For a real server, see [DEPLOY.md](DEPLOY.md).
