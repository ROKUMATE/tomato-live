package dispatch

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	testkit.Main(m)
}

var kitchen = geo.Point{Lat: 12.9716, Lng: 77.5946}

func north(metres float64) geo.Point {
	return geo.Point{Lat: kitchen.Lat + metres/111_320, Lng: kitchen.Lng}
}

// fixture is a dispatcher whose steps the test calls one by one.
type fixture struct {
	*Dispatcher
	pool   *pgxpool.Pool
	store  *riders.Store
	rdb    *goredis.Client
	prefix string // of the store's keys
}

func newFixture(t *testing.T, cfg Config) *fixture {
	t.Helper()
	if cfg.OfferTTL == 0 {
		cfg.OfferTTL = 30 * time.Second
	}
	cfg.Radius, cfg.MaxRadius = 5000, 8000
	pool := testkit.Postgres(t)
	rdb, prefix := testkit.Redis(t), testkit.RedisPrefix()
	store := riders.NewStore(rdb, prefix, clock.System, time.Minute)
	return &fixture{New(pool, store, cfg), pool, store, rdb, prefix}
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

func scan[T any](t *testing.T, f *fixture, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func (f *fixture) user(t *testing.T, role string) uuid.UUID {
	t.Helper()
	return scan[uuid.UUID](t, f, `INSERT INTO users (role, name) VALUES ($1, $1) RETURNING id`, role)
}

// rider creates a rider with capacity 2 who has not pinged.
func (f *fixture) rider(t *testing.T, load int) uuid.UUID {
	t.Helper()
	id := f.user(t, "rider")
	f.exec(t, `INSERT INTO riders (id, capacity, load) VALUES ($1, 2, $2)`, id, load)
	return id
}

func (f *fixture) ping(t *testing.T, id uuid.UUID, at geo.Point) {
	t.Helper()
	if err := f.store.Ping(t.Context(), id, at); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) riderAt(t *testing.T, metres float64) uuid.UUID {
	t.Helper()
	id := f.rider(t, 0)
	f.ping(t, id, north(metres))
	return id
}

// ready creates an order that has been READY for some time, with its job.
func (f *fixture) ready(t *testing.T, since time.Duration) uuid.UUID {
	t.Helper()
	restaurant := f.user(t, "restaurant")
	f.exec(t, `INSERT INTO restaurants (id, lat, lng) VALUES ($1, $2, $3)`, restaurant, kitchen.Lat, kitchen.Lng)
	id := scan[uuid.UUID](t, f, `
		INSERT INTO orders (customer_id, restaurant_id, status, payment_status, items, total, pickup_lat, pickup_lng,
		                    drop_lat, drop_lng, idempotency_key, request_hash, ready_at)
		VALUES ($1, $2, 'READY', 'PAID', '[]', 100, $3, $4, 12.98, 77.6, 'k', '', clock_timestamp() - make_interval(secs => $5))
		RETURNING id`, f.user(t, "customer"), restaurant, kitchen.Lat, kitchen.Lng, since.Seconds())
	f.exec(t, `INSERT INTO dispatch_jobs (order_id, ready_at) SELECT id, ready_at FROM orders WHERE id = $1`, id)
	return id
}

// waiting creates n orders like the given one, which have found nobody for some time.
func (f *fixture) waiting(t *testing.T, like uuid.UUID, pickup geo.Point, since time.Duration, n int) {
	t.Helper()
	f.exec(t, `
		WITH placed AS (
			INSERT INTO orders (customer_id, restaurant_id, status, payment_status, items, total, pickup_lat, pickup_lng,
			                    drop_lat, drop_lng, idempotency_key, request_hash, ready_at)
			SELECT customer_id, restaurant_id, 'READY', 'PAID', '[]', 100, $2, $3, 12.98, 77.6, 'waiting ' || i, '',
			       clock_timestamp() - make_interval(secs => $4)
			FROM orders, generate_series(1, $5) i WHERE id = $1
			RETURNING id, ready_at)
		INSERT INTO dispatch_jobs (order_id, ready_at, waiting) SELECT id, ready_at, true FROM placed`,
		like, pickup.Lat, pickup.Lng, since.Seconds(), n)
}

// batch puts riders, and the restaurants of orders, into one new eval batch, as if
// one call to /api/eval/actors had created them.
func (f *fixture) batch(t *testing.T, ridersAndOrders ...uuid.UUID) {
	t.Helper()
	f.exec(t, `UPDATE users SET eval_batch = $1
		WHERE id = ANY ($2) OR id IN (SELECT restaurant_id FROM orders WHERE id = ANY ($2))`, uuid.New(), ridersAndOrders)
}

func (f *fixture) seed(t *testing.T, id uuid.UUID, at geo.Point) {
	t.Helper()
	if err := f.store.Seed(t.Context(), map[uuid.UUID]geo.Point{id: at}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) runOnce(t *testing.T) {
	t.Helper()
	if worked, err := f.RunOnce(t.Context()); err != nil || !worked {
		t.Fatalf("RunOnce: %t, %v", worked, err)
	}
}

func (f *fixture) makeDue(t *testing.T, id uuid.UUID) {
	t.Helper()
	f.exec(t, `UPDATE dispatch_jobs SET run_at = clock_timestamp() WHERE order_id = $1`, id)
}

// offeredTo returns the rider of the order's pending offer, or uuid.Nil.
func (f *fixture) offeredTo(t *testing.T, id uuid.UUID) uuid.UUID {
	t.Helper()
	return scan[uuid.UUID](t, f, `SELECT COALESCE((SELECT rider_id FROM offers WHERE order_id = $1 AND status = 'PENDING'), $2)`, id, uuid.Nil)
}

func (f *fixture) events(t *testing.T, id uuid.UUID) string {
	t.Helper()
	return scan[string](t, f, `SELECT COALESCE(string_agg(type, ' ' ORDER BY id), '') FROM order_events WHERE order_id = $1`, id)
}

func TestCandidatesAreRanked(t *testing.T) {
	t.Parallel()
	for name, oneBatch := range map[string]bool{"real accounts": false, "within one eval batch": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testCandidatesAreRanked(t, oneBatch)
		})
	}
}

func testCandidatesAreRanked(t *testing.T, oneBatch bool) {
	f := newFixture(t, Config{})
	order := f.ready(t, 0)
	refuse := func(id uuid.UUID, ago string) {
		f.exec(t, `INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at, responded_at)
			VALUES ($1, $2, 'DECLINED', 1, clock_timestamp(), clock_timestamp() - $3::text::interval)`, order, id, ago)
	}
	seed := func(metres float64) uuid.UUID {
		id := f.rider(t, 0)
		f.seed(t, id, north(metres))
		return id
	}
	refusedLongAgo, refusedJustNow, refusedSeeded := f.riderAt(t, 100), f.riderAt(t, 110), seed(120)
	refuse(refusedLongAgo, "16 seconds")
	refuse(refusedJustNow, "14 seconds")
	refuse(refusedSeeded, "16 seconds")
	seeded, far, near := seed(200), f.riderAt(t, 900), f.riderAt(t, 800)
	full := f.rider(t, 2)
	f.ping(t, full, north(50))
	f.ping(t, uuid.New(), north(10)) // pinged, but has no account
	if oneBatch {
		f.batch(t, order, refusedLongAgo, refusedJustNow, refusedSeeded, seeded, far, near, full)
	}

	found, err := f.candidates(t.Context(), order, kitchen)
	if err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{near, far, seeded, refusedLongAgo, refusedSeeded}
	if len(found) != len(want) {
		t.Fatalf("found %d candidates, want %d", len(found), len(want))
	}
	for i, c := range found {
		if c.ID != want[i] {
			t.Errorf("number %d is %+v, want %s", i+1, c, want[i])
		}
	}
}

// 50 nearest riders are only the first look.
func TestCandidatesBehindACrowd(t *testing.T) {
	t.Parallel()
	const crowd = 130
	for name, arrange := range map[string]func(t *testing.T, f *fixture){
		"who are all full": func(t *testing.T, f *fixture) {
			for range crowd {
				f.ping(t, f.rider(t, 2), north(100))
			}
		},
		"who never pinged": func(t *testing.T, f *fixture) {
			places := map[uuid.UUID]geo.Point{}
			for range crowd {
				places[f.rider(t, 0)] = north(100)
			}
			if err := f.store.Seed(t.Context(), places); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, Config{})
			arrange(t, f)
			behind := f.riderAt(t, 900)
			found, err := f.candidates(t.Context(), f.ready(t, 0), kitchen)
			if err != nil || len(found) == 0 || found[0].ID != behind {
				t.Errorf("the free rider behind them does not come first: %d candidates, %v", len(found), err)
			}
		})
	}
}

