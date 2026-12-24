-- +goose Up

-- True for an order that found no free rider on its last try. New orders go
-- before these, or thousands of waiting ones would keep every worker busy.
ALTER TABLE dispatch_jobs ADD COLUMN waiting boolean NOT NULL DEFAULT false;
DROP INDEX dispatch_jobs_by_ready_at;
CREATE INDEX dispatch_jobs_in_order ON dispatch_jobs (waiting, ready_at);

-- +goose Down
DROP INDEX dispatch_jobs_in_order;
CREATE INDEX dispatch_jobs_by_ready_at ON dispatch_jobs (ready_at);
ALTER TABLE dispatch_jobs DROP COLUMN waiting;
