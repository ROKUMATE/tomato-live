-- +goose Up

-- The other order of a pair that one rider fetches together: the one that this rider
-- had accepted already.
--
-- There is no foreign key, on purpose. Its check would lock the other order while the
-- transaction holds the rider's row. Whoever delivers or cancels that order locks the
-- same two the other way round, and that is a deadlock.
ALTER TABLE offers ADD COLUMN batched_with uuid;
ALTER TABLE orders ADD COLUMN batched_with uuid;

-- The orders that a rider still has to fetch from a restaurant. Few at any time.
CREATE INDEX orders_to_fetch ON orders (restaurant_id) WHERE status = 'READY' AND rider_id IS NOT NULL;

-- +goose Down
DROP INDEX orders_to_fetch;
ALTER TABLE orders DROP COLUMN batched_with;
ALTER TABLE offers DROP COLUMN batched_with;
