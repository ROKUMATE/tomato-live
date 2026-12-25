// Package testkit gives tests a real Postgres and a real Redis.
//
// By default it starts one container of each per test binary. When
// TEST_DATABASE_URL and TEST_REDIS_URL are set it uses those and never touches
// Docker; that Postgres user must be allowed to create databases.
//
// Every package that uses it needs:
//
//	func TestMain(m *testing.M) { testkit.Main(m) }
package testkit

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/redis"
)

// The same images as docker-compose.yml.
const (
	postgresImage = "postgres:16-alpine"
	redisImage    = "redis:7-alpine"
)

const startTimeout = 3 * time.Minute

var (
	mu         sync.Mutex
	containers []testcontainers.Container
)

// Main runs the tests and then removes any containers they started.
func Main(m *testing.M) {
	code := m.Run()
	for _, c := range containers {
		if err := testcontainers.TerminateContainer(c); err != nil {
			fmt.Fprintln(os.Stderr, "testkit: remove container:", err)
		}
	}
	os.Exit(code)
}

// external returns the configured servers, or "" for both to use containers.
func external() (postgres, redis string, err error) {
	postgres, redis = os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_REDIS_URL")
	if (postgres == "") != (redis == "") {
		return "", "", fmt.Errorf("set TEST_DATABASE_URL and TEST_REDIS_URL together, or neither")
	}
	return postgres, redis, nil
}

func track(c testcontainers.Container) {
	mu.Lock()
	defer mu.Unlock()
	containers = append(containers, c)
}

var postgresServer = sync.OnceValues(func() (string, error) {
	if u, _, err := external(); err != nil || u != "" {
		return u, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	c, err := tcpostgres.Run(ctx, postgresImage, tcpostgres.BasicWaitStrategies(),
		testcontainers.WithCmdArgs("-c", "max_connections=500"))
	if c != nil {
		track(c)
	}
	if err != nil {
		return "", err
	}
	return c.ConnectionString(ctx, "sslmode=disable")
})

var redisServer = sync.OnceValues(func() (string, error) {
	if _, u, err := external(); err != nil || u != "" {
		return u, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	c, err := tcredis.Run(ctx, redisImage)
	if c != nil {
		track(c)
	}
	if err != nil {
		return "", err
	}
	return c.ConnectionString(ctx)
})

// EmptyDatabase creates a database with no tables and returns its URL. It is
// dropped when the test ends.
func EmptyDatabase(t *testing.T) string {
	t.Helper()
	server, err := postgresServer()
	if err != nil {
		t.Fatalf("testkit: start postgres: %v", err)
	}
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec(t, server, "CREATE DATABASE "+name)
	t.Cleanup(func() { exec(t, server, "DROP DATABASE "+name+" WITH (FORCE)") })

	u, err := url.Parse(server)
	if err != nil {
		t.Fatal("testkit: the postgres URL is not valid")
	}
	u.Path = "/" + name
	return u.String()
}

// maxConns matches the default pool of the app. Parallel tests share one server,
// so it must allow a few hundred connections.
const maxConns = 30

// Postgres returns a pool on a new, migrated database that only this test uses.
func Postgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := EmptyDatabase(t)
	m, err := pg.Migrator(dbURL)
	if err != nil {
		t.Fatalf("testkit: %v", err)
	}
	defer func() { _ = m.Close() }()
	if _, err := m.Up(t.Context()); err != nil {
		t.Fatalf("testkit: migrate: %v", err)
	}
	pool, err := pg.Connect(t.Context(), dbURL, maxConns)
	if err != nil {
		t.Fatalf("testkit: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// RedisPrefix returns a prefix for the keys of one test, because tests share a
// Redis.
func RedisPrefix() string { return "test:" + uuid.NewString() + ":" }

// Redis returns a client on the test server. Tests share it, so start every key
// with a RedisPrefix.
func Redis(t *testing.T) *goredis.Client {
	t.Helper()
	server, err := redisServer()
	if err != nil {
		t.Fatalf("testkit: start redis: %v", err)
	}
	client, err := redis.Connect(t.Context(), server)
	if err != nil {
		t.Fatalf("testkit: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// restartableRedis runs redis-server in a loop: when it shuts down, it is back
// after 3 seconds, on the same port, with nothing in it. A ping waits for at most 1.5s
// (the rate limit, then the location), so some must notice.
var restartableRedis = sync.OnceValues(func() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	c, err := testcontainers.Run(ctx, redisImage,
		testcontainers.WithExposedPorts("6379/tcp"),
		testcontainers.WithEntrypoint("sh", "-c", "while true; do redis-server --save '' --appendonly no; sleep 3; done"),
		testcontainers.WithWaitStrategy(wait.ForLog("Ready to accept connections"), wait.ForListeningPort("6379/tcp")))
	if c != nil {
		track(c)
	}
	if err != nil {
		return "", err
	}
	return c.PortEndpoint(ctx, "6379/tcp", "redis")
})

// RestartableRedis returns the URL of a Redis that no parallel test uses, and a
// function that restarts it. It needs Docker, so without that the test is skipped.
func RestartableRedis(t *testing.T) (url string, restart func()) {
	t.Helper()
	if _, u, _ := external(); u != "" {
		t.Skip("testkit: restarting Redis needs Docker, and TEST_REDIS_URL is set")
	}
	url, err := restartableRedis()
	if err != nil {
		t.Fatalf("testkit: start redis: %v", err)
	}
	return url, func() {
		t.Helper()
		client, err := redis.Connect(t.Context(), url)
		if err != nil {
			t.Fatalf("testkit: %v", err)
		}
		defer func() { _ = client.Close() }()
		_ = client.ShutdownNoSave(t.Context()).Err() // it can't answer
	}
}

func exec(t *testing.T, server, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatalf("testkit: connect to postgres: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("testkit: %v", err)
	}
}
