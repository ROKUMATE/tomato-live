package dispatch

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func (f *fixture) restaurant(t *testing.T) uuid.UUID {
	t.Helper()
	id := f.user(t, "restaurant")
	f.exec(t, `INSERT INTO restaurants (id, lat, lng) VALUES ($1, $2, $3)`, id, kitchen.Lat, kitchen.Lng)
	return id
}

// readyFrom creates an order that is READY now, for a customer some metres north of
// the restaurant.
func (f *fixture) readyFrom(t *testing.T, restaurant uuid.UUID, drop float64) uuid.UUID {
	t.Helper()
	at := north(drop)
	id := scan[uuid.UUID](t, f, `
		INSERT INTO orders (customer_id, restaurant_id, status, payment_status, items, total, pickup_lat, pickup_lng,
		                    drop_lat, drop_lng, idempotency_key, request_hash, ready_at)
		VALUES ($1, $2, 'READY', 'PAID', '[]', 100, $3, $4, $5, $6, 'k', '', clock_timestamp())
		RETURNING id`, f.user(t, "customer"), restaurant, kitchen.Lat, kitchen.Lng, at.Lat, at.Lng)
	f.exec(t, `INSERT INTO dispatch_jobs (order_id, ready_at) SELECT id, ready_at FROM orders WHERE id = $1`, id)
	return id
}

// has gives a rider an order that they have accepted.
func (f *fixture) has(t *testing.T, rider, order uuid.UUID) {
	t.Helper()
	f.exec(t, `UPDATE orders SET rider_id = $1 WHERE id = $2`, rider, order)
	f.exec(t, `UPDATE riders SET load = load + 1 WHERE id = $1`, rider)
	f.exec(t, `INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at, responded_at)
		VALUES ($1, $2, 'ACCEPTED', 1, clock_timestamp(), clock_timestamp())`, order, rider)
	f.exec(t, `DELETE FROM dispatch_jobs WHERE order_id = $1`, order)
}

// pairedWith returns batched_with of the order's pending offer, or uuid.Nil.
func (f *fixture) pairedWith(t *testing.T, order uuid.UUID) uuid.UUID {
	t.Helper()
	return scan[uuid.UUID](t, f, `SELECT COALESCE(batched_with, $2) FROM offers WHERE order_id = $1 AND status = 'PENDING'`, order, uuid.Nil)
}

// Somebody stands 100 m from the restaurant. The courier is a bit further away, and
// has accepted an order there whose customer lives 2000 m north.
func TestBatching(t *testing.T) {
	t.Parallel()
	type scene struct {
		*fixture
		kitchen, courier, first uuid.UUID
	}
	tests := map[string]struct {
		off     bool
		courier float64 // metres from the restaurant, 595 when 0
		drop    float64 // of the second order, 2000 when 0
		change  func(*testing.T, *scene)
		want    bool
	}{
		"the pair goes to one rider":          {want: true},
		"drops 1450 m apart":                  {drop: 3450, want: true},
		"drops 1550 m apart":                  {drop: 3550},
		"490 m further away than the nearest": {courier: 590, want: true},
		"510 m further away than the nearest": {courier: 612},
		"batching is off":                     {off: true},
		"the first order is already picked up": {change: func(t *testing.T, s *scene) {
			s.exec(t, `UPDATE orders SET status = 'PICKED_UP' WHERE id = $1`, s.first)
		}},
		"the first order is from another restaurant": {change: func(t *testing.T, s *scene) {
			s.exec(t, `UPDATE orders SET restaurant_id = $1 WHERE id = $2`, s.restaurant(t), s.first)
		}},
		"the rider is full":    {change: func(t *testing.T, s *scene) { s.exec(t, `UPDATE riders SET load = capacity WHERE id = $1`, s.courier) }},
		"the rider is offline": {change: func(t *testing.T, s *scene) { s.forget(t, s.courier) }},
		"the rider has another rank: only seeded": {change: func(t *testing.T, s *scene) {
			s.forget(t, s.courier)
			s.seed(t, s.courier, north(300))
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, Config{Batching: !tt.off})
			s := &scene{fixture: f, kitchen: f.restaurant(t)}
			nearest := f.riderAt(t, 100)
			courier, drop := tt.courier, tt.drop
			if courier == 0 {
				courier = 595
			}
			if drop == 0 {
				drop = 2000
			}
			s.courier = f.riderAt(t, courier)
			s.first = f.readyFrom(t, s.kitchen, 2000)
			f.has(t, s.courier, s.first)
			if tt.change != nil {
				tt.change(t, s)
			}
			second := f.readyFrom(t, s.kitchen, drop)
			f.runOnce(t)
			wantRider, wantMate := nearest, uuid.Nil
			if tt.want {
				wantRider, wantMate = s.courier, s.first
			}
			if got := f.offeredTo(t, second); got != wantRider {
				t.Errorf("the wrong rider was asked: %v", got)
			}
			if got := f.pairedWith(t, second); got != wantMate {
				t.Errorf("batched with %v, want %v", got, wantMate)
			}
		})
	}
}

