package db_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

// These tests write SQL directly: they prove what the database refuses even
// when the Go code is wrong.

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func insert(t *testing.T, q querier, sql string, args ...any) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := q.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("insert: %v\n%s", err, sql)
	}
	return id
}

func newUser(t *testing.T, q querier, role string) uuid.UUID {
	t.Helper()
	return insert(t, q, `INSERT INTO users (role, name) VALUES ($1, $1) RETURNING id`, role)
}

func newRider(t *testing.T, q querier, capacity int) uuid.UUID {
	t.Helper()
	return insert(t, q, `INSERT INTO riders (id, capacity) VALUES ($1, $2) RETURNING id`, newUser(t, q, "rider"), capacity)
}

func newOrder(t *testing.T, q querier) uuid.UUID {
	t.Helper()
	restaurant := insert(t, q, `INSERT INTO restaurants (id, lat, lng) VALUES ($1, 12.97, 77.59) RETURNING id`,
		newUser(t, q, "restaurant"))
	return insert(t, q, `
		INSERT INTO orders (customer_id, restaurant_id, status, items, total,
		                    pickup_lat, pickup_lng, drop_lat, drop_lng, idempotency_key, request_hash)
		VALUES ($1, $2, 'READY', '[]', 100, 12.97, 77.59, 12.98, 77.60, 'key', 'hash')
		RETURNING id`, newUser(t, q, "customer"), restaurant)
}

const insertOffer = `
	INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at)
	VALUES ($1, $2, $3, 100, clock_timestamp() + interval '30 seconds')`

func assertViolates(t *testing.T, err error, code, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("got error %v, want a violation of %s", err, constraint)
	}
	if pgErr.Code != code || pgErr.ConstraintName != constraint {
		t.Fatalf("got %s on %q, want %s on %q", pgErr.Code, pgErr.ConstraintName, code, constraint)
	}
}

const (
	uniqueViolation = "23505"
	checkViolation  = "23514"
)

func TestSecondLiveOfferIsRefused(t *testing.T) {
	t.Parallel()
	pool := testkit.Postgres(t)
	for _, first := range []string{"PENDING", "ACCEPTED"} {
		for _, second := range []string{"PENDING", "ACCEPTED"} {
			t.Run(first+" then "+second, func(t *testing.T) {
				order := newOrder(t, pool)
				if _, err := pool.Exec(t.Context(), insertOffer, order, newRider(t, pool, 2), first); err != nil {
					t.Fatal(err)
				}
				_, err := pool.Exec(t.Context(), insertOffer, order, newRider(t, pool, 2), second)
				assertViolates(t, err, uniqueViolation, "one_live_offer")
			})
		}
	}
}

func TestOfferAfterClosedOffersIsAllowed(t *testing.T) {
	t.Parallel()
	pool := testkit.Postgres(t)
	order := newOrder(t, pool)
	for _, status := range []string{"DECLINED", "EXPIRED", "REVOKED", "PENDING"} {
		if _, err := pool.Exec(t.Context(), insertOffer, order, newRider(t, pool, 2), status); err != nil {
			t.Errorf("%s offer was refused: %v", status, err)
		}
	}
}

func TestLoadOutsideCapacityIsRefused(t *testing.T) {
	t.Parallel()
	pool := testkit.Postgres(t)
	rider := newRider(t, pool, 2)
	for _, load := range []int{0, 1, 2} {
		if _, err := pool.Exec(t.Context(), `UPDATE riders SET load = $2 WHERE id = $1`, rider, load); err != nil {
			t.Errorf("load %d of 2 was refused: %v", load, err)
		}
	}
	for _, load := range []int{3, -1} {
		_, err := pool.Exec(t.Context(), `UPDATE riders SET load = $2 WHERE id = $1`, rider, load)
		assertViolates(t, err, checkViolation, "riders_load_within_capacity")
	}
	_, err := pool.Exec(t.Context(), `UPDATE riders SET capacity = 1 WHERE id = $1`, rider)
	assertViolates(t, err, checkViolation, "riders_load_within_capacity")
}

func TestSecondOrderWithSameIdempotencyKeyIsRefused(t *testing.T) {
	t.Parallel()
	pool := testkit.Postgres(t)
	order := newOrder(t, pool)
	_, err := pool.Exec(t.Context(), `
		INSERT INTO orders (customer_id, restaurant_id, items, total, pickup_lat, pickup_lng,
		                    drop_lat, drop_lng, idempotency_key, request_hash)
		SELECT customer_id, restaurant_id, items, total, pickup_lat, pickup_lng,
		       drop_lat, drop_lng, idempotency_key, 'other'
		FROM orders WHERE id = $1`, order)
	assertViolates(t, err, uniqueViolation, "orders_customer_idempotency_key")
}

