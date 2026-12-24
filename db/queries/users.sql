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
