//go:build contract

package contract

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

// The brief's own numbers. These tests wait for them.
const (
	offerTTL     = 30 * time.Second
	offlineAfter = 60 * time.Second
	pingEvery    = 5 * time.Second
	soon         = 5 * time.Second // "within seconds"
)

type offer struct {
	OfferID string `json:"offer_id"`
	OrderID string `json:"order_id"`
}

func riderPath(r account, rest string) string { return "/api/riders/" + r.ID + rest }

func ping(t *testing.T, r account, at point) {
	t.Helper()
	call(t, "POST", riderPath(r, "/location"), r.Token, at).wantStatus(t, http.StatusOK)
}

// keepPinging pings now and every 5 seconds until the test ends.
func keepPinging(t *testing.T, r account, at point) {
	t.Helper()
	ping(t, r, at)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(pingEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if res, err := send(ctx, "POST", riderPath(r, "/location"), r.Token, at); ctx.Err() == nil && (err != nil || res.status != http.StatusOK) {
				t.Errorf("ping: %d, %v", res.status, err)
			}
		}
	})
	t.Cleanup(func() { cancel(); wg.Wait() })
}

func offersOf(t *testing.T, r account) []offer {
	t.Helper()
	return parse[struct{ Offers []offer }](t, call(t, "GET", riderPath(r, "/offers"), r.Token, nil), http.StatusOK).Offers
}

func waitForOffer(t *testing.T, r account, orderID string, atMost time.Duration) offer {
	t.Helper()
	for deadline := time.Now().Add(atMost); ; time.Sleep(100 * time.Millisecond) {
		for _, o := range offersOf(t, r) {
			if o.OrderID == orderID {
				return o
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the rider was not offered the order within %v", atMost)
		}
	}
}

func wantNoOffer(t *testing.T, r account, orderID string) {
	t.Helper()
	if slices.ContainsFunc(offersOf(t, r), func(o offer) bool { return o.OrderID == orderID }) {
		t.Error("a rider has an offer that belongs to another")
	}
}

func answer(t *testing.T, r account, o offer, answer string) response {
	t.Helper()
	return call(t, "POST", riderPath(r, "/offers/"+o.OfferID+"/"+answer), r.Token, nil)
}

func (c city) ready(t *testing.T) order {
	t.Helper()
	o := c.placePaid(t)
	setStatus(t, o.ID, "READY", c.Restaurants[0].Token).wantStatus(t, http.StatusOK)
	return o
}

func riderLocations(t *testing.T) {
	t.Parallel()
	t.Run("pings", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 2, 0, 1)
		rider := c.Riders[0]
		path := riderPath(rider, "/location")
		ping(t, rider, c.near)
		call(t, "POST", path, rider.Token, map[string]float64{"latitude": 1, "longitude": 1}).wantStatus(t, http.StatusOK)
		for _, body := range []string{``, `{}`, `{"lat":1}`, `{"lat":91,"lng":1}`, `{"lat":86,"lng":1}`, `{"lat":1,"lng":181}`, `{"lat":"x","lng":1}`} {
			call(t, "POST", path, rider.Token, body).wantError(t, http.StatusBadRequest)
		}
		call(t, "POST", path, "", c.near).wantError(t, http.StatusUnauthorized)
		call(t, "POST", path, c.Riders[1].Token, c.near).wantError(t, http.StatusForbidden)
		call(t, "POST", path, c.Customers[0].Token, c.near).wantError(t, http.StatusForbidden)
	})
	t.Run("the_nearest_rider_is_asked", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 3, 1, 1)
		// The restaurant is within 1 km of near, so this order holds wherever it is.
		ping(t, c.Riders[0], c.near.north(3900))
		ping(t, c.Riders[1], c.near)
		ping(t, c.Riders[2], c.near.north(2100))
		o := c.ready(t)
		waitForOffer(t, c.Riders[1], o.ID, soon)
		wantNoOffer(t, c.Riders[0], o.ID)
		wantNoOffer(t, c.Riders[2], o.ID)
	})
	t.Run("silent_for_60_seconds_is_offline", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 2, 1, 1)
		silent, active := c.Riders[0], c.Riders[1]
		ping(t, silent, c.near)
		last := time.Now()
		keepPinging(t, active, c.near.north(2100))

		time.Sleep(time.Until(last.Add(offlineAfter - 5*time.Second)))
		early := c.ready(t)
		o := waitForOffer(t, silent, early.ID, 4*time.Second) // still online
		answer(t, silent, o, "decline").wantStatus(t, http.StatusOK)

		time.Sleep(time.Until(last.Add(offlineAfter + time.Second)))
		late := c.ready(t)
		waitForOffer(t, active, late.ID, soon)
		wantNoOffer(t, silent, late.ID)

		ping(t, silent, c.near)
		waitForOffer(t, silent, c.ready(t).ID, soon) // and back
	})
}

