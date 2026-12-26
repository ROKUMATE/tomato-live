-- The dispatch protocol: ARCHITECTURE section 7. Lock the order before anything
-- else here but LeaseJob, and touch at most one rider per transaction.

-- LeaseJob takes a due order, and hides it from the other workers for a while. If
-- this worker dies, the lease runs out. Orders that found nobody free on their
-- last try come after all others. Within each group the oldest goes first, but a
-- waiting order that has been due for longer goes before it. Otherwise the oldest,
-- due again every second, would keep the workers from ever reaching the rest.
-- name: LeaseJob :one
UPDATE dispatch_jobs SET run_at = clock_timestamp() + make_interval(secs => @lease_seconds::float8)
WHERE order_id = (
    SELECT order_id FROM dispatch_jobs
    WHERE run_at <= clock_timestamp()
    ORDER BY waiting, CASE WHEN waiting THEN run_at END, ready_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED)
RETURNING order_id;

-- name: DeleteJob :exec
DELETE FROM dispatch_jobs WHERE order_id = @order_id;

-- name: ScheduleJob :execrows
UPDATE dispatch_jobs SET run_at = @run_at, waiting = false WHERE order_id = @order_id;

-- name: RunJobNow :exec
UPDATE dispatch_jobs SET run_at = clock_timestamp(), waiting = false WHERE order_id = @order_id;

-- RetryJob tries again on the next whole second. Every waiting order then comes
-- due at the same moment, so that LeaseJob can take the longest-waiting one first.
-- An order that has been READY for over 10 minutes comes only every 10 seconds, on
-- the second that its id picks: thousands of them, left over from old test runs,
-- would keep the workers from the others. Only this puts an order behind the new ones.
-- name: RetryJob :exec
UPDATE dispatch_jobs SET waiting = true, run_at = tried.second + interval '1 second' * CASE
    WHEN ready_at > tried.second - interval '10 minutes' THEN 1
    ELSE 1 + (get_byte(uuid_send(order_id), 15) % 10 + 9 - extract(epoch FROM tried.second)::bigint % 10) % 10
END
FROM (SELECT date_trunc('second', clock_timestamp()) AS second) tried
WHERE order_id = @order_id;

-- WaitForOffer sleeps the job until the order's pending offer runs out. It
-- returns 0 when there is no such offer.
-- name: WaitForOffer :execrows
UPDATE dispatch_jobs j SET run_at = f.expires_at, waiting = false
FROM offers f
WHERE j.order_id = @order_id AND f.order_id = j.order_id AND f.status = 'PENDING';

-- name: ExpireOffer :one
UPDATE offers SET status = 'EXPIRED'
WHERE order_id = @order_id AND status = 'PENDING' AND expires_at <= clock_timestamp()
RETURNING *;

-- name: HasLiveOffer :one
SELECT EXISTS (SELECT 1 FROM offers WHERE order_id = @order_id AND status IN ('PENDING', 'ACCEPTED'));

-- FreeRiders keeps the riders who have room. Somebody who declined this order or
-- let it time out is left out for a while, and marked as refused after that.
--
-- A stranger comes from another call to /api/eval/actors than the order's
-- restaurant. Strangers are left out too, unless the order became READY less than
-- a minute ago or its own batch has no riders at all. Accounts without a batch,
-- so all real ones, are never strangers.
-- name: FreeRiders :many
SELECT r.id,
       EXISTS (SELECT 1 FROM offers f WHERE f.order_id = o.id AND f.rider_id = r.id) AS refused,
       COALESCE(rider.eval_batch <> restaurant.eval_batch, false)::bool AS stranger
