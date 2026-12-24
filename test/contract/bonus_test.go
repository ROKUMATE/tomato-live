//go:build contract

package contract

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"
)

func (r response) number(t *testing.T, header string) int {
	t.Helper()
	n, err := strconv.Atoi(r.header.Get(header))
	if err != nil {
		t.Fatalf("%s is %q", header, r.header.Get(header))
	}
	return n
}

// The bonus features are on in every deployment. A server where one is off fails here.
func rateLimit(t *testing.T) {
	t.Run("a_flood_is_stopped_for_a_while", func(t *testing.T) {
		c := newCity(t, 2, 0, 0)
		path := riderPath(c.Riders[0], "/location")
		first := call(t, "POST", path, c.Riders[0].Token, c.near)
		first.wantStatus(t, http.StatusOK)
		limit := first.number(t, "RateLimit-Limit")
		first.number(t, "RateLimit-Remaining")
		first.number(t, "RateLimit-Reset")

		var mu sync.Mutex
		var refused *response
		var wg sync.WaitGroup
		for range 40 {
			wg.Go(func() {
				for range 5 * limit / 40 {
					mu.Lock()
					done := refused != nil
					mu.Unlock()
					if done {
						return
					}
					res, err := send(t.Context(), "POST", path, c.Riders[0].Token, c.near)
					if err != nil || res.status != http.StatusOK && res.status != http.StatusTooManyRequests {
						t.Errorf("ping: %d, %v", res.status, err)
						return
					}
					if res.status == http.StatusTooManyRequests {
						mu.Lock()
						refused = &res
						mu.Unlock()
					}
				}
			})
		}
		wg.Wait()
		if refused == nil {
			t.Fatalf("%d pings at once, and no 429", 5*limit)
		}
		refused.wantError(t, http.StatusTooManyRequests)
		wait := refused.number(t, "Retry-After")
		if wait < 1 || wait > 60 {
			t.Errorf("Retry-After is %d", wait)
		}
		ping(t, c.Riders[1], c.near) // the limit is per account
		time.Sleep(time.Duration(wait) * time.Second)
		ping(t, c.Riders[0], c.near)
	})
	// All tokens but these few stay for whoever tests from this address after us.
	t.Run("a_made_up_address_changes_nothing", func(t *testing.T) {
		const logins = 6
		answers := make([]response, logins)
		var wg sync.WaitGroup
		for i := range answers {
			wg.Go(func() {
				var err error
				answers[i], err = send(t.Context(), "POST", "/api/auth/login", "",
					map[string]string{"email": "nobody@contract.example.com", "password": "wrong-password"},
					"X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		least, limit := 1<<30, 0
		for _, a := range answers {
			least, limit = min(least, a.number(t, "RateLimit-Remaining")), a.number(t, "RateLimit-Limit")
		}
		if least > limit-logins+1 {
			t.Errorf("after %d logins there are %d of %d left, so a made-up address got a limit of its own", logins, least, limit)
		}
	})
	t.Run("the_payment_webhook_has_no_limit", func(t *testing.T) {
		res := call(t, "POST", "/api/payments/webhook", "", "{}")
		res.wantError(t, http.StatusUnauthorized)
		if got := res.header.Get("RateLimit-Limit"); got != "" {
			t.Errorf("RateLimit-Limit is %s", got)
		}
	})
}

type bonusOffer struct {
	offer
	DistanceM   int      `json:"distance_m"`
	BatchedWith *string  `json:"batched_with"`
	Surge       bool     `json:"surge"`
	SurgeRatio  *float64 `json:"surge_ratio"`
}

// details returns what a rider's offer for an order says, which has to be there.
func details(t *testing.T, r account, orderID string) bonusOffer {
	t.Helper()
	for _, o := range parse[struct{ Offers []bonusOffer }](t, call(t, "GET", riderPath(r, "/offers"), r.Token, nil), http.StatusOK).Offers {
		if o.OrderID == orderID {
			return o
		}
	}
	t.Fatal("the offer is gone")
	return bonusOffer{}
}

func (c city) readyFor(t *testing.T, dropoff point) order {
	t.Helper()
	body := c.orderBody(1)
	body["dropoff"] = dropoff
	o := parse[order](t, call(t, "POST", "/api/orders", c.Customers[0].Token, body, "Idempotency-Key", unique("key")), http.StatusCreated)
	sendEvent(t, unique("evt"), o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
	setStatus(t, o.ID, "READY", c.Restaurants[0].Token).wantStatus(t, http.StatusOK)
	return o
}

// batching has two riders in reach. The courier has an order of the restaurant and is
// further away than the nearest rider, by less than 500 m.
func batching(t *testing.T) {
	t.Parallel()
	c := newCity(t, 2, 1, 1)
	courier, nearest := c.Riders[0], c.Riders[1]
	type full struct {
		Pickup      point
		BatchedWith *string `json:"batched_with"`
		ETASeconds  *int    `json:"eta_seconds"`
	}
	look := func(id string) full {
		return parse[full](t, call(t, "GET", "/api/orders/"+id, c.Customers[0].Token, nil), http.StatusOK)
	}
	customer := c.near.north(3000)
	ping(t, courier, c.near)
	first := c.readyFor(t, customer)
	kitchen := look(first.ID).Pickup
	answer(t, courier, waitForOffer(t, courier, first.ID, soon), "accept").wantStatus(t, http.StatusOK)
	keepPinging(t, courier, kitchen.north(400))
	keepPinging(t, nearest, kitchen.north(100))

	far := c.readyFor(t, customer.north(2000)) // more than 1.5 km from the first
	got := waitForOffer(t, nearest, far.ID, soon)
	if mate := details(t, nearest, far.ID).BatchedWith; mate != nil {
		t.Errorf("batched with %s, whose customer is 2 km away", *mate)
	}
	answer(t, nearest, got, "decline").wantStatus(t, http.StatusOK)
	setStatus(t, far.ID, "CANCELLED", c.Restaurants[0].Token).wantStatus(t, http.StatusOK)

	second := c.readyFor(t, customer.north(300))
	got = waitForOffer(t, courier, second.ID, soon)
	if mate := details(t, courier, second.ID).BatchedWith; mate == nil || *mate != first.ID {
		t.Fatalf("the offer is batched with %v, want %s", mate, first.ID)
	}
	answer(t, courier, got, "accept").wantStatus(t, http.StatusOK)
	if mate := look(second.ID).BatchedWith; mate == nil || *mate != first.ID {
		t.Errorf("the order is batched with %v, want %s", mate, first.ID)
	}

	// One trip: 300 m and a handoff between the two. Going back would be 6 km.
	pair := func(when string) {
		t.Helper()
		a, b := look(first.ID).ETASeconds, look(second.ID).ETASeconds
		if a == nil || b == nil || *b <= *a || *b-*a > 300 {
			t.Errorf("%s the ETAs are %v and %v", when, a, b)
		}
	}
	pair("before the pickups")
	setStatus(t, second.ID, "PICKED_UP", courier.Token).wantStatus(t, http.StatusOK)
	pair("between the pickups")
	setStatus(t, first.ID, "PICKED_UP", courier.Token).wantStatus(t, http.StatusOK)
	pair("after the pickups")
	for _, id := range []string{first.ID, second.ID} {
		setStatus(t, id, "DELIVERED", courier.Token).wantStatus(t, http.StatusOK)
	}
}

func surge(t *testing.T) {
	t.Parallel()
	c := newCity(t, 2, 1, 1)
	far, arriving := c.Riders[0], c.Riders[1]
	for _, token := range []string{far.Token, c.Restaurants[0].Token, c.Customers[0].Token} {
		call(t, "GET", "/api/ops/surge", token, nil).wantError(t, http.StatusForbidden)
	}
	call(t, "GET", "/api/ops/surge", "", nil).wantError(t, http.StatusUnauthorized)

	// A new rider counts as being near, so send both away before the first order.
	ping(t, arriving, c.near.north(200_000))
	keepPinging(t, far, c.near.north(10_000)) // 9 to 11 km from the restaurant
	orders := []order{c.readyFor(t, c.near)}
	time.Sleep(5 * time.Second) // the server measures every 2s
	wantNoOffer(t, far, orders[0].ID)

	for range 9 {
		orders = append(orders, c.readyFor(t, c.near))
	}
	var got *bonusOffer
	for deadline := time.Now().Add(20 * time.Second); got == nil && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if open := offersOf(t, far); len(open) > 0 {
			o := details(t, far, open[0].OrderID)
			got = &o
		}
	}
	if got == nil {
		t.Fatal("10 orders and no rider nearby, but the one 10 km away was not asked")
	}
	if !got.Surge || got.SurgeRatio == nil || *got.SurgeRatio < 5 || got.DistanceM <= 8000 {
		t.Errorf("the offer is %+v", *got)
	}
	for _, o := range orders { // or they wait for a rider for ever
		setStatus(t, o.ID, "CANCELLED", c.Restaurants[0].Token).wantStatus(t, http.StatusOK)
	}
}
