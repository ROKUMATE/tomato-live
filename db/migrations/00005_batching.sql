-- +goose NO TRANSACTION
-- +goose Up

-- A deployment migrates while the app runs. Its transactions lock orders and then
-- offers, and a query locks both the other way round, so in one transaction this would
-- be a deadlock in either order. Each statement is on its own, and may be repeated when
-- one after it failed.

-- The other order of a pair that one rider fetches together: the one that this rider
-- had accepted already.
--
-- There is no foreign key, on purpose. Its check would lock the other order while the
-- transaction holds the rider's row. Whoever delivers or cancels that order locks the
-- same two the other way round, and that is a deadlock.
ALTER TABLE offers ADD COLUMN IF NOT EXISTS batched_with uuid;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS batched_with uuid;

-- The orders that a rider still has to fetch from a restaurant. Few at any time.
CREATE INDEX IF NOT EXISTS orders_to_fetch ON orders (restaurant_id) WHERE status = 'READY' AND rider_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS orders_to_fetch;
ALTER TABLE orders DROP COLUMN IF EXISTS batched_with;
ALTER TABLE offers DROP COLUMN IF EXISTS batched_with;
