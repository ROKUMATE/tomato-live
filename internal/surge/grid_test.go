package surge

import (
	"math"
	"testing"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

func TestCellsAreAboutAKilometreEverywhere(t *testing.T) {
	t.Parallel()
	for _, p := range []geo.Point{
		{Lat: 0, Lng: 0}, {Lat: 12.9716, Lng: 77.5946}, {Lat: -33.9, Lng: 18.4}, {Lat: 64.1, Lng: -21.9},
		{Lat: 12.97, Lng: 180}, {Lat: 12.97, Lng: -180},
	} {
		c := cellAt(p)
		if d := p.DistanceTo(c.centre()); d > 750 {
			t.Errorf("%v is %.0f m from the centre of its cell", p, d)
		}
		if cellAt(c.centre()) != c {
			t.Errorf("%v: the centre of a cell is in another cell", p)
		}
		seen := map[cell]bool{}
		for i, next := range c.around() {
			seen[next] = true
			d := c.centre().DistanceTo(next.centre())
			// Rows are shifted against each other by up to half a cell.
			if i == 4 && next != c || i != 4 && (d < 900 || d > 1850) {
				t.Errorf("%v: neighbour %d is %.0f m away", p, i, d)
			}
		}
		if len(seen) != 9 {
			t.Errorf("%v has %d different cells around it", p, len(seen))
		}
	}
}

// What is 900 m away in any direction is always counted, wherever in its cell a
// place is.
func TestNeighboursCoverTheSurroundings(t *testing.T) {
	t.Parallel()
	for i := range 40 {
		p := geo.Point{Lat: 12.97 + float64(i)*0.00071, Lng: 179.99 + float64(i)*0.0005}
		if p.Lng > 180 {
			p.Lng -= 360
		}
		around := map[cell]bool{}
		for _, c := range cellAt(p).around() {
			around[c] = true
		}
		for angle := 0.0; angle < 2*math.Pi; angle += math.Pi / 8 {
			q := geo.Point{
				Lat: p.Lat + 900*math.Cos(angle)/111_320,
				Lng: p.Lng + 900*math.Sin(angle)/(111_320*math.Cos(p.Lat*math.Pi/180)),
			}
			if q.Lng > 180 {
				q.Lng -= 360
			} else if q.Lng < -180 {
				q.Lng += 360
			}
			if !around[cellAt(q)] {
				t.Fatalf("%v is not in the cells around %v", q, p)
			}
		}
	}
}

func TestAtThePoles(t *testing.T) {
	t.Parallel()
	for _, lat := range []float64{90, -90} {
		if c := cellAt(geo.Point{Lat: lat}); c.col < 0 || c.around()[4] != c {
			t.Errorf("cell %v", c)
		}
	}
}

func TestWhenItSurges(t *testing.T) {
	t.Parallel()
	here := cell{100, 100}
	for _, tt := range []struct {
		demand, supply int
		ratio          float64
		want           bool
	}{
		{1, 0, 1, false}, {4, 0, 4, false}, {5, 0, 5, true}, {5, 3, 5.0 / 3, true},
		{6, 4, 1.5, false}, {10, 2, 5, true}, {0, 0, 0, false}, {0, 9, 0, false},
	} {
		// Half of it is in a neighbouring cell.
		cells := counts{here: {Demand: tt.demand}, here.around()[0]: {Supply: tt.supply}}
		if r := cells.around(here); r.Ratio != tt.ratio || r.Surging != tt.want || r.Demand != tt.demand || r.Supply != tt.supply {
			t.Errorf("%d orders, %d slots: got %+v", tt.demand, tt.supply, r)
		}
	}
}
