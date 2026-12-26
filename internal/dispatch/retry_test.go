package dispatch

import (
	"context"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// Orders under 10 minutes come back on the next whole second. Older ones come every
// 10 seconds, always on the same second of the ten.
func TestOldOrdersRetryEveryTenSeconds(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	// retry returns the whole seconds from now to the next try.
	retry := func(id uuid.UUID) (wait int, at int64) {
		t.Helper()
		f.exec(t, `SELECT pg_sleep_until(date_trunc('second', clock_timestamp()) + interval '1.05 seconds')`)
		second := scan[int64](t, f, `SELECT floor(extract(epoch FROM clock_timestamp()))::bigint`)
		if err := f.retry(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
		if !scan[bool](t, f, `SELECT waiting AND run_at = date_trunc('second', run_at) FROM dispatch_jobs WHERE order_id = $1`, id) {
			t.Error("the job does not wait for a whole second")
		}
		at = scan[int64](t, f, `SELECT extract(epoch FROM run_at)::bigint FROM dispatch_jobs WHERE order_id = $1`, id)
		return int(at - second), at
	}
	for _, age := range []time.Duration{0, time.Minute, 10*time.Minute - 5*time.Second} {
		if wait, _ := retry(f.ready(t, age)); wait != 1 {
			t.Errorf("READY for %s: the next try is on second %d, want the next one", age, wait)
		}
	}
	for _, age := range []time.Duration{10*time.Minute + time.Second, time.Hour, 48 * time.Hour} {
		order := f.ready(t, age)
		wait, first := retry(order)
		if wait < 1 || wait > 10 {
			t.Errorf("READY for %s: the next try is in %ds, want 1 to 10", age, wait)
		}
		if _, second := retry(order); (second-first)%10 != 0 {
			t.Errorf("READY for %s: tries at %d and %d, want whole tens between them", age, first, second)
		}
	}
}

// They may not all come due together, or they would block the workers as before,
// only less often.
func TestOldOrdersSpreadOverTheTenSeconds(t *testing.T) {
	t.Parallel()
	const n = 2500
	f := newFixture(t, Config{})
	f.waiting(t, f.ready(t, time.Hour), kitchen, time.Hour, n)
	f.exec(t, `DELETE FROM dispatch_jobs WHERE NOT waiting`)
	ids, err := f.pool.Query(t.Context(), `SELECT order_id FROM dispatch_jobs`)
	if err != nil {
		t.Fatal(err)
	}
	var orders []uuid.UUID
	for ids.Next() {
		var id uuid.UUID
		if err := ids.Scan(&id); err != nil {
			t.Fatal(err)
		}
		orders = append(orders, id)
	}
	if err := ids.Err(); err != nil || len(orders) != n {
		t.Fatalf("%d orders, %v", len(orders), err)
	}
	q := dbgen.New(f.pool)
	for _, id := range orders {
		if err := q.RetryJob(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	// 250 are expected on each. With random ids, 350 is more than 6 deviations away.
	slots, most := 0, 0
	rows, err := f.pool.Query(t.Context(), `SELECT count(*)::int FROM dispatch_jobs GROUP BY extract(epoch FROM run_at)::bigint % 10`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var on int
		if err := rows.Scan(&on); err != nil {
			t.Fatal(err)
		}
		slots, most = slots+1, max(most, on)
	}
	if err := rows.Err(); err != nil || slots != 10 || most > 350 {
		t.Errorf("%d orders lie on %d of 10 seconds, at most %d on one, %v", n, slots, most, err)
	}
}

// Nothing is dropped: an old order gets a rider who comes, and the next one at once
// when that one declines.
func TestOldOrderStillGetsARider(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Workers: 2})
	order := f.ready(t, time.Hour)
	f.runOnce(t) // nobody is there
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { f.Run(ctx); close(stopped) }()
	defer func() { stop(); <-stopped }()

	waitFor := func(rider uuid.UUID, within time.Duration) {
		t.Helper()
		for deadline := time.Now().Add(within); f.offeredTo(t, order) != rider; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no offer within %s", within)
			}
		}
	}
	first := f.riderAt(t, 100)
	waitFor(first, 12*time.Second)
	second := f.riderAt(t, 200)
	// What a decline does: orders.Decline ends the offer and calls RunJobNow.
	f.exec(t, `UPDATE offers SET status = 'DECLINED' WHERE order_id = $1`, order)
	f.exec(t, `UPDATE riders SET load = 0 WHERE id = $1`, first)
	if err := dbgen.New(f.pool).RunJobNow(t.Context(), order); err != nil {
		t.Fatal(err)
	}
	waitFor(second, 3*time.Second)
}

