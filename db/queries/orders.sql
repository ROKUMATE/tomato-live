-- CreateOrder returns no row when the customer has already used this key.
-- name: CreateOrder :one
INSERT INTO orders (customer_id, restaurant_id, items, total, pickup_lat, pickup_lng,
                    drop_lat, drop_lng, idempotency_key, request_hash)
VALUES (@customer_id, @restaurant_id, @items, @total, @pickup_lat, @pickup_lng,
        @drop_lat, @drop_lng, @idempotency_key, @request_hash)
ON CONFLICT (customer_id, idempotency_key) DO NOTHING
RETURNING *;

-- name: GetOrderByKey :one
SELECT * FROM orders WHERE customer_id = @customer_id AND idempotency_key = @idempotency_key;

-- name: GetOrder :one
SELECT * FROM orders WHERE id = @id;

-- LockOrder is the first statement of every transaction that changes an order.
-- name: LockOrder :one
SELECT * FROM orders WHERE id = @id FOR UPDATE;

-- ListOrders returns the newest orders first. only_eval leaves out every order that a
-- registered person has to do with: the customer, the restaurant or the rider.
-- name: ListOrders :many
SELECT * FROM orders
WHERE (sqlc.narg('customer_id')::uuid IS NULL OR customer_id = sqlc.narg('customer_id'))
  AND (sqlc.narg('restaurant_id')::uuid IS NULL OR restaurant_id = sqlc.narg('restaurant_id'))
  AND (sqlc.narg('rider_id')::uuid IS NULL OR rider_id = sqlc.narg('rider_id'))
  AND (sqlc.narg('statuses')::text[] IS NULL OR status = ANY (sqlc.narg('statuses')::text[]))
  AND (NOT @only_eval::bool OR NOT EXISTS (
      SELECT 1 FROM users u WHERE u.id IN (customer_id, restaurant_id, rider_id) AND u.eval_batch IS NULL))
  AND (sqlc.narg('leftover_seconds')::float8 IS NULL OR status IN ('DELIVERED', 'CANCELLED')
       OR placed_at >= clock_timestamp() - make_interval(secs => sqlc.narg('leftover_seconds')::float8))
  AND (sqlc.narg('before_at')::timestamptz IS NULL
       OR (placed_at, id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY placed_at DESC, id DESC
LIMIT @max_rows;

-- CountLeftovers returns how many orders leftover_seconds takes out of ListOrders. The
-- other conditions must be the same.
-- name: CountLeftovers :one
SELECT count(*)::int FROM orders
WHERE (sqlc.narg('customer_id')::uuid IS NULL OR customer_id = sqlc.narg('customer_id'))
  AND (sqlc.narg('restaurant_id')::uuid IS NULL OR restaurant_id = sqlc.narg('restaurant_id'))
  AND (sqlc.narg('rider_id')::uuid IS NULL OR rider_id = sqlc.narg('rider_id'))
  AND (sqlc.narg('statuses')::text[] IS NULL OR status = ANY (sqlc.narg('statuses')::text[]))
  AND (NOT @only_eval::bool OR NOT EXISTS (
      SELECT 1 FROM users u WHERE u.id IN (customer_id, restaurant_id, rider_id) AND u.eval_batch IS NULL))
  AND status IN ('PLACED', 'ACCEPTED', 'READY', 'PICKED_UP')
  AND placed_at < clock_timestamp() - make_interval(secs => @leftover_seconds::float8);

-- SetOrderStatus writes a status with its timestamp. The move to ACCEPTED also
-- sets promised_at, once: that many seconds from now, and what the kitchen planned.
-- Only orders.Transition may call it.
-- name: SetOrderStatus :one
UPDATE orders SET
    status         = @status,
    payment_status = @payment_status,
    accepted_at    = CASE WHEN @status = 'ACCEPTED' THEN clock_timestamp() ELSE accepted_at END,
    ready_at       = CASE WHEN @status = 'READY' THEN clock_timestamp() ELSE ready_at END,
    picked_up_at   = CASE WHEN @status = 'PICKED_UP' THEN clock_timestamp() ELSE picked_up_at END,
    delivered_at   = CASE WHEN @status = 'DELIVERED' THEN clock_timestamp() ELSE delivered_at END,
    cancelled_at   = CASE WHEN @status = 'CANCELLED' THEN clock_timestamp() ELSE cancelled_at END,
    promised_at    = CASE WHEN @status = 'ACCEPTED'
                          THEN COALESCE(promised_at, clock_timestamp() + make_interval(secs => @promise_seconds::float8))
                          ELSE promised_at END,
    prep_minutes   = CASE WHEN @status = 'ACCEPTED' THEN COALESCE(prep_minutes, sqlc.narg('prep_minutes')::int)
                          ELSE prep_minutes END
WHERE id = @id
RETURNING *;

-- name: SetPaymentStatus :exec
UPDATE orders SET payment_status = @payment_status WHERE id = @id;

-- name: AddOrderEvent :exec
INSERT INTO order_events (order_id, type, from_status, to_status, actor_role, actor_id, data)
VALUES (@order_id, @type, @from_status, @to_status, @actor_role, @actor_id, @data);

-- name: CreateDispatchJob :exec
INSERT INTO dispatch_jobs (order_id, ready_at)
SELECT id, ready_at FROM orders WHERE id = @order_id;

-- RevokeLiveOffer returns the offer whose rider gets the slot back, or no row when
-- the order has no live offer. The index one_live_offer allows at most one.
-- name: RevokeLiveOffer :one
UPDATE offers SET status = 'REVOKED', responded_at = clock_timestamp()
WHERE order_id = @order_id AND status IN ('PENDING', 'ACCEPTED')
RETURNING *;

-- name: ReleaseRiderSlot :exec
UPDATE riders SET load = load - 1 WHERE id = @id;

-- ListRiderStops returns the orders that riders still have to deliver, for each
-- rider in the order in which we expect them to: what they carry first, and then
-- what they accepted first. So an order that is accepted later never delays an
-- earlier one. Package track then puts batched orders together.
-- name: ListRiderStops :many
SELECT o.id, o.rider_id, o.status, o.picked_up_at, o.batched_with, f.responded_at AS accepted_at,
       o.pickup_lat, o.pickup_lng, o.drop_lat, o.drop_lng
FROM orders o
LEFT JOIN offers f ON f.order_id = o.id AND f.status = 'ACCEPTED'
WHERE o.rider_id = ANY (@rider_ids::uuid[]) AND o.status IN ('READY', 'PICKED_UP')
ORDER BY o.rider_id, o.picked_up_at NULLS LAST, f.responded_at, o.id;
