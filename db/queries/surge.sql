-- What the surge meter counts, every few seconds. Nothing here writes or locks.

-- CountWaitingOrders returns how many orders of the last 10 minutes are READY without
-- a rider, by restaurant location. Older ones are left over from something else.
-- eval_orders are those that no registered person has to do with.
-- name: CountWaitingOrders :many
SELECT o.pickup_lat, o.pickup_lng, count(*)::int AS orders,
       (count(*) FILTER (WHERE customer.eval_batch IS NOT NULL AND restaurant.eval_batch IS NOT NULL))::int AS eval_orders
FROM dispatch_jobs j
JOIN orders o ON o.id = j.order_id
JOIN users customer ON customer.id = o.customer_id
JOIN users restaurant ON restaurant.id = o.restaurant_id
WHERE j.ready_at > clock_timestamp() - interval '10 minutes' AND o.status = 'READY' AND o.rider_id IS NULL
GROUP BY o.pickup_lat, o.pickup_lng;

-- CountFreeSlots returns how many more orders these riders could take. A slot that an
-- open offer holds still counts, because the order of that offer still counts as
-- waiting.
-- name: CountFreeSlots :many
SELECT r.id, (r.capacity - r.load + (SELECT count(*) FROM offers f WHERE f.rider_id = r.id AND f.status = 'PENDING'))::int AS slots,
       (u.eval_batch IS NOT NULL)::bool AS eval
FROM riders r
JOIN users u ON u.id = r.id
WHERE r.id = ANY (@rider_ids::uuid[]);
