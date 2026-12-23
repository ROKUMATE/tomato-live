# Tomato Live

Backend that assigns food orders to the nearest free rider and streams the delivery live. Go, PostgreSQL 16, Redis 7.

Under construction: accounts, schema and infrastructure exist; orders, dispatch and tracking don't yet. See [CONTEXT.md](CONTEXT.md).

## Run it

Needs Docker with Compose, and `make`.

```sh
make dev
```

This creates `.env` with random secrets, then starts the API on <http://localhost:8080>, with its docs at <http://localhost:8080/docs>. If port 8080 is taken: `APP_PORT=18080 make dev`. Stop it with `make down`.

## Work on it

Needs Go; the right version downloads itself.

```sh
make test    # real Postgres and Redis in containers, with the race detector
make lint
make help    # everything else
```

To test without Docker, set `TEST_DATABASE_URL` (a user who may create databases) and `TEST_REDIS_URL`.

- [docs/BRIEF.md](docs/BRIEF.md): what was asked for
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): how it is designed, and why
