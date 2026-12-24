-- +goose Up

-- True for an order that found no free rider on its last try. New orders go
-- before these, or thousands of waiting ones would keep every worker busy.
ALTER TABLE dispatch_jobs ADD COLUMN waiting boolean NOT NULL DEFAULT false;
DROP INDEX dispatch_jobs_by_ready_at;
CREATE INDEX dispatch_jobs_in_order ON dispatch_jobs (waiting, (CASE WHEN waiting THEN run_at END), ready_at);

-- Which call to /api/eval/actors created the user. Dispatch keeps the test runs
-- apart with it. NULL for every real account.
ALTER TABLE users ADD COLUMN eval_batch uuid;
CREATE INDEX users_eval_riders ON users (eval_batch) WHERE eval_batch IS NOT NULL AND role = 'rider';

-- +goose Down
DROP INDEX users_eval_riders;
ALTER TABLE users DROP COLUMN eval_batch;
DROP INDEX dispatch_jobs_in_order;
CREATE INDEX dispatch_jobs_by_ready_at ON dispatch_jobs (ready_at);
ALTER TABLE dispatch_jobs DROP COLUMN waiting;
