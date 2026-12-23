-- Dispatch invariants. One row per violation; no rows means all three hold.
-- One statement, so it reads one snapshot and is valid while dispatch is running.

SELECT 'two_accepted_offers' AS invariant,
       order_id::text        AS subject,
       count(*) || ' accepted offers' AS detail
FROM offers
WHERE status = 'ACCEPTED'
GROUP BY order_id
HAVING count(*) > 1

UNION ALL

SELECT 'load_over_capacity', id::text, 'load ' || load || ', capacity ' || capacity
FROM riders
WHERE load > capacity OR load < 0

UNION ALL

SELECT 'load_mismatch', r.id::text,
       'load ' || r.load || ', pending ' || p.pending || ', carrying ' || c.carrying
FROM riders r
CROSS JOIN LATERAL (
    SELECT count(*) AS pending FROM offers
    WHERE rider_id = r.id AND status = 'PENDING'
) p
CROSS JOIN LATERAL (
    SELECT count(*) AS carrying FROM orders
    WHERE rider_id = r.id AND status IN ('READY', 'PICKED_UP')
) c
WHERE r.load <> p.pending + c.carrying;
