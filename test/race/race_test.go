package race

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
)

// The judges' simulator, but all at once: 300 orders for 200 slots.
func TestEverybodyAtOnce(t *testing.T) {
	const (
		hotspots, perHotspot = 5, 60
		ridersEach, capacity = 20, 2
		cancels              = 15
		total                = hotspots * perHotspot
	)
	w := newWorld(t, options{
		workers: 10, offerTTL: 600 * time.Millisecond, reofferAfter: 300 * time.Millisecond,
		// The race detector makes a small machine so slow that a worker can need more
		// than the usual 5s for one order. It would give up and log an error, and that
		// is not what this test is about. The tests of dying workers cover lapsed leases.
		lease: 30 * time.Second,
	})
	type job struct {
		id         uuid.UUID
		restaurant actor
	}
	var jobs []job
	restaurants := map[uuid.UUID]actor{} // by order
	places := map[actor]geo.Point{}
	for i := range hotspots {
		centre := north(float64(i) * 1500)
		restaurant := w.restaurant(centre)
		for _, id := range w.accepted(restaurant, perHotspot) {
			jobs = append(jobs, job{id, restaurant})
			restaurants[id] = restaurant
		}
		for range ridersEach {
			places[w.rider(capacity)] = centre.RandomWithin(800)
		}
	}
	for rider, at := range places {
		w.ping(rider, at)
	}
	riders := w.newCrowd()
	riders.ignore, riders.lastGasp = 0.12, 0.12
	riders.ridesFor = 300 * time.Millisecond
	riders.pingEvery = 5 * time.Second // as in the brief
	// 285 orders need a rider and there are 200 slots, so without deliveries some
	// order must find nobody free.
	riders.departure = make(chan struct{})
	stopMonitor := w.monitor()
	w.start()
	riders.ride(places)

	began := time.Now()
	go func() {
		defer close(riders.departure)
		const query = `SELECT count(*) FROM order_events WHERE type = 'no_rider_available'`
		for deadline := began.Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			var n int
			if err := w.pool.QueryRow(context.Background(), query).Scan(&n); err != nil {
				t.Errorf("look for waiting orders: %v", err)
			}
			if n > 0 {
				return
			}
		}
	}()
	cancelling := make(chan int)
	go func() {
		done, next := 0, 0
		order := rand.Perm(total) //nolint:gosec // which orders are cancelled
		for deadline := began.Add(30 * time.Second); done < cancels && time.Now().Before(deadline); {
			time.Sleep(jitter(80 * time.Millisecond))
			// A third are any order, READY or not. The others have an offer that is
			// being answered, or a rider on the way.
			id := jobs[order[next%total]].id
			next++
			if done%3 != 0 {
				err := w.pool.QueryRow(context.Background(), `
					SELECT o.id FROM orders o JOIN offers f ON f.order_id = o.id
					WHERE o.status = 'READY' AND f.status IN ('PENDING', 'ACCEPTED')
					ORDER BY random() LIMIT 1`).Scan(&id)
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				}
				if err != nil {
					t.Errorf("pick an order to cancel: %v", err)
					break
				}
			}
			switch code := w.setStatus(id, "CANCELLED", restaurants[id].Token); code {
			case http.StatusOK:
				done++
			case http.StatusConflict: // picked up or cancelled already
			default:
				t.Errorf("CANCELLED: got %d", code)
			}
		}
		cancelling <- done
	}()
	inParallel(total, func(i int) {
		// An order that is cancelled before it is READY can't become READY.
		if code := w.setStatus(jobs[i].id, "READY", jobs[i].restaurant.Token); code != http.StatusOK && code != http.StatusConflict {
			t.Errorf("READY: got %d", code)
		}
	})
	if done := <-cancelling; done != cancels {
		t.Errorf("only %d orders could be cancelled", done)
	}
	w.waitUntil("unfinished orders", `SELECT count(*) FROM orders WHERE status NOT IN ('DELIVERED', 'CANCELLED')`, time.Minute)
	took := time.Since(began)
	w.waitUntil("dispatch jobs", `SELECT count(*) FROM dispatch_jobs`, 10*time.Second)
	riders.stopRiding()
	checks := stopMonitor()
	w.stop()

	if n := scan[int](w, `SELECT count(*) FROM orders WHERE status = 'CANCELLED'`); n != cancels {
		t.Errorf("%d orders are cancelled, want %d", n, cancels)
	}
	if n := scan[int](w, `SELECT count(*) FROM orders WHERE status = 'DELIVERED'`); n != total-cancels {
		t.Errorf("%d orders are delivered, want %d", n, total-cancels)
	}
	if n := scan[int](w, `SELECT count(*) FROM riders WHERE load <> 0`); n != 0 {
		t.Errorf("%d riders still have load", n)
	}
	assertWinners(t, w, riders)
	w.assertInvariants()
	peak := w.assertPeakLoad()
	w.assertNoErrorsLogged()

	expired := scan[int](w, `SELECT count(*) FROM offers WHERE status = 'EXPIRED'`)
	revoked := scan[int](w, `SELECT count(*) FROM offers WHERE status = 'REVOKED'`)
	waited := scan[int](w, `SELECT count(DISTINCT order_id) FROM order_events WHERE type = 'no_rider_available'`)
	offers := scan[int](w, `SELECT count(*) FROM offers`)
	batched := w.assertBatches()
	inSurge := scan[int](w, `SELECT count(*) FROM offers WHERE surge`)
	if n := w.deadlocks(); n != 0 {
		t.Errorf("Postgres saw %d deadlocks", n)
	}
	t.Logf("%d orders in %v: %d offers, %d expired, %d ignored, %d revoked by cancels, accepts at the deadline: %d in time and %d answers too late, "+
		"%d orders had to wait for a rider, peak load %d of %d, %d offers batched, %d in a surge, invariants checked %d times during the run",
		total, took.Round(time.Millisecond), offers, expired, riders.ignored.Load(), revoked,
		riders.inTimeAtLast.Load(), riders.late.Load(), waited, peak, capacity, batched, inSurge, checks)
	if !batching && batched > 0 || !surging && inSurge > 0 {
		t.Errorf("a feature that is off made %d batched offers and %d in a surge", batched, inSurge)
	}
	// Without these the run was too gentle to prove anything.
	needed := map[string]int{
		"expired offers": expired, "late accepts": int(riders.late.Load()), "accepts just in time": int(riders.inTimeAtLast.Load()),
		"offers revoked by a cancellation": revoked, "orders that found nobody free": waited, "full riders": max(0, peak-capacity+1), "checks during the run": checks,
	}
	if batching {
		needed["batched offers"] = batched
	}
	if surging {
		needed["offers in a surge"] = inSurge
	}
	for what, n := range needed {
		if n == 0 {
			t.Errorf("the run had no %s, so it proves nothing", what)
		}
	}
}

