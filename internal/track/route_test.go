package track

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// Two batched orders of the restaurant at 0. The customer of the first one is at
// 1000 m, the other one's at 2000 m. At 5 m/s each kilometre takes 270s.
func TestETAOfAPair(t *testing.T) {
	t.Parallel()
	const km, stop2min = 270, 120
	start := time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)
	minute := func(n int) *time.Time { at := start.Add(time.Duration(n) * time.Minute); return &at }
	tests := []struct {
		name          string
		first, second *time.Time // when they were picked up
		at            float64    // metres north of the restaurant
		seen          int        // minute of the last ping
		wantFirst     int
		wantSecond    int
	}{
		{"on the way to the restaurant", nil, nil, -1000, 5, km + stop2min + km, km + stop2min + km + stop2min + km},
		{"the first is picked up", minute(5), nil, 0, 6, km, km + stop2min + km},
		{"the second is picked up first", nil, minute(5), 0, 6, km, km + stop2min + km},
		{"picked up, but the last ping is older", minute(5), nil, -1000, 4, 2 * km, 2*km + stop2min + km},
		{"both are picked up", minute(5), minute(6), 0, 7, km, km + stop2min + km},
		{"both are picked up, the second one first", minute(6), minute(5), 0, 7, km, km + stop2min + km},
		{"left without the second", minute(5), nil, 500, 8, km / 2, km/2 + stop2min + km + stop2min + 2*km},
		{"left without the first", nil, minute(5), 500, 8, 3*km/2 + stop2min + 2*km + stop2min + km, 3 * km / 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first, second := uuid.New(), uuid.New()
			route := []stop{
				{id: first, acceptedAt: minute(1), pickedUpAt: tt.first, order: eta.Order{Pickup: north(0), Drop: north(1000), PickedUp: tt.first != nil}},
				{id: second, acceptedAt: minute(2), pickedUpAt: tt.second, order: eta.Order{Pickup: north(0), Drop: north(2000), PickedUp: tt.second != nil}, batchedWith: &first},
			}
			// What ListRiderStops does: carried first, by when they were picked up.
			slices.SortStableFunc(route, func(a, b stop) int {
				switch {
				case a.pickedUpAt == nil && b.pickedUpAt == nil:
					return 0
				case a.pickedUpAt == nil:
					return 1
				case b.pickedUpAt == nil:
					return -1
				}
				return a.pickedUpAt.Compare(*b.pickedUpAt)
			})
			at := &riders.Position{At: north(tt.at), SeenAt: *minute(tt.seen), Speed: 5}
			for id, want := range map[uuid.UUID]int{first: tt.wantFirst, second: tt.wantSecond} {
				s := find(route, id)
				own := dbgen.Order{ID: id, Status: "READY", PickedUpAt: s.pickedUpAt, RiderID: new(uuid.UUID),
					PickupLat: s.order.Pickup.Lat, PickupLng: s.order.Pickup.Lng, DropLat: s.order.Drop.Lat, DropLng: s.order.Drop.Lng}
				if s.order.PickedUp {
					own.Status = "PICKED_UP"
				}
				got := *view(own, facts{route: route}, at, *minute(tt.seen)).ETASeconds
				if math.Abs(float64(got-want)) > 3 {
					t.Errorf("first=%t: got %ds, want %ds", id == first, got, want)
				}
			}
		})
	}
}

// The same over the database and the stream. The second order is picked up first.
func TestPairOnTheStream(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	f.ping(rider, north(0))
	accept := func(batchedWith *uuid.UUID) uuid.UUID {
		id := f.order("READY", &rider)
		scan[uuid.UUID](f, `INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at, responded_at)
			VALUES ($1, $2, 'ACCEPTED', 1, clock_timestamp(), clock_timestamp()) RETURNING id`, id, rider)
		f.change(id, "batched_with = $2", batchedWith)
		return id
	}
	eta := func(order uuid.UUID) float64 { return float64(*f.join(order).nextOf(eventSnapshot).ETASeconds) }
	near := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 5 {
			t.Errorf("%s: %vs, want about %vs", what, got, want)
		}
	}
	first := accept(nil)
	alone := eta(first)
	second := accept(&first)
	trip := alone - 120 // both customers of the fixture live at the same place
	near("first, before", eta(first), alone)
	near("second, before", eta(second), alone+120)

	f.change(second, "status = 'PICKED_UP', picked_up_at = clock_timestamp()")
	near("first, between", eta(first), trip)
	near("second, between", eta(second), trip+120)

	f.change(first, "status = 'PICKED_UP', picked_up_at = clock_timestamp()")
	near("first, after", eta(first), trip)
	near("second, after", eta(second), trip+120)

	f.change(first, "status = 'DELIVERED', delivered_at = clock_timestamp()")
	near("second, alone", eta(second), trip)
}

// The rider left with the first of three. The other two are one more stop, not two.
func TestLeftWithoutTwoOfThree(t *testing.T) {
	t.Parallel()
	left, seen := time.Now(), time.Now().Add(time.Minute)
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	order := func(m float64) eta.Order { return eta.Order{Pickup: north(0), Drop: north(m)} }
	carried := order(1000)
	carried.PickedUp = true
	route := []stop{{id: a, pickedUpAt: &left, order: carried}, {id: b, batchedWith: &a, order: order(2000)}, {id: c, batchedWith: &b, order: order(3000)}}
	at := &riders.Position{At: north(500), SeenAt: seen, Speed: 5}
	ahead, same := plan(route, dbgen.Order{ID: b, Status: "READY"}, at)
	if len(ahead) != 1 || same {
		t.Errorf("the second order comes after %+v, same stop: %t; want a way back for it", ahead, same)
	}
	ahead, same = plan(route, dbgen.Order{ID: c, Status: "READY"}, at)
	if len(ahead) != 2 || ahead[1].SameStop || !same {
		t.Errorf("the third order comes after %+v, same stop: %t; want it picked up with the second", ahead, same)
	}
}

func TestBatchOfThree(t *testing.T) {
	t.Parallel()
	gone, a, b, c := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	at := func(m float64) eta.Order { return eta.Order{Pickup: geo.Point{}, Drop: north(m)} }
	route := []stop{{id: a, batchedWith: &gone, order: at(1)}, {id: b, order: at(2)}, {id: c, batchedWith: &a, order: at(3)}}
	ahead, same := plan(route, dbgen.Order{ID: c, Status: "READY"}, nil)
	if len(ahead) != 1 || ahead[0].Drop != north(1) || !same {
		t.Errorf("the third order comes after %+v, same stop: %t", ahead, same)
	}
	if ahead, same = plan(route, dbgen.Order{ID: b, Status: "READY"}, nil); len(ahead) != 2 || same {
		t.Errorf("the order from elsewhere comes after %+v, same stop: %t", ahead, same)
	}
	if ahead, _ = plan(route, dbgen.Order{ID: uuid.New()}, nil); ahead != nil {
		t.Errorf("an order that is not on the route comes after %+v", ahead)
	}
}
