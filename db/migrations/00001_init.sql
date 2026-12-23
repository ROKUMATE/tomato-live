-- +goose Up

-- riders.id and restaurants.id equal the user's id, so one id works everywhere.
CREATE TABLE users (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    role          text        NOT NULL,
    name          text        NOT NULL,
    email         text,
    password_hash text,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT users_role_valid CHECK (role IN ('customer', 'restaurant', 'rider', 'admin')),
    CONSTRAINT users_email_lowercase CHECK (email = lower(email)),
    CONSTRAINT users_email_key UNIQUE (email)
);

CREATE TABLE restaurants (
    id           uuid             PRIMARY KEY REFERENCES users (id),
    lat          double precision NOT NULL,
    lng          double precision NOT NULL,
    prep_minutes int              NOT NULL DEFAULT 15,
    menu         jsonb            NOT NULL DEFAULT '[]',
    CONSTRAINT restaurants_position_valid CHECK (lat BETWEEN -90 AND 90 AND lng BETWEEN -180 AND 180),
    CONSTRAINT restaurants_prep_minutes_valid CHECK (prep_minutes >= 0)
);

-- load = pending offers + accepted, undelivered orders. The CHECK is the last
-- line of defence: a rider can never hold more than they can carry.
CREATE TABLE riders (
    id       uuid PRIMARY KEY REFERENCES users (id),
    capacity int  NOT NULL,
    load     int  NOT NULL DEFAULT 0,
    CONSTRAINT riders_capacity_positive CHECK (capacity > 0),
    CONSTRAINT riders_load_within_capacity CHECK (load BETWEEN 0 AND capacity)
);

CREATE TABLE orders (
    id              uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id     uuid             NOT NULL REFERENCES users (id),
    restaurant_id   uuid             NOT NULL REFERENCES restaurants (id),
    rider_id        uuid             REFERENCES riders (id),
    status          text             NOT NULL DEFAULT 'PLACED',
    payment_status  text             NOT NULL DEFAULT 'PENDING',
    items           jsonb            NOT NULL,
    total           numeric(12, 2)   NOT NULL,
    pickup_lat      double precision NOT NULL,
    pickup_lng      double precision NOT NULL,
    drop_lat        double precision NOT NULL,
    drop_lng        double precision NOT NULL,
    idempotency_key text             NOT NULL,
    request_hash    text             NOT NULL,
    placed_at       timestamptz      NOT NULL DEFAULT clock_timestamp(),
    accepted_at     timestamptz,
    ready_at        timestamptz,
    picked_up_at    timestamptz,
    delivered_at    timestamptz,
    cancelled_at    timestamptz,
    promised_at     timestamptz,
    CONSTRAINT orders_status_valid
        CHECK (status IN ('PLACED', 'ACCEPTED', 'READY', 'PICKED_UP', 'DELIVERED', 'CANCELLED')),
    CONSTRAINT orders_payment_status_valid
        CHECK (payment_status IN ('PENDING', 'PAID', 'REFUND_DUE')),
    CONSTRAINT orders_total_not_negative CHECK (total >= 0),
    CONSTRAINT orders_customer_idempotency_key UNIQUE (customer_id, idempotency_key)
);

CREATE INDEX orders_by_customer ON orders (customer_id, placed_at DESC);
CREATE INDEX orders_by_restaurant ON orders (restaurant_id, placed_at DESC);
CREATE INDEX orders_by_rider ON orders (rider_id) WHERE rider_id IS NOT NULL;

-- Append-only. Feeds the timeline, support answers and delay reasons.
CREATE TABLE order_events (
    id          bigserial   PRIMARY KEY,
    order_id    uuid        NOT NULL REFERENCES orders (id),
    type        text        NOT NULL,
    from_status text,
    to_status   text,
    actor_role  text,
    actor_id    uuid,
    data        jsonb       NOT NULL DEFAULT '{}',
    at          timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX order_events_by_order ON order_events (order_id, id);

CREATE TABLE offers (
    id           uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id     uuid             NOT NULL REFERENCES orders (id),
    rider_id     uuid             NOT NULL REFERENCES riders (id),
    status       text             NOT NULL DEFAULT 'PENDING',
    distance_m   double precision NOT NULL,
    created_at   timestamptz      NOT NULL DEFAULT clock_timestamp(),
    expires_at   timestamptz      NOT NULL,
    responded_at timestamptz,
    CONSTRAINT offers_status_valid
        CHECK (status IN ('PENDING', 'ACCEPTED', 'DECLINED', 'EXPIRED', 'REVOKED'))
);

-- Makes double assignment impossible even if the code has a bug: an order has at
-- most one offer that is pending or accepted.
CREATE UNIQUE INDEX one_live_offer ON offers (order_id)
    WHERE status IN ('PENDING', 'ACCEPTED');

CREATE INDEX offers_by_order ON offers (order_id, created_at);
CREATE INDEX offers_pending_by_rider ON offers (rider_id) WHERE status = 'PENDING';

-- The dispatch queue: one row per order, which is also free dedupe.
CREATE TABLE dispatch_jobs (
    order_id uuid        PRIMARY KEY REFERENCES orders (id),
    run_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    ready_at timestamptz NOT NULL
);

CREATE INDEX dispatch_jobs_by_ready_at ON dispatch_jobs (ready_at);

-- The provider's event id is the primary key, so a replay cannot insert twice.
CREATE TABLE payment_events (
    id          text           PRIMARY KEY,
    order_id    uuid           NOT NULL REFERENCES orders (id),
    amount      numeric(12, 2) NOT NULL,
    received_at timestamptz    NOT NULL DEFAULT clock_timestamp()
);

-- +goose Down
DROP TABLE payment_events;
DROP TABLE dispatch_jobs;
DROP TABLE offers;
DROP TABLE order_events;
DROP TABLE orders;
DROP TABLE riders;
DROP TABLE restaurants;
DROP TABLE users;
