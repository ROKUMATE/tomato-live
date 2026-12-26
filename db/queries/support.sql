-- What support and the delay report read. Nothing here writes.

-- name: ListEventsOfOrders :many
SELECT * FROM order_events WHERE order_id = ANY (@order_ids::uuid[]) ORDER BY order_id, id;

-- name: ListOffersOfOrders :many
SELECT * FROM offers WHERE order_id = ANY (@order_ids::uuid[]) ORDER BY order_id, created_at, id;

-- name: ListPrepMinutes :many
SELECT id, prep_minutes FROM restaurants WHERE id = ANY (@ids::uuid[]);

-- ListDelayCandidates returns the orders that can be late, or can still become
-- late: what ended after its promise, and everything that is still open. An unpaid
-- order has no promise yet, so it is not among them.
-- name: ListDelayCandidates :many
SELECT * FROM orders
WHERE promised_at IS NOT NULL
  AND placed_at >= @since
  AND (sqlc.narg('leftover_seconds')::float8 IS NULL OR status IN ('DELIVERED', 'CANCELLED')
       OR placed_at >= clock_timestamp() - make_interval(secs => sqlc.narg('leftover_seconds')::float8))
  AND (NOT @only_eval::bool OR NOT EXISTS ( -- as in ListOrders
      SELECT 1 FROM users u WHERE u.id IN (customer_id, restaurant_id, rider_id) AND u.eval_batch IS NULL))
  AND (status IN ('ACCEPTED', 'READY', 'PICKED_UP')
       OR COALESCE(delivered_at, cancelled_at) > promised_at)
ORDER BY placed_at DESC, id DESC
LIMIT @max_rows;