func TestRadiusWidensOnlyWhenNobodyIsFree(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	order := f.ready(t, 0)
	assertFound := func(want ...uuid.UUID) {
		t.Helper()
		found, err := f.candidates(t.Context(), order, kitchen)
		if err != nil || len(found) != len(want) {
			t.Fatalf("found %+v, %v, want %v", found, err, want)
		}
		for i := range want {
			if found[i].ID != want[i] {
				t.Errorf("found %+v, want %v", found, want)
			}
		}
	}
	f.riderAt(t, 9000)
	assertFound()
	far := f.riderAt(t, 7000)
	assertFound(far)
	near := f.riderAt(t, 4000)
	assertFound(near)
	f.exec(t, `UPDATE riders SET load = 2 WHERE id = $1`, near)
	assertFound(far)
}

// The judges may run their tests one after the other at the same place.
func TestLeftoverOrdersLeaveTheNextTestAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	leftovers := []uuid.UUID{f.rider(t, 0)} // batch A had a rider, who is gone
	for range 20 {
		leftovers = append(leftovers, f.ready(t, 61*time.Second))
	}
	f.batch(t, leftovers...)
	b1, b2 := f.riderAt(t, 100), f.riderAt(t, 200)
	order := f.ready(t, 0)
	f.batch(t, b1, b2, order)

	for range 3 {
		for range 21 {
			f.runOnce(t)
		}
		f.exec(t, `UPDATE dispatch_jobs SET run_at = clock_timestamp()`)
	}
	if got := f.offeredTo(t, order); got != b1 {
		t.Errorf("the order of batch B was offered to %s, want its nearest rider", got)
	}
	if n := scan[int](t, f, `SELECT count(*) FROM offers`); n != 1 {
		t.Errorf("%d offers were made, want only that one", n)
	}
	if n := scan[int](t, f, `SELECT count(*) FROM dispatch_jobs WHERE waiting`); n != 20 {
		t.Errorf("%d orders of batch A are waiting, want all 20", n)
	}
}

