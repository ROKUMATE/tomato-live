package dispatch

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/surge"
)

// surging is a dispatcher with a meter that the test tells when to measure.
type surging struct {
	*fixture
	meter *surge.Meter
	ahead atomic.Int64 // how far the meter's clock is ahead
}

func newSurging(t *testing.T) *surging {
	t.Helper()
	s := &surging{fixture: newFixture(t, Config{Batching: true})}
	s.meter = surge.New(s.pool, s.store, func() time.Time { return time.Now().Add(time.Duration(s.ahead.Load())) }, 0)
	s.cfg.Surge, s.cfg.SurgeRadius = s.meter, 12_000
	return s
}

func (s *surging) measure(t *testing.T) surge.Reading {
	t.Helper()
	if err := s.meter.Measure(t.Context()); err != nil {
		t.Fatal(err)
	}
	r, ok := s.meter.At(kitchen)
	if !ok {
		t.Fatal("there is no reading right after a measurement")
	}
	return r
}

func (s *surging) offersTo(t *testing.T, rider uuid.UUID) int {
	t.Helper()
	return scan[int](t, s.fixture, `SELECT count(*) FROM offers WHERE rider_id = $1`, rider)
}

// Ten orders and two free slots nearby: a rider 10 km away gets what is left, and the
// near slots go first. An open offer changes neither side, so the surge does not end
// because of the offers it leads to.
func TestSurgeReachesFurther(t *testing.T) {
	t.Parallel()
	s := newSurging(t)
	for range 10 {
		s.ready(t, time.Minute)
	}
	near, far, tooFar := s.riderAt(t, 500), s.riderAt(t, 10_000), s.riderAt(t, 12_500)
	want := surge.Reading{Demand: 10, Supply: 2, Ratio: 5, Surging: true}
	if got := s.measure(t); got != want {
		t.Errorf("measured %+v, want %+v", got, want)
	}
	for range 10 {
		s.runOnce(t)
	}
	if s.offersTo(t, near) != 2 || s.offersTo(t, far) != 2 || s.offersTo(t, tooFar) != 0 {
		t.Errorf("offers: %d near, %d far, %d too far; want 2, 2, 0", s.offersTo(t, near), s.offersTo(t, far), s.offersTo(t, tooFar))
	}
	if n := scan[int](t, s.fixture, `SELECT count(*) FROM offers WHERE surge AND surge_ratio = 5`); n != 4 {
		t.Errorf("%d of 4 offers say that they were made in a surge", n)
	}
	if got := s.measure(t); got != want {
		t.Errorf("with 2 open offers nearby it is %+v, want %+v", got, want)
	}

	// Riders arrive, and it is over. The far rider is not asked again.
	for range 3 {
		s.riderAt(t, 300)
	}
	if got := s.measure(t); got.Surging || got.Supply != 8 {
		t.Errorf("with 8 slots it is %+v", got)
	}
}

func TestOneOrderIsNoSurge(t *testing.T) {
	t.Parallel()
	s := newSurging(t)
	order, far := s.ready(t, time.Minute), s.riderAt(t, 10_000)
	if got, want := s.measure(t), (surge.Reading{Demand: 1, Ratio: 1}); got != want {
		t.Errorf("measured %+v, want %+v", got, want)
	}
	s.runOnce(t)
	if s.offersTo(t, far) != 0 {
		t.Error("a rider outside the normal radius was asked")
	}
	s.riderAt(t, 7000)
	s.makeDue(t, order)
	s.runOnce(t)
	if n := scan[int](t, s.fixture, `SELECT count(*) FROM offers WHERE NOT surge AND surge_ratio = 1`); n != 1 {
		t.Error("the offer does not say what was measured")
	}
}

// Orders that an old test run left behind are READY for ever.
func TestLeftoversAreNoSurge(t *testing.T) {
	t.Parallel()
	s := newSurging(t)
	for range 20 {
		s.ready(t, 11*time.Minute)
	}
	if got := s.measure(t); got != (surge.Reading{}) {
		t.Errorf("measured %+v, want nothing", got)
	}
	s.ready(t, 9*time.Minute)
	if got := s.measure(t); got.Demand != 1 {
		t.Errorf("measured %+v, want the one that is 9 minutes old", got)
	}
}

// Only orders without a rider are demand, and only riders who are online are supply.
func TestWhatIsCounted(t *testing.T) {
	t.Parallel()
	s := newSurging(t)
	taken, cancelled := s.ready(t, 0), s.ready(t, 0)
	full, offline := s.rider(t, 2), s.riderAt(t, 100)
	s.ping(t, full, north(100))
	s.forget(t, offline)
	s.exec(t, `UPDATE orders SET rider_id = $1 WHERE id = $2`, full, taken)
	s.exec(t, `UPDATE orders SET status = 'CANCELLED' WHERE id = $1`, cancelled)
	if got := s.measure(t); got != (surge.Reading{}) {
		t.Errorf("measured %+v, want nothing", got)
	}
}

// When measuring fails for a while, the last result must not live on.
func TestOldReadingIsNoSurge(t *testing.T) {
	t.Parallel()
	s := newSurging(t)
	for range 5 {
		s.ready(t, 0)
	}
	far := s.riderAt(t, 10_000)
	if got := s.measure(t); !got.Surging {
		t.Fatalf("measured %+v, want a surge", got)
	}
	s.ahead.Store(int64(11 * time.Second))
	if r, ok := s.meter.At(kitchen); ok {
		t.Errorf("after 11s it still says %+v", r)
	}
	s.runOnce(t)
	if s.offersTo(t, far) != 0 {
		t.Error("a rider outside the normal radius was asked")
	}
	s.riderAt(t, 100)
	s.runOnce(t)
	if n := scan[int](t, s.fixture, `SELECT count(*) FROM offers WHERE surge_ratio IS NULL AND NOT surge`); n != 1 {
		t.Error("the offer claims a measurement")
	}
}

// In a surge a pair may have customers up to 3 km apart.
func TestBatchingInASurge(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		orders int
		drop   float64
		want   bool
	}{
		"surge, 2900 m apart":    {5, 4900, true},
		"surge, 3100 m apart":    {5, 5100, false},
		"no surge, 2900 m apart": {1, 4900, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSurging(t)
			restaurant, nearest, courier := s.restaurant(t), s.riderAt(t, 100), s.riderAt(t, 400)
			s.exec(t, `UPDATE riders SET load = 1 WHERE id = $1`, nearest) // 1 slot
			first := s.readyFrom(t, restaurant, 2000)
			s.has(t, courier, first) // 1 slot left
			second := s.readyFrom(t, restaurant, tt.drop)
			for range tt.orders - 1 {
				s.ready(t, 0)
			}
			s.measure(t)
			s.exec(t, `UPDATE dispatch_jobs SET run_at = clock_timestamp() + interval '1 hour' WHERE order_id <> $1`, second)
			s.runOnce(t)
			want, mate := nearest, uuid.Nil
			if tt.want {
				want, mate = courier, first
			}
			if s.offeredTo(t, second) != want || s.pairedWith(t, second) != mate {
				t.Errorf("batched with %v, want %v", s.pairedWith(t, second), mate)
			}
		})
	}
}
