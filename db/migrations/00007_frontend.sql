-- +goose NO TRANSACTION
-- +goose Up

-- Each statement is on its own for the reason given in 00005.

-- What the pages show and could not know. NULL on orders from before this migration.
-- prep_minutes is what the restaurant planned when the order was accepted.
ALTER TABLE orders ADD COLUMN IF NOT EXISTS prep_minutes int;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS rider_assigned_at timestamptz;

-- GET /api/orders?status=... for the few orders that are still open.
CREATE INDEX IF NOT EXISTS orders_by_status ON orders (status, placed_at DESC, id DESC);

-- +goose Down
DROP INDEX IF EXISTS orders_by_status;
ALTER TABLE orders DROP COLUMN IF EXISTS rider_assigned_at;
ALTER TABLE orders DROP COLUMN IF EXISTS prep_minutes;