// Riders who are still online from the last test must not get the orders of this
// one, wherever its own riders are.
func TestLeftoverRidersComeLast(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		leftovers int
		place     func(t *testing.T, f *fixture) uuid.UUID // the free rider of batch B
	}{
		"behind one who pings at the door":          {1, func(t *testing.T, f *fixture) uuid.UUID { return f.riderAt(t, 900) }},
		"behind more than the first search returns": {60, func(t *testing.T, f *fixture) uuid.UUID { return f.riderAt(t, 900) }},
		"beyond the first circle":                   {1, func(t *testing.T, f *fixture) uuid.UUID { return f.riderAt(t, 7000) }},
		"who never pinged": {1, func(t *testing.T, f *fixture) uuid.UUID {
			id := f.rider(t, 0)
			f.seed(t, id, north(900))
			return id
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, Config{})
			var old []uuid.UUID
			for range tt.leftovers {
				old = append(old, f.riderAt(t, 10))
			}
			f.batch(t, old...)
			own, order := tt.place(t, f), f.ready(t, 0)
			f.batch(t, own, order)
			found, err := f.candidates(t.Context(), order, kitchen)
			if err != nil || len(found) != 1+tt.leftovers || found[0].ID != own {
				t.Fatalf("found %+v, %v, want %s first", found, err, own)
			}

			// Without a free rider of its own the order may take one of theirs, but only
			// in its first minute.
			f.exec(t, `UPDATE riders SET load = capacity WHERE id = $1`, own)
			if found, err = f.candidates(t.Context(), order, kitchen); err != nil || len(found) != tt.leftovers {
				t.Errorf("in the first minute: %d candidates, %v, want %d", len(found), err, tt.leftovers)
			}
			f.exec(t, `UPDATE orders SET ready_at = ready_at - interval '61 seconds' WHERE id = $1`, order)
			if found, err = f.candidates(t.Context(), order, kitchen); err != nil || len(found) != 0 {
				t.Errorf("after a minute: %d candidates, %v, want none", len(found), err)
			}
		})
	}
}

