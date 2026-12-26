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
	"sync"
	"syscall"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/dispatch"
	"github.com/ROKUMATE/tomato-live/internal/evalhooks"
	"github.com/ROKUMATE/tomato-live/internal/httpapi"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/payments"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/config"
	"github.com/ROKUMATE/tomato-live/internal/platform/logging"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/redis"
	"github.com/ROKUMATE/tomato-live/internal/ratelimit"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/support"
	"github.com/ROKUMATE/tomato-live/internal/surge"
	"github.com/ROKUMATE/tomato-live/internal/track"
	"github.com/ROKUMATE/tomato-live/web"
)

// version is the commit of this build. The Dockerfile sets it.
var version = "dev"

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

	pool, err := pg.Connect(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	rdb, err := redis.Connect(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	// Runs before the two above close what the background work uses.
	var background sync.WaitGroup
	defer background.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	accounts := auth.NewService(pool, auth.NewTokens(cfg.JWTSecret, clock.System))
	if cfg.AdminEmail != "" {
		if err := accounts.EnsureAdmin(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			return err
		}
	}

	locations := riders.NewStore(rdb, "", clock.System, cfg.OfflineAfter)
	background.Go(func() { locations.RunSweeper(ctx) })
	var meter *surge.Meter // nil never sees a surge
	if cfg.Surge {
		meter = surge.New(pool, locations, clock.System, 0)
		background.Go(func() { meter.Run(ctx) })
	}
	dispatcher := dispatch.New(pool, locations, dispatch.Config{
		Workers: cfg.DispatchWorkers, OfferTTL: cfg.OfferTTL,
		Radius: cfg.DispatchRadius, MaxRadius: cfg.DispatchMaxRadius, Batching: cfg.Batching,
		Surge: meter, SurgeRadius: cfg.DispatchSurgeRadius,
	})
	background.Go(func() { dispatcher.Run(ctx) })
	hub := track.NewHub(pool, locations, clock.System, cfg.MaxStreams)
	background.Go(func() { hub.Run(ctx) })

	// Listen first: the mock payment provider needs our own address.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	deps := httpapi.Deps{
		Version: version,
		Auth:    accounts,
		Orders: orders.NewService(pool, orders.Config{
			EvalMode: cfg.EvalMode, Nudge: dispatcher.Nudge, Changed: locations.OrderChanged, Live: hub.Live, StopsBefore: hub.StopsBefore,
		}),
		Payments: payments.NewService(pool, payments.Config{
			Secret:     cfg.WebhookSecret,
			AutoAccept: cfg.AutoAcceptOnPayment,
			WebhookURL: localURL(ln) + "/api/payments/webhook",
			Changed:    locations.OrderChanged,
		}, clock.System),
		Riders: riders.NewService(pool, locations, dispatcher.Nudge),
		Track:  hub,
		Surge:  meter,
		Support: support.NewService(pool, rdb, support.Config{
			APIKey: cfg.AnthropicAPIKey, Model: cfg.LLMModel, DailyLimit: cfg.LLMDailyLimit,
			OfflineAfter: cfg.OfflineAfter, Live: hub.LiveMany,
		}, clock.System),
		MockPayments: cfg.MockPayments,
		Pages:        web.Files(),
		Ready: []httpapi.Dependency{
			{Name: "postgres", Ping: pool.Ping},
			{Name: "redis", Ping: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }},
		},
	}
	if deps.Pages == nil {
		slog.Warn("the frontend is not in this binary, only the API: run `make web` before building")
	}
	if cfg.RateLimit {
		deps.Limits = ratelimit.New(rdb, ratelimit.Config{TrustedProxy: cfg.TrustedProxy})
	} else {
		slog.Warn("RATE_LIMIT is off: only support questions are limited")
	}
	if cfg.DispatchWorkers == 0 {
		slog.Warn("DISPATCH_WORKERS is 0: another copy of the app has to dispatch the orders")
	}
	if cfg.MockPayments {
		slog.Warn("MOCK_PAYMENTS is on: customers can pay for their orders without money")
	}
	if cfg.AnthropicAPIKey == "" || cfg.LLMDailyLimit == 0 {
		slog.Info("support answers come from templates: ANTHROPIC_API_KEY is empty, or LLM_DAILY_LIMIT is 0")
	} else {
		slog.Info("support asks a language model", "model", cfg.LLMModel, "daily_limit", cfg.LLMDailyLimit)
	}
	if cfg.EvalMode {
		slog.Warn("EVAL_MODE is on: anyone can create accounts at /api/eval/actors, and clients set prices")
		deps.Eval = evalhooks.NewService(pool, accounts.Tokens(), locations)
	}
	slog.Info("listening", "addr", ln.Addr().String(), "version", version)
	return httpapi.Serve(ctx, ln, httpapi.NewRouter(deps), cfg.ShutdownTimeout)
}

// localURL returns a URL that reaches ln from this process.
func localURL(ln net.Listener) string {
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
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