// assertWinners compares who was told 200 with who has the order.
func assertWinners(t *testing.T, w *world, c *crowd) {
	t.Helper()
	rows, err := w.pool.Query(t.Context(), `SELECT id, rider_id, status FROM orders`)
	if err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	var rider *uuid.UUID
	var status string
	_, err = pgx.ForEachRow(rows, []any{&id, &rider, &status}, func() error {
		winner, won := c.winners[id]
		if won != (rider != nil) || (won && winner != *rider) {
			t.Errorf("order %s belongs to %v, but the rider who was told 200 is %v (%t)", id, rider, winner, won)
		}
		// Between two taps on the same offer only a cancellation can change the answer.
		if c.torn[id] && status != "CANCELLED" {
			t.Errorf("order %s: parallel accepts of one offer got different answers", id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Expiry is a fact of the database clock, not something a worker has to do first.
func TestLateAcceptWithoutWorkers(t *testing.T) {
	t.Parallel()
	// Long enough for a busy machine to look at the offer before it runs out.
	w := newWorld(t, options{workers: 0, offerTTL: 2 * time.Second})
	w.start()
	rider := w.rider(2)
	w.ping(rider, north(100))
	order := w.readyOrder(w.restaurant(city))
	if worked, err := w.apps[0].dispatcher.RunOnce(t.Context()); err != nil || !worked {
		t.Fatalf("dispatch: %t, %v", worked, err)
	}
	o := w.waitForOffer(rider, order, time.Second)

	w.exec(`SELECT pg_sleep_until(expires_at + interval '50 milliseconds') FROM offers WHERE id = $1`, o.OfferID)
	w.assertAccept(rider, o.OfferID, http.StatusConflict, "OFFER_EXPIRED")
	if s := scan[string](w, `SELECT status FROM offers WHERE id = $1`, o.OfferID); s != "PENDING" {
		t.Errorf("the offer is %s: a worker was running, so this proves nothing", s)
	}
	if n := scan[int](w, `SELECT count(*) FROM orders WHERE rider_id IS NOT NULL`); n != 0 {
		t.Error("the order has a rider")
	}
	w.assertInvariants()
}

func TestNearestFirstThenTheNext(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{workers: 4, offerTTL: 500 * time.Millisecond})
	far, near, middle := w.rider(2), w.rider(2), w.rider(2)
	w.ping(far, north(900))
	w.ping(near, north(100))
	w.ping(middle, north(500))
	w.start()
	order := w.readyOrder(w.restaurant(city))

	first := w.waitForOffer(near, order, 2*time.Second)
	w.assertNoOffers(middle)
	second := w.waitForOffer(middle, order, 3*time.Second)
	if early := scan[bool](w, `SELECT b.created_at < a.expires_at FROM offers a, offers b WHERE a.id = $1 AND b.id = $2`, first.OfferID, second.OfferID); early {
		t.Error("the second rider was asked before the first one's time was up")
	}
	w.assertAccept(near, first.OfferID, http.StatusConflict, "OFFER_EXPIRED")
	w.assertAccept(middle, second.OfferID, http.StatusOK, "")
	w.assertAccept(near, first.OfferID, http.StatusConflict, "OFFER_EXPIRED")
	w.assertNoOffers(far)
	w.assertAssigned(order, middle)
	w.assertInvariants()
	w.assertNoErrorsLogged()
}

// The sweeper never runs in these tests.
func TestSilentRiderGetsNoOffers(t *testing.T) {
	t.Parallel()
	const offlineAfter = time.Second
	w := newWorld(t, options{workers: 4, offerTTL: 30 * time.Second, offlineAfter: offlineAfter})
	silent, active := w.rider(2), w.rider(2)
	w.ping(silent, north(100))
	w.start()
	time.Sleep(offlineAfter)
	w.ping(active, north(900))
	order := w.readyOrder(w.restaurant(city))

	w.waitForOffer(active, order, 2*time.Second)
	w.assertNoOffers(silent)
	if err := w.rdb.ZScore(t.Context(), w.prefix+"geo:riders", silent.ID.String()).Err(); err != nil {
		t.Errorf("the silent rider is gone from the index, so this proves nothing: %v", err)
	}
	w.ping(silent, north(100))
	w.waitForOffer(silent, w.readyOrder(w.restaurant(city)), 2*time.Second)
	w.assertNoErrorsLogged()
}

func TestOrderWaitsForTheFirstRider(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{workers: 4, offerTTL: 30 * time.Second})
	w.start()
	order := w.readyOrder(w.restaurant(city))
	time.Sleep(2500 * time.Millisecond) // several retries
	if n := scan[int](w, `SELECT count(*) FROM orders o JOIN dispatch_jobs j ON j.order_id = o.id WHERE o.status = 'READY'`); n != 1 {
		t.Fatal("the order did not wait")
	}
	rider := w.rider(2)
	w.ping(rider, north(100))
	w.waitForOffer(rider, order, 2*time.Second)
	if n := scan[int](w, `SELECT count(*) FROM order_events WHERE type = 'no_rider_available'`); n != 1 {
		t.Errorf("%d no_rider_available events for one wait, want 1", n)
	}
	w.assertNoErrorsLogged()
}

func TestWorkerDiesAfterLeasing(t *testing.T) {
	t.Parallel()
	const lease = 700 * time.Millisecond
	w := newWorld(t, options{workers: 4, offerTTL: 30 * time.Second, lease: lease})
	rider := w.rider(1)
	w.ping(rider, north(100))
	order := w.readyOrder(w.restaurant(city))

	if id, ok, err := w.apps[0].dispatcher.Lease(t.Context()); !ok || err != nil || id != order {
		t.Fatalf("leased %s, %t, %v", id, ok, err)
	}
	// That worker is never heard of again.
	leased := time.Now()
	w.start()
	w.waitForOffer(rider, order, lease+time.Second)
	if waited := time.Since(leased); waited < lease/2 {
		t.Errorf("dispatched after %v: the lease kept nobody away, so this proves nothing", waited)
	}
	w.assertInvariants()
	w.assertNoErrorsLogged()
}

// The same, but later: the worker had reserved the slot and not committed yet.
func TestWorkerDiesBeforeCommitting(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{workers: 4, offerTTL: 30 * time.Second})
	rider := w.rider(1)
	w.ping(rider, north(100))
	order := w.readyOrder(w.restaurant(city))

	conn, err := pgx.Connect(t.Context(), w.pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`SELECT 1 FROM orders WHERE id = '` + order.String() + `' FOR UPDATE`,
		`UPDATE riders SET load = load + 1 WHERE load < capacity`,
	} {
		if _, err := tx.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	w.start()
	time.Sleep(300 * time.Millisecond)
	w.assertNoOffers(rider) // the workers wait for the order lock
	w.exec(`SELECT pg_terminate_backend($1)`, conn.PgConn().PID())

	w.waitForOffer(rider, order, 2*time.Second) // needs the rider's only slot
	w.assertInvariants()
	w.assertNoErrorsLogged()
}

func TestRedisRestart(t *testing.T) {
	t.Parallel()
	url, restart := testkit.RestartableRedis(t)
	w := newWorld(t, options{workers: 4, offerTTL: 600 * time.Millisecond, reofferAfter: 300 * time.Millisecond, redisURL: url})
	w.pingsMayFail = true
	runID := func() string {
		info, err := w.rdb.InfoMap(t.Context(), "server").Result()
		if err != nil {
			t.Fatal(err)
		}
		return info["Server"]["run_id"]
	}
	restaurant := w.restaurant(city)
	orders := w.accepted(restaurant, 40)
	places := map[actor]geo.Point{}
	for range 10 {
		places[w.rider(2)] = city.RandomWithin(800)
	}
	for rider, at := range places {
		w.ping(rider, at)
	}
	before := runID()
	riders := w.newCrowd()
	riders.pingEvery = 200 * time.Millisecond
	w.start()
	riders.ride(places)
	for _, id := range orders[:20] {
		w.markReady(id, restaurant)
	}
	restart()
	for _, id := range orders[20:] {
		w.markReady(id, restaurant)
		time.Sleep(30 * time.Millisecond)
	}
	w.waitUntil("undelivered orders", `SELECT count(*) FROM orders WHERE status <> 'DELIVERED'`, 30*time.Second)
	riders.stopRiding()
	w.stop()

	if after := runID(); after == before {
		t.Error("Redis did not restart, so this proves nothing")
	}
	if w.pingsLost.Load() == 0 {
		t.Error("no ping noticed that Redis was down, so this proves nothing")
	}
	assertWinners(t, w, riders)
	w.assertInvariants()
	w.assertNoErrorsLogged()
	t.Logf("%d pings were lost while Redis was down", w.pingsLost.Load())
}

func TestRidersWhoPingBeatSeededRiders(t *testing.T) {
	t.Parallel()
	for name, crowd := range map[string]string{
		"one seeded rider":                   "1",
		"more than the first search returns": "60",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, options{workers: 4, offerTTL: 400 * time.Millisecond})
			// Within 1 km of near, and seen just now.
			rec := w.call("POST", "/api/eval/actors", `{"riders":`+crowd+`,"near":{"lat":12.9716,"lng":77.5946}}`, "")
			if rec.Code != http.StatusCreated {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
			rider := w.rider(2)
			w.ping(rider, north(2000))
			w.start()
			order := w.readyOrder(w.restaurant(city))

			w.waitForOffer(rider, order, 2*time.Second)
			if n := scan[int](w, `SELECT count(*) FROM offers`); n != 1 {
				t.Errorf("%d offers were made, want only that one", n)
			}
			// They are not left out: when the real rider says nothing, it is their turn.
			w.waitUntil("orders without a second offer",
				`SELECT count(*) FROM orders o WHERE (SELECT count(*) FROM offers f WHERE f.order_id = o.id) < 2`, 3*time.Second)
			w.assertNoErrorsLogged()
		})
	}
}

// TestEverybodyAtOnce trusts this counter to stay at 0, so show that it moves.
func TestDeadlocksAreCounted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	ids := []uuid.UUID{w.rider(2).ID, w.rider(2).ID}
	begin := func() pgx.Tx {
		tx, err := w.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	txs := []pgx.Tx{begin(), begin()}
	lock := func(tx pgx.Tx, id uuid.UUID) error {
		_, err := tx.Exec(t.Context(), `UPDATE riders SET load = 1 WHERE id = $1`, id)
		return err
	}
	for i, tx := range txs {
		if err := lock(tx, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	errs := make([]error, 2)
	inParallel(2, func(i int) {
		errs[i] = lock(txs[i], ids[1-i])
		_ = txs[i].Rollback(context.Background())
	})
	if !slices.ContainsFunc(errs, func(err error) bool { return err != nil }) {
		t.Fatal("there was no deadlock")
	}
	if n := w.deadlocks(); n != 1 {
		t.Errorf("Postgres counted %d deadlocks, want 1", n)
	}
}