// A test may create its riders in one call and its restaurants in another, and
// real accounts have no batch. Neither may keep an order waiting.
func TestBatchesThatStillMatch(t *testing.T) {
	t.Parallel()
	for name, arrange := range map[string]func(t *testing.T, f *fixture, rider, order uuid.UUID){
		"riders and restaurants from two calls": func(t *testing.T, f *fixture, rider, order uuid.UUID) {
			f.batch(t, rider)
			f.batch(t, order)
		},
		"a rider without a batch": func(t *testing.T, f *fixture, _, order uuid.UUID) {
			f.batch(t, order, f.rider(t, 0))
		},
		"a restaurant without a batch": func(t *testing.T, f *fixture, rider, _ uuid.UUID) { f.batch(t, rider) },
	} {
		for age, since := range map[string]time.Duration{"new": 0, "waiting for long": 10 * time.Minute} {
			t.Run(name+", "+age, func(t *testing.T) {
				t.Parallel()
				f := newFixture(t, Config{})
				near, order := f.riderAt(t, 100), f.ready(t, since)
				arrange(t, f, near, order)
				f.runOnce(t)
				if got := f.offeredTo(t, order); got != near {
					t.Errorf("offered to %s, want the rider", got)
				}
			})
		}
	}
}

// After 10 lost races in a row the list is loaded again, so the nearest rider,
// who has room by then, gets the offer and not the 11th.
func TestReloadsAfterTenLostRaces(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	order := f.ready(t, 0)
	nearest := f.riderAt(t, 100)
	for i := range 14 {
		f.riderAt(t, float64(200+100*i))
	}
	// The first 10 reservations find a rider who is full. A sequence keeps counting
	// when a transaction rolls back.
	f.exec(t, `CREATE SEQUENCE attempts`)
	f.exec(t, `CREATE FUNCTION lose() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF nextval('attempts') <= 10 THEN RETURN NULL; END IF; RETURN NEW; END $$`)
	f.exec(t, `CREATE TRIGGER lose BEFORE UPDATE ON riders FOR EACH ROW EXECUTE FUNCTION lose()`)
	f.runOnce(t)
	if got := f.offeredTo(t, order); got != nearest {
		t.Errorf("offered to %s, want the nearest, %s", got, nearest)
	}
	if n := scan[int](t, f, `SELECT last_value FROM attempts`); n != 11 {
		t.Errorf("%d attempts, want 11", n)
	}
}

func TestExpiredOfferMovesToTheNextRider(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{OfferTTL: 100 * time.Millisecond, ReofferAfter: time.Minute})
	order := f.ready(t, time.Minute)
	first, second := f.riderAt(t, 100), f.riderAt(t, 200)
	expire := func() {
		t.Helper()
		f.exec(t, `SELECT pg_sleep_until(run_at) FROM dispatch_jobs WHERE order_id = $1`, order)
		f.runOnce(t)
	}

	f.runOnce(t)
	if got := f.offeredTo(t, order); got != first {
		t.Fatalf("offered to %s, want the nearest", got)
	}
	if n := scan[int](t, f, `SELECT count(*) FROM offers f JOIN dispatch_jobs j USING (order_id) WHERE j.run_at = f.expires_at`); n != 1 {
		t.Error("the job does not wake up when the offer runs out")
	}
	expire()
	if got := f.offeredTo(t, order); got != second {
		t.Fatalf("offered to %s, want the second nearest", got)
	}
	expire() // both have had it, and it is too soon to ask again
	if got := f.offeredTo(t, order); got != uuid.Nil {
		t.Fatalf("offered to %s again at once", got)
	}
	if n := scan[int](t, f, `SELECT sum(load)::int FROM riders`); n != 0 {
		t.Errorf("%d slots are taken with no offer open", n)
	}
	// A minute goes by. Sleeping through a short window instead fails on a slow machine.
	f.exec(t, `UPDATE offers SET expires_at = expires_at - interval '1 minute' WHERE order_id = $1`, order)
	f.makeDue(t, order)
	f.runOnce(t)
	if got := f.offeredTo(t, order); got != first {
		t.Errorf("offered to %s, want the nearest again", got)
	}
	if n := scan[int](t, f, `SELECT count(DISTINCT id) FROM offers`); n != 3 {
		t.Errorf("%d offers, want 3", n)
	}
	if got, want := f.events(t, order), "offer_expired offer_expired no_rider_available"; got != want {
		t.Errorf("events are %q, want %q", got, want)
	}
}