// How long an order that already waits needs to get a rider who becomes free, while
// thousands of leftovers of an old test run wait at the same place: once with
// leftovers under 10 minutes, which are tried every second as all were before, and
// once with older ones. It takes two minutes, so it runs only with MEASURE set to the
// number of leftovers: make measure.
func TestWaitingOrderAmongLeftovers(t *testing.T) {
	leftovers, _ := strconv.Atoi(os.Getenv("MEASURE"))
	if leftovers == 0 {
		t.Skip("MEASURE is not set")
	}
	const blocks, samples = 2, 3 // of each kind
	f := newFixture(t, Config{Workers: 8})
	like := f.ready(t, time.Hour)
	f.batch(t, like, f.rider(t, 0)) // their own rider is gone, so they never take ours
	f.waiting(t, like, kitchen, time.Hour, leftovers)
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { f.Run(ctx); close(stopped) }()
	defer func() { stop(); <-stopped }()

	// offered returns the seconds from since to the offer of the order, and takes both
	// out of the way of the next one.
	offered := func(order, rider uuid.UUID, since time.Time) float64 {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); f.offeredTo(t, order) != rider; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no offer within a minute")
			}
		}
		took := scan[float64](t, f, `SELECT extract(epoch FROM created_at - $2)::float8 FROM offers WHERE order_id = $1`, order, since)
		f.exec(t, `UPDATE offers SET status = 'ACCEPTED' WHERE order_id = $1`, order)
		f.exec(t, `UPDATE orders SET rider_id = $2 WHERE id = $1`, order, rider)
		f.exec(t, `UPDATE riders SET load = capacity WHERE id = $1`, rider)
		return took
	}
	ages := []time.Duration{5 * time.Minute, 20 * time.Minute}
	waited, fresh := map[time.Duration][]float64{}, map[time.Duration][]float64{}
	for range blocks {
		for _, age := range ages {
			f.exec(t, `UPDATE dispatch_jobs SET ready_at = clock_timestamp() - make_interval(secs => $1) WHERE waiting`, age.Seconds())
			time.Sleep(12 * time.Second) // until every one of them was tried again
			for range samples {
				rider := f.rider(t, 2) // full
				f.ping(t, rider, north(100))
				order := f.ready(t, 0)
				f.batch(t, rider, order)
				for !scan[bool](t, f, `SELECT waiting FROM dispatch_jobs WHERE order_id = $1`, order) {
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(rand.N(time.Second)) //nolint:gosec // any moment of the second
				free := scan[time.Time](t, f, `UPDATE riders SET load = 1 WHERE id = $1 RETURNING clock_timestamp()`, rider)
				waited[age] = append(waited[age], offered(order, rider, free))

				// And an order that has only now become READY.
				rider = f.rider(t, 2)
				f.ping(t, rider, north(100))
				f.batch(t, rider) // before it is free, or a leftover would take it
				f.exec(t, `UPDATE riders SET load = 1 WHERE id = $1`, rider)
				order = f.ready(t, 0)
				f.Nudge() // as the handler does
				fresh[age] = append(fresh[age], offered(order, rider, scan[time.Time](t, f, `SELECT ready_at FROM orders WHERE id = $1`, order)))
			}
		}
	}
	median := func(took []float64) float64 { return (took[(len(took)-1)/2] + took[len(took)/2]) / 2 }
	for _, kind := range []struct {
		name string
		took map[time.Duration][]float64
	}{{"waiting", waited}, {"new", fresh}} {
		for _, age := range ages {
			took := slices.Sorted(slices.Values(kind.took[age]))
			t.Logf("%d leftovers of %s: a %s order got the rider after %.2fs (median), %.2fs at most, all: %.2f",
				leftovers, age, kind.name, median(took), took[len(took)-1], took)
		}
	}
	young, old := median(slices.Sorted(slices.Values(waited[ages[0]]))), median(slices.Sorted(slices.Values(waited[ages[1]])))
	if leftovers >= 2500 && old > young/2 {
		t.Errorf("old leftovers cost a waiting order %.2fs and young ones %.2fs, want at most half", old, young)
	}
}
