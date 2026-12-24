// Package pg connects to Postgres and runs the migrations.
package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/ROKUMATE/tomato-live/db"
)

const (
	connectTimeout = 5 * time.Second
	// maxIdleInTransaction frees the locks of a process that vanished with its host
	// in the middle of a transaction. Postgres would otherwise wait for TCP to give
	// up on it, which can take hours, and dispatch would wait for that order.
	maxIdleInTransaction = "10s"
)

// Connect opens a pool of at most maxConns connections and checks that the
// database answers.
func Connect(ctx context.Context, url string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = maxIdleInTransaction
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open postgres pool: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	return pool, nil
}

// Migrator returns a goose provider for the embedded migrations. An advisory
// lock keeps two processes from migrating at once. Close it when done.
func Migrator(url string) (*goose.Provider, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, fmt.Errorf("create migration lock: %w", err)
	}
	return goose.NewProvider(goose.DialectPostgres, stdlib.OpenDB(*cfg), db.Migrations(),
		goose.WithSessionLocker(locker))
}

// IsUniqueViolation reports whether err is a unique violation of the named
// constraint or index.
func IsUniqueViolation(err error, constraint string) bool {
	return violates(err, "23505", constraint)
}

// IsForeignKeyViolation reports whether err is a violation of the named foreign
// key.
func IsForeignKeyViolation(err error, constraint string) bool {
	return violates(err, "23503", constraint)
}

func violates(err error, code, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code && pgErr.ConstraintName == constraint
}