func TestNoRiderEventOncePerWaitingSpell(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{OfferTTL: 50 * time.Millisecond})
	order := f.ready(t, 0)
	retry := func(times int) {
		t.Helper()
		for range times {
			f.makeDue(t, order)
			f.runOnce(t)
		}
	}
	retry(3)
	if got := f.events(t, order); got != "no_rider_available" {
		t.Fatalf("events after 3 retries: %q", got)
	}
	f.riderAt(t, 100)
	retry(1)
	f.exec(t, `SELECT pg_sleep(0.05)`)
	retry(3)
	if got, want := f.events(t, order), "no_rider_available offer_expired no_rider_available"; got != want {
		t.Errorf("events after the second spell: %q, want %q", got, want)
	}
}

// Without the shared second, two waiting orders never come due together, and
// whichever wakes up first takes the slot.
func TestLongestWaitingOrderGoesFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	newer, older := f.ready(t, time.Second), f.ready(t, 9*time.Minute)
	// Not at the same moment, but within one second of the database clock.
	f.exec(t, `SELECT pg_sleep_until(date_trunc('second', clock_timestamp()) + interval '1.1 seconds')`)
	for _, id := range []uuid.UUID{newer, older} {
		if err := f.retry(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `SELECT pg_sleep(0.2)`)
	}
	if n := scan[int](t, f, `SELECT count(DISTINCT run_at) FROM dispatch_jobs WHERE run_at = date_trunc('second', run_at)`); n != 1 {
		t.Fatal("the two orders do not come due together")
	}
	if _, ok, err := f.Lease(t.Context()); ok || err != nil {
		t.Fatalf("an order was leased before it was due: %v", err)
	}
	rider := f.riderAt(t, 100)
	f.exec(t, `UPDATE riders SET load = 1 WHERE id = $1`, rider) // one slot left
	f.exec(t, `SELECT pg_sleep_until(min(run_at)) FROM dispatch_jobs`)
	f.runOnce(t)
	f.runOnce(t)
	if f.offeredTo(t, older) != rider || f.offeredTo(t, newer) != uuid.Nil {
		t.Error("the slot did not go to the order that waited longest")
	}
}

// When there are more waiting orders than the workers can try in a second, the
// oldest are due again before the others had their turn. A rider who is free then
// helps nobody if the oldest, whom they can't serve, are always tried first.
func TestEveryWaitingOrderGetsItsTurn(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	oldest, older, newer := f.ready(t, time.Hour), f.ready(t, 10*time.Minute), f.ready(t, time.Second)
	// The oldest was tried in the last second, and the other two were not reached.
	f.exec(t, `UPDATE dispatch_jobs SET waiting = true,
		run_at = (SELECT date_trunc('second', clock_timestamp())) - CASE WHEN order_id = $1 THEN interval '0' ELSE interval '1 second' END`, oldest)
	for i, want := range []uuid.UUID{older, newer, oldest} {
		if got, ok, err := f.Lease(t.Context()); !ok || err != nil || got != want {
			t.Fatalf("lease %d: got %s, %t, %v, want %s", i+1, got, ok, err, want)
		}
	}
}

// Only an order that found nobody free goes behind the new ones, and only until
// something else happens to it.
func TestWhoCountsAsWaiting(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	order := f.ready(t, 0)
	assertWaiting := func(after string, want bool) {
		t.Helper()
		if got := scan[bool](t, f, `SELECT waiting FROM dispatch_jobs WHERE order_id = $1`, order); got != want {
			t.Errorf("after %s: waiting is %t", after, got)
		}
	}
	setWaiting := func() {
		t.Helper()
		f.exec(t, `UPDATE dispatch_jobs SET waiting = true WHERE order_id = $1`, order)
	}
	assertWaiting("READY", false)
	f.runOnce(t)
	assertWaiting("finding nobody", true)

	f.riderAt(t, 100)
	f.makeDue(t, order)
	if _, ok, err := f.Lease(t.Context()); !ok || err != nil {
		t.Fatalf("lease: %t, %v", ok, err)
	}
	assertWaiting("a lease", true)
	f.makeDue(t, order)
	f.runOnce(t)
	assertWaiting("an offer", false)

	setWaiting()
	f.makeDue(t, order)
	f.runOnce(t) // the offer is still open
	assertWaiting("going back to sleep", false)

	setWaiting()
	if err := dbgen.New(f.pool).RunJobNow(t.Context(), order); err != nil {
		t.Fatal(err)
	}
	assertWaiting("a decline", false)
}