func dispatching(t *testing.T) {
	t.Parallel()
	t.Run("accept_pick_up_and_deliver", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 2, 1, 1)
		rider, other := c.Riders[0], c.Riders[1]
		ping(t, rider, c.near)
		ping(t, other, c.near.north(2100))
		o := c.ready(t)
		got := waitForOffer(t, rider, o.ID, soon)

		setStatus(t, o.ID, "PICKED_UP", rider.Token).wantError(t, http.StatusForbidden) // not accepted yet
		answer(t, other, got, "accept").wantError(t, http.StatusNotFound)
		call(t, "POST", riderPath(rider, "/offers/"+got.OfferID+"/accept"), other.Token, nil).wantError(t, http.StatusForbidden)
		call(t, "POST", riderPath(rider, "/offers/"+got.OfferID+"/accept"), "", nil).wantError(t, http.StatusUnauthorized)
		first := answer(t, rider, got, "accept")
		first.wantStatus(t, http.StatusOK)
		if again := answer(t, rider, got, "accept"); again.status != http.StatusOK || string(again.body) != string(first.body) {
			t.Errorf("the same accept again: %d %s, want %s", again.status, again.body, first.body)
		}
		c.wantOrder(t, o.ID, "READY") // assigned is not a status

		setStatus(t, o.ID, "DELIVERED", rider.Token).wantError(t, http.StatusConflict) // not picked up yet
		setStatus(t, o.ID, "PICKED_UP", other.Token).wantError(t, http.StatusForbidden)
		setStatus(t, o.ID, "PICKED_UP", rider.Token).wantStatus(t, http.StatusOK)
		c.wantOrder(t, o.ID, "PICKED_UP")
		setStatus(t, o.ID, "CANCELLED", c.Restaurants[0].Token).wantError(t, http.StatusConflict) // too late
		setStatus(t, o.ID, "DELIVERED", rider.Token).wantStatus(t, http.StatusOK)
		c.wantOrder(t, o.ID, "DELIVERED")
		for _, status := range []string{"ACCEPTED", "READY", "PICKED_UP", "CANCELLED"} {
			setStatus(t, o.ID, status, rider.Token).wantError(t, http.StatusConflict)
		}
	})
	t.Run("next_rider_after_30_seconds", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 2, 1, 1)
		first, second := c.Riders[0], c.Riders[1]
		keepPinging(t, first, c.near)
		keepPinging(t, second, c.near.north(2100))
		o := c.ready(t)
		missed := waitForOffer(t, first, o.ID, soon)
		asked := time.Now()
		time.Sleep(offerTTL - 5*time.Second)
		if got := waitForOffer(t, first, o.ID, 0); got != missed {
			t.Errorf("the offer changed from %v to %v", missed, got)
		}
		wantNoOffer(t, second, o.ID)

		next := waitForOffer(t, second, o.ID, 5*time.Second+soon)
		if waited := time.Since(asked); waited < offerTTL-2*time.Second {
			t.Errorf("it moved on after %v, want 30s", waited)
		}
		answer(t, first, missed, "accept").wantError(t, http.StatusConflict)
		wantNoOffer(t, first, o.ID)
		answer(t, second, next, "accept").wantStatus(t, http.StatusOK)
		answer(t, first, missed, "accept").wantError(t, http.StatusConflict)
		setStatus(t, o.ID, "PICKED_UP", first.Token).wantError(t, http.StatusForbidden)
		setStatus(t, o.ID, "PICKED_UP", second.Token).wantStatus(t, http.StatusOK)
	})
	t.Run("decline_asks_the_next_rider_at_once", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 2, 1, 1)
		ping(t, c.Riders[0], c.near)
		ping(t, c.Riders[1], c.near.north(2100))
		o := c.ready(t)
		got := waitForOffer(t, c.Riders[0], o.ID, soon)
		answer(t, c.Riders[0], got, "decline").wantStatus(t, http.StatusOK)
		waitForOffer(t, c.Riders[1], o.ID, soon)
		answer(t, c.Riders[0], got, "accept").wantError(t, http.StatusConflict)
	})
	t.Run("never_more_than_the_capacity", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 1, 1, 1)
		rider := c.Riders[0]
		keepPinging(t, rider, c.near)
		first, second, third := c.ready(t), c.ready(t), c.ready(t)
		for _, o := range []order{first, second} { // the oldest go first
			answer(t, rider, waitForOffer(t, rider, o.ID, soon), "accept").wantStatus(t, http.StatusOK)
		}
		for range 15 {
			wantNoOffer(t, rider, third.ID)
			time.Sleep(200 * time.Millisecond)
		}
		setStatus(t, first.ID, "PICKED_UP", rider.Token).wantStatus(t, http.StatusOK)
		wantNoOffer(t, rider, third.ID) // still carrying two
		setStatus(t, first.ID, "DELIVERED", rider.Token).wantStatus(t, http.StatusOK)
		answer(t, rider, waitForOffer(t, rider, third.ID, soon), "accept").wantStatus(t, http.StatusOK)
	})
	t.Run("cancel_takes_the_offer_back", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 1, 1, 1)
		rider := c.Riders[0]
		ping(t, rider, c.near)
		for range 3 { // one more than the capacity, so every slot must come back
			o := c.ready(t)
			got := waitForOffer(t, rider, o.ID, soon)
			setStatus(t, o.ID, "CANCELLED", c.Restaurants[0].Token).wantStatus(t, http.StatusOK)
			wantNoOffer(t, rider, o.ID)
			answer(t, rider, got, "accept").wantError(t, http.StatusConflict)
		}
	})
	t.Run("an_order_waits_for_a_rider", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 0, 1, 1)
		o := c.ready(t)
		time.Sleep(5 * time.Second)
		// This rider comes from another city, and pings in this one.
		rider := newCity(t, 1, 0, 0).Riders[0]
		ping(t, rider, c.near)
		waitForOffer(t, rider, o.ID, soon)
	})
	t.Run("a_rush_of_60_orders_for_40_slots", rush)
}

