// Command tomato is the Tomato Live backend.
//
//	tomato serve                     run the API
//	tomato migrate [up|down|status]  change or show the database schema
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/config"
	"github.com/ROKUMATE/tomato-live/internal/platform/logging"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/redis"
)

const usage = "usage: tomato serve | tomato migrate [up|down|status]"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "tomato:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 1 && args[0] == "serve":
		return serve(ctx)
	case len(args) == 1 && args[0] == "migrate":
		return migrate(ctx, "up")
	case len(args) == 2 && args[0] == "migrate":
		return migrate(ctx, args[1])
	default:
		return errors.New(usage)
	}
}

func serve(ctx context.Context) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	slog.SetDefault(logging.New(os.Stdout, cfg.LogLevel))

	pool, err := pg.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	rdb, err := redis.Connect(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	accounts := auth.NewService(pool, auth.NewTokens(cfg.JWTSecret, clock.System))
	if cfg.AdminEmail != "" {
		if err := accounts.EnsureAdmin(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			return err
		}
	}

	router := httpapi.NewRouter(httpapi.Deps{
		Auth: accounts,
		Ready: []httpapi.Dependency{
			{Name: "postgres", Ping: pool.Ping},
			{Name: "redis", Ping: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }},
		},
	})
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	slog.Info("listening", "addr", ln.Addr().String())
	return httpapi.Serve(ctx, ln, router, cfg.ShutdownTimeout)
}

func migrate(ctx context.Context, direction string) error {
	url, err := config.LoadDatabaseURL(os.Getenv)
	if err != nil {
		return err
	}
	m, err := pg.Migrator(url)
	if err != nil {
		return err
	}
	defer func() { _ = m.Close() }()

	switch direction {
	case "up":
		results, err := m.Up(ctx)
		if err != nil {
			return err
		}
		for _, r := range results {
			fmt.Println(r)
		}
	case "down":
		result, err := m.Down(ctx)
		if err != nil {
			return err
		}
		fmt.Println(result)
	case "status":
		// Printed below, as it is after every change.
	default:
		return errors.New(usage)
	}

	current, latest, err := m.GetVersions(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("schema version %d of %d\n", current, latest)
	return nil
}