// Every order that waits for less than 10 minutes is tried again every second. 2,500 of them are more than 8
// workers can do in that time, so without an order of their own the new ones
// would never be reached.
func TestNewOrderIsNotStarved(t *testing.T) {
	t.Parallel()
	const waiting = 2500
	f := newFixture(t, Config{Workers: 8})
	elsewhere := north(200_000) // nobody is there
	f.waiting(t, f.ready(t, time.Hour), elsewhere, 9*time.Minute, waiting)

	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { f.Run(ctx); close(stopped) }()
	defer func() { stop(); <-stopped }()
	time.Sleep(2 * time.Second) // the workers are in the middle of them

	rider := f.riderAt(t, 100)
	// The hour-old order at this kitchen takes one of the rider's two slots.
	order := f.ready(t, 0)
	f.Nudge()
	for deadline := time.Now().Add(20 * time.Second); f.offeredTo(t, order) != rider; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the new order got no offer within 20s")
		}
	}
	took := scan[float64](t, f, `SELECT extract(epoch FROM f.created_at - o.ready_at)::float8
		FROM orders o JOIN offers f ON f.order_id = o.id WHERE o.id = $1`, order)
	t.Logf("offered after %.3fs, with %d orders waiting", took, waiting)
	if took > 1 {
		t.Errorf("the new order got its offer after %.3fs, want within 1s", took)
	}
}

// A lease can run out while its worker is still busy. Then several workers have
// the same order, and only one of them may make an offer.
func TestManyWorkersOnOneOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	const workers = 10
	for i := range workers {
		f.riderAt(t, float64(100+i))
	}
	for range 10 {
		order := f.ready(t, 0)
		errs := make([]error, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range workers {
			wg.Go(func() {
				<-start
				errs[i] = f.dispatch(t.Context(), order)
			})
		}
		close(start)
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Error(err)
		}
		if n := scan[int](t, f, `SELECT count(*) FROM offers WHERE order_id = $1`, order); n != 1 {
			t.Errorf("%d offers for one order", n)
		}
	}
	if n := scan[int](t, f, `SELECT sum(load)::int FROM riders`); n != 10 {
		t.Errorf("%d slots are taken by 10 offers", n)
	}
}

// The same for a worker that is slow, and acts on what it saw before another one
// made an offer.
func TestSlowWorkerDoesNotDisturbTheOffer(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	order := f.ready(t, 0)
	first, second := f.riderAt(t, 100), f.riderAt(t, 200)
	f.runOnce(t)
	runAt := func() time.Time {
		return scan[time.Time](t, f, `SELECT run_at FROM dispatch_jobs WHERE order_id = $1`, order)
	}
	before := runAt()

	full, err := f.offer(t.Context(), order, candidate{Nearby: riders.Nearby{ID: second}})
	if full || err != nil {
		t.Errorf("a second offer: full %t, %v", full, err)
	}
	if err := f.retry(t.Context(), order, true); err != nil {
		t.Error(err)
	}
	if got := f.offeredTo(t, order); got != first {
		t.Errorf("offered to %s", got)
	}
	if n := scan[int](t, f, `SELECT load FROM riders WHERE id = $1`, second); n != 0 {
		t.Error("the second rider lost a slot")
	}
	if got := f.events(t, order); got != "" {
		t.Errorf("events are %q", got)
	}
	if !runAt().Equal(before) {
		t.Error("the job no longer wakes up when the offer runs out")
	}

	// A lease that starts too early goes back to sleep.
	f.makeDue(t, order)
	f.runOnce(t)
	if !runAt().Equal(before) {
		t.Error("the job does not sleep until the offer runs out")
	}
}

func TestFinishedOrdersLeaveTheQueue(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	rider := f.riderAt(t, 100)
	cancelled, assigned := f.ready(t, 0), f.ready(t, 0)
	f.exec(t, `UPDATE orders SET status = 'CANCELLED' WHERE id = $1`, cancelled)
	f.exec(t, `UPDATE orders SET rider_id = $2 WHERE id = $1`, assigned, rider)
	f.runOnce(t)
	f.runOnce(t)
	if n := scan[int](t, f, `SELECT count(*) FROM dispatch_jobs`); n != 0 {
		t.Errorf("%d jobs are left", n)
	}
	if n := scan[int](t, f, `SELECT count(*) FROM offers`); n != 0 {
		t.Errorf("%d offers were made", n)
	}
}

