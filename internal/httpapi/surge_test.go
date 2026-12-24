package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
)

type surgeCell struct {
	Lat, Lng, Ratio float64
	Demand, Supply  int
	Surging         bool
}

func TestSurgeRoute(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	rider, restaurant, customer := c.Riders[0], c.Restaurants[0], c.Customers[0]
	const path = "/api/ops/surge"
	assertError(t, a.do(t, "GET", path, "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
	for _, token := range []string{rider.Token, restaurant.Token, customer.Token} {
		assertError(t, a.do(t, "GET", path, "", token), http.StatusForbidden, "FORBIDDEN")
	}
	read := func() (cells []surgeCell) {
		t.Helper()
		if err := a.meter.Measure(t.Context()); err != nil {
			t.Fatal(err)
		}
		body := decode[struct {
			Enabled    bool
			MeasuredAt *string `json:"measured_at"`
			Cells      []surgeCell
		}](t, a.do(t, "GET", path, "", a.token(t, uuid.New(), auth.Admin)), http.StatusOK)
		if !body.Enabled || body.MeasuredAt == nil || body.Cells == nil {
			t.Errorf("got %+v", body)
		}
		return body.Cells
	}

	for range 5 {
		id := a.raceOrder(t, customer.ID, restaurant.ID)
		decode[order](t, a.setStatus(t, id, "READY", restaurant.Token), http.StatusOK)
	}
	// Only the cells within 2 km: the city's own rider is seeded somewhere around.
	a.pingFrom(t, rider)
	cells := read()
	if len(cells) == 0 || cells[0].Demand != 5 || cells[0].Supply == 0 || cells[0].Ratio == 0 {
		t.Fatalf("got %+v", cells)
	}
	if cells[0].Lat < 12.95 || cells[0].Lat > 12.99 || cells[0].Lng < 77.57 || cells[0].Lng > 77.61 {
		t.Errorf("the cell is at %v, %v", cells[0].Lat, cells[0].Lng)
	}

	a.dispatchOnce(t)
	offers := decode[struct {
		Offers []struct {
			Surge      *bool
			SurgeRatio *float64 `json:"surge_ratio"`
		}
	}](t, a.do(t, "GET", "/api/riders/"+rider.ID.String()+"/offers", "", rider.Token), http.StatusOK).Offers
	if len(offers) != 1 || offers[0].Surge == nil || *offers[0].Surge != cells[0].Surging ||
		offers[0].SurgeRatio == nil || *offers[0].SurgeRatio != cells[0].Ratio {
		t.Errorf("the offer says %+v, the route %+v", offers, cells[0])
	}
}

func TestSurgeRouteWhenOff(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{surgeOff: true})
	rec := a.do(t, "GET", "/api/ops/surge", "", a.token(t, uuid.New(), auth.Admin))
	if got, want := rec.Body.String(), `{"enabled":false,"measured_at":null,"cells":[]}`+"\n"; got != want {
		t.Errorf("got %s", got)
	}
}
