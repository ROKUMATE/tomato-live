-- RecordPaymentEvent returns 0 when this event was already processed. Lock the
-- order first: the foreign key makes this insert take a KEY SHARE lock on it,
-- and two events that both hold that lock deadlock when they ask for more.
-- name: RecordPaymentEvent :execrows
INSERT INTO payment_events (id, order_id, amount)
VALUES (@id, @order_id, @amount)
ON CONFLICT (id) DO NOTHING;
