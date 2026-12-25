// Package dispatch offers READY orders to riders: ARCHITECTURE section 7.
//
// The queue is the table dispatch_jobs, with one row per order. A worker leases
// the longest-waiting order that is due, closes its old offer if that has run
// out, and makes a new one to the best rider with room. Each of those steps is a
// transaction of its own. Any number of workers, in any number of processes, may
// run at once.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/surge"
)

const (
	defaultLease        = 5 * time.Second
	defaultReofferAfter = 15 * time.Second
	pollInterval        = 200 * time.Millisecond
	errorPause          = time.Second
	// After losing this many races in a row for a rider's last slot, the list of
	// free riders is too old to be worth finishing.
	maxLosses = 10
)

// Config is how dispatch behaves.
type Config struct {
	Workers  int           // 0 makes Run do nothing
	OfferTTL time.Duration // how long a rider has to accept
	// Riders are looked for within Radius metres, and within MaxRadius when nobody
	// there is free.
	Radius, MaxRadius float64
	// Batching prefers a rider who already fetches an order from the same restaurant
	// for somebody close to the customer.
	Batching bool
	// Surge says where riders are scarce. There the search goes up to SurgeRadius
	// metres when it finds nobody closer. nil means nowhere.
	Surge       *surge.Meter
	SurgeRadius float64

	// Lease is how long a worker has an order to itself, and how long the order
	// waits if that worker dies. 0 means 5s.
	Lease time.Duration
	// ReofferAfter is how long a rider who declined an order or let it time out is
	// left alone, before they can be offered it again. 0 means 15s.
	ReofferAfter time.Duration
	// Logger is slog.Default() when nil.
	Logger *slog.Logger
}

// Dispatcher runs the workers.
type Dispatcher struct {
	pool   *pgxpool.Pool
	riders *riders.Store
	cfg    Config
	log    *slog.Logger
	nudges chan struct{}
}

// New returns a Dispatcher. Nothing happens until Run or RunOnce.
func New(pool *pgxpool.Pool, locations *riders.Store, cfg Config) *Dispatcher {
	if cfg.Lease == 0 {
		cfg.Lease = defaultLease
	}
	if cfg.ReofferAfter == 0 {
		cfg.ReofferAfter = defaultReofferAfter
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Dispatcher{
		pool: pool, riders: locations, cfg: cfg, log: cfg.Logger,
		nudges: make(chan struct{}, max(1, cfg.Workers)),
	}
}

// Nudge wakes a sleeping worker, because an order has just become due. It never
// blocks, and nothing depends on it: the workers also poll.
func (d *Dispatcher) Nudge() {
	select {
	case d.nudges <- struct{}{}:
	default:
	}
}

// Run starts the workers and blocks until ctx is cancelled. Each of them then
// finishes the order it is working on.
func (d *Dispatcher) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range d.cfg.Workers {
		wg.Go(func() { d.work(ctx) })
	}
	wg.Wait()
}

func (d *Dispatcher) work(ctx context.Context) {
	for ctx.Err() == nil {
		worked, err := d.runSafely(context.WithoutCancel(ctx))
		if worked && err == nil {
			continue // there may be more
		}
		nudges, pause := d.nudges, pollInterval/2+rand.N(pollInterval) //nolint:gosec // jitter
		if err != nil {
			d.logFailure(ctx, err)
			nudges, pause = nil, errorPause // whatever broke needs a moment
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
		case <-nudges:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// logFailure keeps a Redis outage, which mends itself, apart from what should
// never happen.
func (d *Dispatcher) logFailure(ctx context.Context, err error) {
	level := slog.LevelError
	if errors.Is(err, errBlind) {
		level = slog.LevelWarn
	}
	d.log.Log(ctx, level, "dispatch failed, the order will be tried again", "error", err)
}

// runSafely keeps one bad order from taking the whole API down. The order comes
// back when its lease runs out.
func (d *Dispatcher) runSafely(ctx context.Context) (worked bool, err error) {
	defer func() {
		if v := recover(); v != nil {
			worked, err = true, fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	return d.RunOnce(ctx)
}

// RunOnce dispatches one order. It reports whether there was one to work on.
func (d *Dispatcher) RunOnce(ctx context.Context) (worked bool, err error) {
	// Stop when the lease runs out: by then another worker may have the order, and
	// the riders found here may be long gone.
	ctx, cancel := context.WithTimeout(ctx, d.cfg.Lease)
	defer cancel()
	id, ok, err := d.Lease(ctx)
	if err != nil || !ok {
		return false, err
	}
	if err := d.dispatch(ctx, id); err != nil {
		return true, fmt.Errorf("order %s: %w", id, err)
	}
	return true, nil
}

// Lease takes the longest-waiting order that is due. Until the lease runs out no
// other worker gets it. It is the first half of RunOnce, exported so that a test
// can be a worker that dies after it.
func (d *Dispatcher) Lease(ctx context.Context) (id uuid.UUID, ok bool, err error) {
	id, err = dbgen.New(d.pool).LeaseJob(ctx, d.cfg.Lease.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("lease a job: %w", err)
	}
	return id, true, nil
}

// dispatch closes the order's old offer and makes a new one, if it needs one.
func (d *Dispatcher) dispatch(ctx context.Context, id uuid.UUID) error {
	order, needsRider, err := d.settle(ctx, id)
	if err != nil || !needsRider {
		return err
	}
	pickup := geo.Point{Lat: order.PickupLat, Lng: order.PickupLng}
	for {
		candidates, err := d.candidates(ctx, id, pickup)
		if err != nil {
			return errors.Join(err, d.retry(ctx, id, false))
		}
		if len(candidates) == 0 {
			return d.retry(ctx, id, true)
		}
		// Each rider who turns out to be full is one fewer in the next list, so
		// this ends.
		for _, c := range candidates[:min(maxLosses, len(candidates))] {
			full, err := d.offer(ctx, id, c)
			if err != nil || !full {
				return err
			}
		}
	}
}
