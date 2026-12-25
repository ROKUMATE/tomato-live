-- name: CreateUser :one
INSERT INTO users (role, name, email, password_hash)
VALUES (@role, @name, @email, @password_hash)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = @email;

-- name: CreateRestaurant :exec
INSERT INTO restaurants (id, lat, lng, prep_minutes, menu)
VALUES (@id, @lat, @lng, @prep_minutes, @menu);

-- name: CreateCustomer :exec
INSERT INTO customers (id, lat, lng)
VALUES (@id, @lat, @lng);

-- name: GetCustomer :one
SELECT * FROM customers WHERE id = @id;

-- name: GetRestaurant :one
SELECT * FROM restaurants WHERE id = @id;

-- name: GetPrepMinutes :one
SELECT prep_minutes FROM restaurants WHERE id = @id;

-- name: ListRestaurants :many
SELECT r.*, u.name, u.created_at
FROM restaurants r
JOIN users u ON u.id = r.id
WHERE sqlc.narg('before_at')::timestamptz IS NULL
   OR (u.created_at, u.id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid)
ORDER BY u.created_at DESC, u.id DESC
LIMIT @max_rows;

-- name: CreateRider :exec
INSERT INTO riders (id, capacity)
VALUES (@id, @capacity);

-- UpsertAdmin returns no row when the email belongs to a user who is not an admin.
-- name: UpsertAdmin :one
INSERT INTO users (role, name, email, password_hash)
VALUES ('admin', @name, @email, @password_hash)
ON CONFLICT (email) DO UPDATE
    SET name = EXCLUDED.name, password_hash = EXCLUDED.password_hash
    WHERE users.role = 'admin'
RETURNING *;

-- name: ListUserNames :many
SELECT id, name FROM users WHERE id = ANY (@ids::uuid[]);

-- ListOpsRiders returns the riders of online, and everybody who still has an order to
-- deliver that is no leftover. Whoever is online comes first, and among them whoever
-- carries something, so a cut takes silent riders before it takes anybody else.
-- name: ListOpsRiders :many
SELECT r.id, u.name, r.capacity, r.load
FROM riders r
JOIN users u ON u.id = r.id
WHERE r.id IN (SELECT unnest(@online::uuid[])
               UNION
               SELECT o.rider_id FROM orders o WHERE o.status IN ('READY', 'PICKED_UP') AND o.rider_id IS NOT NULL
                 AND o.placed_at >= clock_timestamp() - make_interval(secs => @leftover_seconds::float8))
  AND (NOT @only_eval::bool OR u.eval_batch IS NOT NULL)
ORDER BY r.id <> ALL (@online::uuid[]), r.load = 0, r.id
LIMIT @max_rows;