// forget makes a rider look as if they had never pinged.
func (f *fixture) forget(t *testing.T, rider uuid.UUID) {
	t.Helper()
	if err := f.rdb.ZRem(t.Context(), f.prefix+"geo:riders", rider.String()).Err(); err != nil {
		t.Fatal(err)
	}
	if err := f.rdb.ZRem(t.Context(), f.prefix+"riders:seen", rider.String()).Err(); err != nil {
		t.Fatal(err)
	}
}

// The nearest rider may be the courier too. Then nothing changes but the note.
func TestNearestRiderIsTheCourier(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Batching: true})
	restaurant, courier := f.restaurant(t), f.riderAt(t, 100)
	f.riderAt(t, 200)
	first := f.readyFrom(t, restaurant, 2000)
	f.has(t, courier, first)
	second := f.readyFrom(t, restaurant, 1000)
	f.runOnce(t)
	if f.offeredTo(t, second) != courier || f.pairedWith(t, second) != first {
		t.Error("the pair was not made")
	}
}

// A courier who declined the second order gets it only when nobody else is left.
func TestCourierWhoRefusedIsNotPreferred(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Batching: true, ReofferAfter: time.Millisecond})
	restaurant, courier, other := f.restaurant(t), f.riderAt(t, 100), f.riderAt(t, 400)
	f.has(t, courier, f.readyFrom(t, restaurant, 2000))
	second := f.readyFrom(t, restaurant, 2000)
	f.exec(t, `INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at, responded_at)
		VALUES ($1, $2, 'DECLINED', 1, clock_timestamp(), clock_timestamp())`, second, courier)
	time.Sleep(5 * time.Millisecond)
	f.runOnce(t)
	if f.offeredTo(t, second) != other {
		t.Error("the rider who declined was asked again first")
	}
}

// The search looks at 50 riders first, and the courier is the 61st.
func TestCourierBehindACrowd(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Batching: true})
	restaurant := f.restaurant(t)
	for i := range 60 {
		f.riderAt(t, float64(100+i))
	}
	courier := f.riderAt(t, 500)
	first := f.readyFrom(t, restaurant, 2000)
	f.has(t, courier, first)
	second := f.readyFrom(t, restaurant, 2000)
	f.runOnce(t)
	if f.offeredTo(t, second) != courier || f.pairedWith(t, second) != first {
		t.Error("the courier was not found")
	}
}

// Batching must not reach further than the search: 8 km without a surge.
func TestCourierOutsideTheRadius(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Batching: true})
	restaurant, nearest, courier := f.restaurant(t), f.riderAt(t, 7800), f.riderAt(t, 8200)
	f.has(t, courier, f.readyFrom(t, restaurant, 2000))
	second := f.readyFrom(t, restaurant, 2000)
	f.runOnce(t)
	if f.offeredTo(t, second) != nearest {
		t.Error("a rider outside the largest radius was asked")
	}
}

// The first order leaves the restaurant between the search and the offer.
func TestFirstOrderIsPickedUpDuringTheSearch(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Batching: true})
	restaurant, courier := f.restaurant(t), f.riderAt(t, 100)
	first := f.readyFrom(t, restaurant, 2000)
	f.has(t, courier, first)
	second := f.readyFrom(t, restaurant, 2000)
	found, err := f.candidates(t.Context(), second, kitchen)
	if err != nil || len(found) != 1 || found[0].batchedWith == nil {
		t.Fatalf("found %+v, %v", found, err)
	}
	f.exec(t, `UPDATE orders SET status = 'PICKED_UP' WHERE id = $1`, first)
	if full, err := f.offer(t.Context(), second, found[0]); full || err != nil {
		t.Fatalf("offer: %t, %v", full, err)
	}
	if got := f.pairedWith(t, second); got != uuid.Nil {
		t.Errorf("batched with %v, which has left", got)
	}
}
