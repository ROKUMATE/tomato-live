-- +goose Up

-- GET /api/ops/delays reads the accepted orders of the last day, newest first.
CREATE INDEX orders_promised_by_placed_at ON orders (placed_at DESC, id DESC) WHERE promised_at IS NOT NULL;

-- +goose Down
DROP INDEX orders_promised_by_placed_at;
