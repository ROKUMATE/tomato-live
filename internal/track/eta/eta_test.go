package eta

import (
	"testing"
	"time"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

func north(metres float64) geo.Point { return geo.Point{Lat: 12.97 + metres/111_195, Lng: 77.59} }

// The restaurant is at 0 and the customer 1000 m north of it. At 5 m/s, 1000 m
// take 1000 × 1.35 ÷ 5 = 270s. With the default 5.5 m/s they take 245s.
func TestEstimate(t *testing.T) {
	t.Parallel()
	at := func(metres, speed float64) *Rider { return &Rider{At: north(metres), Speed: speed} }
	waiting := Order{Pickup: north(0), Drop: north(1000)}
	cooking := Order{Pickup: north(0), Drop: north(1000), PrepLeft: 15 * time.Minute}
	carried := Order{Pickup: north(0), Drop: north(1000), PickedUp: true}
	tests := []struct {
		name  string
		rider *Rider
		ahead []Order
		own   Order
		want  int // seconds
	}{
		{"no rider yet: 2 km approach, handoff, trip", nil, nil, waiting, 491 + 120 + 245},
		{"no rider yet, and the food takes longer", nil, nil, cooking, 900 + 120 + 245},
		{"food not ready: the rider waits for it", at(-1000, 5), nil, cooking, 900 + 120 + 270},
		{"food ready before the rider is there", at(-1000, 5), nil, Order{Pickup: north(0), Drop: north(1000), PrepLeft: time.Minute}, 270 + 120 + 270},
		{"before pickup", at(-1000, 5), nil, waiting, 270 + 120 + 270},
		{"at the restaurant", at(0, 5), nil, waiting, 120 + 270},
		{"after pickup", at(500, 5), nil, carried, 135},
		{"at the door", at(1000, 5), nil, carried, 0},
		{"standing still counts as 3 m/s", at(0, 0), nil, carried, 450},
		{"faster than a scooter counts as 10 m/s", at(0, 25), nil, carried, 135},
		{"assigned, but nobody knows where they are", nil, nil, waiting, 491 + 120 + 245},
		{"picked up, but nobody knows where they are", nil, nil, carried, 245},
		// 1000 m to the other customer, 2 min at their door, 2000 m back to the
		// restaurant, 2 min there, 1000 m to ours.
		{"two orders: the one on board first", at(1000, 5),
			[]Order{{Pickup: north(0), Drop: north(2000), PickedUp: true}}, waiting, 270 + 120 + 540 + 120 + 270},
		// 0 m to the other restaurant, 2 min, 1000 m to that customer, 2 min, 1000 m
		// back, 2 min, 1000 m to ours.
		{"two orders: the one accepted first", at(0, 5),
			[]Order{waiting}, waiting, 120 + 270 + 120 + 270 + 120 + 270},
		{"two orders on board", at(0, 5),
			[]Order{{Pickup: north(0), Drop: north(500), PickedUp: true}}, carried, 135 + 120 + 135},
		{"two orders, and nobody knows where the rider is", nil,
			[]Order{carried}, Order{Pickup: north(0), Drop: north(1000), PickedUp: true}, 245 + 120},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Estimate(tt.rider, tt.ahead, tt.own)
			if off := got - time.Duration(tt.want)*time.Second; off.Abs() > 1500*time.Millisecond {
				t.Errorf("got %v, want %ds", got, tt.want)
			}
		})
	}
}
