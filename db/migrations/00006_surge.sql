-- +goose Up

-- How many orders waited per free slot around the restaurant when the offer was made,
-- and whether that was a surge. The ratio alone doesn't tell: two orders and no rider
-- are no surge. NULL when nobody measured.
ALTER TABLE offers ADD COLUMN surge_ratio double precision;
ALTER TABLE offers ADD COLUMN surge boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE offers DROP COLUMN surge;
ALTER TABLE offers DROP COLUMN surge_ratio;
