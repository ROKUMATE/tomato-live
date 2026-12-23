-- Bulk inserts for /api/eval/actors.

-- name: CopyUsers :copyfrom
INSERT INTO users (id, role, name) VALUES (@id, @role, @name);

-- name: CopyRiders :copyfrom
INSERT INTO riders (id, capacity) VALUES (@id, @capacity);

-- name: CopyRestaurants :copyfrom
INSERT INTO restaurants (id, lat, lng, prep_minutes, menu) VALUES (@id, @lat, @lng, @prep_minutes, @menu);

-- name: CopyCustomers :copyfrom
INSERT INTO customers (id, lat, lng) VALUES (@id, @lat, @lng);