// An order can be cancelled or taken between two steps of the same tick. Its job
// must not stay behind until the lease runs out.
func TestOrderFinishedDuringATick(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	rider := f.riderAt(t, 100)
	for name, finish := range map[string]string{
		"cancelled": `UPDATE orders SET status = 'CANCELLED' WHERE id = $1 AND $2::uuid IS NOT NULL`,
		"assigned":  `UPDATE orders SET rider_id = $2 WHERE id = $1`,
	} {
		for step, run := range map[string]func(uuid.UUID) error{
			"offer": func(id uuid.UUID) error {
				_, err := f.offer(t.Context(), id, candidate{Nearby: riders.Nearby{ID: rider}})
				return err
			},
			"retry": func(id uuid.UUID) error { return f.retry(t.Context(), id, true) },
		} {
			order := f.ready(t, 0)
			f.exec(t, finish, order, rider)
			if err := run(order); err != nil {
				t.Errorf("%s before %s: %v", name, step, err)
			}
			if n := scan[int](t, f, `SELECT count(*) FROM dispatch_jobs WHERE order_id = $1`, order); n != 0 {
				t.Errorf("%s before %s: the job is still there", name, step)
			}
			if got := f.events(t, order); got != "" {
				t.Errorf("%s before %s: events are %q", name, step, got)
			}
		}
	}
	if n := scan[int](t, f, `SELECT load FROM riders WHERE id = $1`, rider); n != 0 {
		t.Errorf("the rider's load is %d", n)
	}
}

func TestLostRedisIsNotTheSameAsNoRider(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	rdb := testkit.Redis(t)
	f.riders = riders.NewStore(rdb, testkit.RedisPrefix(), clock.System, time.Minute)
	if err := rdb.Close(); err != nil {
		t.Fatal(err)
	}
	order := f.ready(t, 0)
	worked, err := f.RunOnce(t.Context())
	if !worked || !errors.Is(err, errBlind) {
		t.Errorf("got %t, %v, want errBlind", worked, err)
	}
	if got := f.events(t, order); got != "" {
		t.Errorf("events are %q", got)
	}
	if n := scan[int](t, f, `SELECT count(*) FROM dispatch_jobs WHERE run_at <= clock_timestamp() + interval '1 second'`); n != 1 {
		t.Error("the order is not tried again within a second")
	}
}

// Dying in a tick must cost one lease, not the process.
func TestPanicInATickIsContained(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	f.ready(t, 0)
	f.riders = nil
	worked, err := f.runSafely(t.Context())
	if !worked || err == nil || !strings.Contains(err.Error(), "panic") {
		t.Errorf("got %t, %v", worked, err)
	}
	if n := scan[int](t, f, `SELECT count(*) FROM dispatch_jobs`); n != 1 {
		t.Error("the order left the queue")
	}
}

func TestRunStopsCleanly(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Workers: 8})
	for range 40 {
		f.riderAt(t, 100)
		f.ready(t, 0)
	}
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { f.Run(ctx); close(stopped) }()
	for scan[int](t, f, `SELECT count(*) FROM offers`) == 0 {
		time.Sleep(time.Millisecond)
	}
	stop()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the workers did not stop")
	}
	// Every tick was finished: nothing is half done, and nothing holds a lease.
	half := scan[string](t, f, `SELECT COALESCE(string_agg(j.order_id::text, ' '), '') FROM dispatch_jobs j
		LEFT JOIN offers f USING (order_id) WHERE f.id IS NULL AND j.run_at > clock_timestamp()`)
	if half != "" {
		t.Errorf("orders without an offer are still leased: %s", half)
	}
	if n := scan[int](t, f, `SELECT (SELECT sum(load) FROM riders) - (SELECT count(*) FROM offers)`); n != 0 {
		t.Errorf("slots and offers differ by %d", n)
	}
}

func TestRunWithoutWorkersReturns(t *testing.T) {
	t.Parallel()
	d := New(nil, nil, Config{Workers: 0})
	for range 3 {
		d.Nudge() // must not block
	}
	d.Run(t.Context())
}

// A host that vanishes in the middle of a transaction must not hold its order
// lock until TCP notices.
func TestAbandonedTransactionsEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	if got := scan[string](t, f, `SELECT current_setting('idle_in_transaction_session_timeout')`); got != "10s" {
		t.Errorf("idle_in_transaction_session_timeout is %s", got)
	}
}
