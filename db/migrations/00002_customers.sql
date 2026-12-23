-- +goose Up

-- A customer's stored address: the dropoff of an order that doesn't name one.
-- There is a row only when the customer gave a location.
CREATE TABLE customers (
    id  uuid             PRIMARY KEY REFERENCES users (id),
    lat double precision NOT NULL,
    lng double precision NOT NULL,
    CONSTRAINT customers_position_valid CHECK (lat BETWEEN -90 AND 90 AND lng BETWEEN -180 AND 180)
);

-- +goose Down
DROP TABLE customers;
