-- name: CreateUser :one
INSERT INTO users (role, name, email, password_hash)
VALUES (@role, @name, @email, @password_hash)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = @email;

-- name: CreateRestaurant :exec
INSERT INTO restaurants (id, lat, lng, prep_minutes)
VALUES (@id, @lat, @lng, @prep_minutes);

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