// rush is a small version of the judges' simulator.
func rush(t *testing.T) {
	t.Parallel()
	const riders, orders = 20, 60
	c := newCity(t, riders, 1, 1)
	ids := make([]string, orders)
	for i := range ids {
		ids[i] = c.placePaid(t).ID
	}
	var mu sync.Mutex
	acceptedBy := map[string][]string{}
	delivered := 0

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	post := func(path, token string, body any) int {
		res, err := send(ctx, "POST", path, token, body)
		if err != nil && ctx.Err() == nil {
			t.Errorf("%s: %v", path, err)
		}
		return res.status
	}
	work := func(r account, at point) {
		carrying := map[string]bool{}
		for ctx.Err() == nil {
			if status := post(riderPath(r, "/location"), r.Token, at); status != http.StatusOK && ctx.Err() == nil {
				t.Errorf("ping: got %d", status)
			}
			res, err := send(ctx, "GET", riderPath(r, "/offers"), r.Token, nil)
			var body struct{ Offers []offer }
			if err != nil || json.Unmarshal(res.body, &body) != nil {
				if ctx.Err() == nil {
					t.Errorf("offers: %d, %v", res.status, err)
				}
				return
			}
			for _, o := range body.Offers {
				if post(riderPath(r, "/offers/"+o.OfferID+"/accept"), r.Token, nil) != http.StatusOK {
					continue
				}
				carrying[o.OrderID] = true
				mu.Lock()
				acceptedBy[o.OrderID] = append(acceptedBy[o.OrderID], r.ID)
				mu.Unlock()
			}
			if len(carrying) > r.Capacity {
				t.Errorf("a rider carries %d orders, with capacity %d", len(carrying), r.Capacity)
			}
			time.Sleep(300 * time.Millisecond)
			for id := range maps.Clone(carrying) {
				for _, status := range []string{"PICKED_UP", "DELIVERED"} {
					if got := post("/api/orders/"+id+"/status", r.Token, map[string]string{"status": status}); got != http.StatusOK && ctx.Err() == nil {
						t.Errorf("%s: got %d", status, got)
					}
				}
				delete(carrying, id)
				mu.Lock()
				if delivered++; delivered == orders {
					cancel()
				}
				mu.Unlock()
			}
		}
	}
	var wg sync.WaitGroup
	for i, r := range c.Riders {
		wg.Go(func() { work(r, c.near.north(float64(100*i))) })
	}
	for _, id := range ids {
		wg.Go(func() {
			if got := post("/api/orders/"+id+"/status", c.Restaurants[0].Token, map[string]string{"status": "READY"}); got != http.StatusOK {
				t.Errorf("READY: got %d", got)
			}
		})
	}
	wg.Wait()
	if delivered != orders {
		t.Errorf("%d of %d orders were delivered", delivered, orders)
	}
	for id, by := range acceptedBy {
		if len(by) != 1 {
			t.Errorf("order %s was accepted %d times: %v", id, len(by), by)
		}
	}
}

func riderOffers(t *testing.T) {
	t.Parallel()
	c := newCity(t, 1, 1, 1)
	rider := c.Riders[0]
	path := riderPath(rider, "/offers")
	// The brief fixes these names.
	var body map[string]json.RawMessage
	res := call(t, "GET", path, rider.Token, nil)
	if err := json.Unmarshal(res.body, &body); err != nil || res.status != http.StatusOK || string(body["offers"]) != "[]" {
		t.Errorf(`without offers: got %d %s, want {"offers":[]}`, res.status, res.body)
	}

	// Nobody has pinged: the judges' riders must get offers all the same.
	o := c.ready(t)
	got := waitForOffer(t, rider, o.ID, soon)
	if got.OfferID == "" || got.OfferID == o.ID {
		t.Errorf("the offer's id is %q", got.OfferID)
	}
	call(t, "GET", path, "", nil).wantError(t, http.StatusUnauthorized)
	call(t, "GET", path, c.Customers[0].Token, nil).wantError(t, http.StatusForbidden)
	answer(t, rider, got, "accept").wantStatus(t, http.StatusOK)
	wantNoOffer(t, rider, o.ID)
}
