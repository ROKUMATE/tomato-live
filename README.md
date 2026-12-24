# Tomato Live

Backend that assigns food orders to the nearest free rider and streams the delivery live. Go, PostgreSQL 16, Redis 7.

Under construction: accounts, orders, payments, rider locations and dispatch work; live tracking and support don't exist yet. See [CONTEXT.md](CONTEXT.md).

## Run it

Needs Docker with Compose, and `make`.

```sh
make dev
```

This creates `.env` with random secrets, then starts the API on <http://localhost:8080>, with its docs at <http://localhost:8080/docs>. If port 8080 is taken: `APP_PORT=18080 make dev`. Stop it with `make down`.

## Try it

`.env.example` turns `EVAL_MODE` on, which adds an endpoint that creates test accounts:

```sh
curl -s localhost:8080/api/eval/actors -d '{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.97,"lng":77.59},"rider_capacity":2}'
```

Place an order with the customer's token and an `Idempotency-Key`, pay with `POST /api/payments/mock/pay`, and move it to READY with the restaurant's token. Within a second the rider has an offer:

```sh
curl -s localhost:8080/api/riders/$RIDER/offers -H "Authorization: Bearer $RIDER_TOKEN"
curl -s -X POST localhost:8080/api/riders/$RIDER/offers/$OFFER/accept -H "Authorization: Bearer $RIDER_TOKEN"
```

The rider then moves the order to PICKED_UP and DELIVERED. Riders send `POST /api/riders/{id}/location` with `{"lat", "lng"}` every 5 seconds, and get no offers after 60 seconds of silence. `/docs` describes every call.

### Isolation between test runs

You can call `/api/eval/actors` as often as you like, also at the same place, without wiping the database. Each call is a batch:

- An order goes to the riders of its restaurant's batch first, whoever else is nearer.
- Riders of another batch get it only in its first minute as READY, or when its own batch has no riders at all. The second rule is for tests that create riders and restaurants in separate calls.
- Accounts made with `/api/auth/register` belong to no batch and match everybody.

So orders left over from one test don't take the riders of the next, and riders left over don't get its orders while it has a free rider of its own. For the cleanest result, create riders and restaurants in one call.

**Never use `EVAL_MODE` in production.** Anyone can create accounts, and the server trusts the prices that clients send, so a customer could order anything for ₹1. With it off, every price comes from the restaurant's menu.

**The same goes for `MOCK_PAYMENTS`**, which lets customers pay for their orders without money. Use a private `WEBHOOK_SECRET` as well: the one in `.env.example` is public.

If your `.env` is from before orders existed, copy `WEBHOOK_SECRET`, `EVAL_MODE` and `MOCK_PAYMENTS` into it from `.env.example`.

## Simulate a busy evening

With the server running:

```sh
make sim                                                # 200 orders, 100 moving riders, 2 minutes
make sim ARGS="--riders 100 --orders 300 --speed 200"   # more orders than the riders can carry at once
make sim BASE_URL=https://example.com                   # any deployment with EVAL_MODE=true
make sim ARGS=-h                                        # all flags
```

Riders ping every 5 seconds, poll their offers every second, accept, ride to the restaurant and on to the customer. Some ignore an offer or accept it too late, and some requests are sent twice at once. The simulator (`cmd/sim`) uses only the public API, and checks what the server told it: no order for two riders, nobody over capacity, no order lost, no duplicate order. It prints response times and exits with 1 if anything is wrong. For a deployment with a webhook secret of its own, set `WEBHOOK_SECRET`.

## Work on it

Needs Go; the right version downloads itself.

```sh
make test    # real Postgres and Redis in containers, with the race detector
make race    # dispatch against its races, 20 times
make lint
make help    # everything else
```

To test without Docker, set `TEST_DATABASE_URL` (a user who may create databases) and `TEST_REDIS_URL`.

- [docs/BRIEF.md](docs/BRIEF.md): what was asked for
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): how it is designed, and why