func TestMigrationsGoDownAndUpAgain(t *testing.T) {
	t.Parallel()
	m, err := pg.Migrator(testkit.EmptyDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	if _, err := m.Up(t.Context()); err != nil {
		t.Fatalf("up: %v", err)
	}
	if _, err := m.DownTo(t.Context(), 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := m.Up(t.Context()); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// The race-check skill trusts test/race/invariants.sql, so prove that each query
// finds the violation it is for. The guards are dropped inside a transaction
// that is rolled back.
func TestInvariantQueriesFindViolations(t *testing.T) {
	t.Parallel()
	pool := testkit.Postgres(t)
	query, err := os.ReadFile("../test/race/invariants.sql")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		want    string // "" means no violation
		arrange func(t *testing.T, tx pgx.Tx)
	}{
		{"consistent data", "", func(t *testing.T, tx pgx.Tx) {
			pending, carrying := newRider(t, tx, 2), newRider(t, tx, 2)
			mustExec(t, tx, insertOffer, newOrder(t, tx), pending, "PENDING")
			order := newOrder(t, tx)
			mustExec(t, tx, insertOffer, order, carrying, "ACCEPTED")
			mustExec(t, tx, `UPDATE orders SET rider_id = $2 WHERE id = $1`, order, carrying)
			mustExec(t, tx, `UPDATE riders SET load = 1 WHERE id IN ($1, $2)`, pending, carrying)
		}},
		{"two accepted offers", "two_accepted_offers", func(t *testing.T, tx pgx.Tx) {
			mustExec(t, tx, `DROP INDEX one_live_offer`)
			order := newOrder(t, tx)
			mustExec(t, tx, insertOffer, order, newRider(t, tx, 2), "ACCEPTED")
			mustExec(t, tx, insertOffer, order, newRider(t, tx, 2), "ACCEPTED")
		}},
		{"load over capacity", "load_over_capacity", func(t *testing.T, tx pgx.Tx) {
			mustExec(t, tx, `ALTER TABLE riders DROP CONSTRAINT riders_load_within_capacity`)
			rider := newRider(t, tx, 1)
			mustExec(t, tx, insertOffer, newOrder(t, tx), rider, "PENDING")
			mustExec(t, tx, insertOffer, newOrder(t, tx), rider, "PENDING")
			mustExec(t, tx, `UPDATE riders SET load = 2 WHERE id = $1`, rider)
		}},
		{"leaked slot", "load_mismatch", func(t *testing.T, tx pgx.Tx) {
			mustExec(t, tx, `UPDATE riders SET load = 1 WHERE id = $1`, newRider(t, tx, 2))
		}},
		{"slot never reserved", "load_mismatch", func(t *testing.T, tx pgx.Tx) {
			mustExec(t, tx, insertOffer, newOrder(t, tx), newRider(t, tx, 2), "PENDING")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx, err := pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			tt.arrange(t, tx)

			rows, err := tx.Query(t.Context(), string(query))
			if err != nil {
				t.Fatal(err)
			}
			found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
				var invariant, subject, detail string
				err := row.Scan(&invariant, &subject, &detail)
				return invariant, err
			})
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.want == "" && len(found) != 0:
				t.Errorf("got %v, want no violations", found)
			case tt.want != "" && (len(found) != 1 || found[0] != tt.want):
				t.Errorf("got %v, want one %s", found, tt.want)
			}
		})
	}
}

func mustExec(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

// A deployment migrates while the app of the release before runs. Its transactions lock
// the order and then the offer.
func TestBatchingMigratesNextToARunningApp(t *testing.T) {
	t.Parallel()
	pool := testkit.Postgres(t)
	order := newOrder(t, pool)
	m, err := pg.Migrator(pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	if _, err := m.DownTo(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM orders WHERE id = $1 FOR UPDATE`, order); err != nil {
		t.Fatal(err)
	}
	migrated := make(chan error, 1)
	go func() {
		_, err := m.Up(t.Context())
		migrated <- err
	}()
	// Until the migration waits for this transaction.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waits bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_locks
			WHERE NOT granted AND relation = 'orders'::regclass
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waits); err != nil {
			t.Fatal(err)
		}
		if waits {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the migration does not wait for the order")
		}
	}
	if _, err := tx.Exec(t.Context(), `UPDATE offers SET status = 'EXPIRED' WHERE order_id = $1`, order); err != nil {
		t.Errorf("the app: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Errorf("the app: %v", err)
	}
	if err := <-migrated; err != nil {
		t.Errorf("the migration: %v", err)
	}
}