FROM orders o
JOIN users restaurant ON restaurant.id = o.restaurant_id
JOIN riders r ON r.id = ANY (@rider_ids::uuid[])
JOIN users rider ON rider.id = r.id
WHERE o.id = @order_id
  AND r.load < r.capacity
  AND (COALESCE(rider.eval_batch = restaurant.eval_batch, true)
       OR o.ready_at > clock_timestamp() - interval '60 seconds'
       OR NOT EXISTS (
           SELECT 1 FROM users mate
           WHERE mate.eval_batch = restaurant.eval_batch AND mate.role = 'rider'))
  AND NOT EXISTS (
      SELECT 1 FROM offers f
      WHERE f.order_id = o.id AND f.rider_id = r.id
        AND COALESCE(f.responded_at, f.expires_at) > clock_timestamp() - make_interval(secs => @reoffer_seconds::float8));

-- ReserveSlot returns 0 when the rider is full. Postgres checks the condition
-- again after waiting for another transaction, so the last slot goes to one order.
-- name: ReserveSlot :execrows
UPDATE riders SET load = load + 1 WHERE id = @id AND load < capacity;

-- ListMates returns the orders of the same restaurant that a rider with room has
-- accepted and not picked up yet, with both dropoffs.
-- name: ListMates :many
SELECT mate.id, r.id AS rider_id, mate.drop_lat, mate.drop_lng, o.drop_lat AS own_drop_lat, o.drop_lng AS own_drop_lng
FROM orders o
JOIN orders mate ON mate.restaurant_id = o.restaurant_id AND mate.status = 'READY' AND mate.rider_id IS NOT NULL
JOIN riders r ON r.id = mate.rider_id AND r.load < r.capacity
WHERE o.id = @order_id;

-- CreateOffer looks at the other order of a pair once more, without locking it: the
-- rider may have picked it up since the search.
-- name: CreateOffer :one
INSERT INTO offers (order_id, rider_id, distance_m, surge_ratio, surge, batched_with, expires_at)
VALUES (@order_id, @rider_id, @distance_m, @surge_ratio, @surge,
        (SELECT mate.id FROM orders mate
         WHERE mate.id = sqlc.narg('batched_with')::uuid AND mate.rider_id = @rider_id AND mate.status = 'READY'),
        clock_timestamp() + make_interval(secs => @ttl_seconds::float8))
RETURNING *;

-- AddNoRiderEvent returns 0 when the order already has this event since its last
-- offer: one per waiting spell, not one per retry.
-- name: AddNoRiderEvent :execrows
INSERT INTO order_events (order_id, type, actor_role)
SELECT @order_id, 'no_rider_available', 'dispatch'
WHERE NOT EXISTS (
    SELECT 1 FROM order_events e
    WHERE e.order_id = @order_id AND e.type = 'no_rider_available'
      AND e.at > COALESCE((SELECT max(f.created_at) FROM offers f WHERE f.order_id = @order_id), '-infinity'));

-- name: ListRiderOffers :many
SELECT f.id, f.order_id, f.expires_at, f.distance_m, f.batched_with, f.surge, f.surge_ratio,
       o.pickup_lat, o.pickup_lng, o.drop_lat, o.drop_lng, restaurant.name AS restaurant_name
FROM offers f
JOIN orders o ON o.id = f.order_id
JOIN users restaurant ON restaurant.id = o.restaurant_id
WHERE f.rider_id = @rider_id AND f.status = 'PENDING' AND f.expires_at > clock_timestamp()
ORDER BY f.created_at, f.id;

-- name: GetRiderOffer :one
SELECT * FROM offers WHERE id = @id AND rider_id = @rider_id;

-- AnswerOffer returns no row when it is too late. The database clock decides
-- that, whether or not a worker has expired the offer yet.
-- name: AnswerOffer :one
UPDATE offers SET status = @status, responded_at = clock_timestamp()
WHERE id = @id AND rider_id = @rider_id AND status = 'PENDING' AND expires_at > clock_timestamp()
RETURNING *;

-- name: AssignRider :execrows
UPDATE orders SET rider_id = @rider_id, batched_with = @batched_with, rider_assigned_at = @rider_assigned_at
WHERE id = @id AND status = 'READY' AND rider_id IS NULL;
