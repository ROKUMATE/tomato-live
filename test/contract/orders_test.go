//go:build contract

package contract

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// webhookSecret is the one the brief tells every deployment to use.
var webhookSecret = envOr("WEBHOOK_SECRET", "whsec_aiopen_r2_test")

type account struct {
	ID       string `json:"id"`
	Token    string `json:"token"`
	Capacity int    `json:"capacity"`
}

type point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// north returns the point that many metres north of p.
func (p point) north(metres float64) point { return point{p.Lat + metres/111_320, p.Lng} }

type city struct {
	near point // the restaurants are within 1 km of it

	Riders      []account `json:"riders"`
	Restaurants []account `json:"restaurants"`
	Customers   []account `json:"customers"`
}

type order struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Total  json.Number `json:"total"`
}

var made atomic.Int64

// unique is never the same twice. The clock alone is not enough: on macOS it moves in
// microseconds, and two parallel tests once sent one event id for two orders.
func unique(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), made.Add(1))
}

// newCity creates accounts somewhere on earth. Every city gets a place of its own,
// or the riders of one test would be offered the orders that another left behind.
func newCity(t *testing.T, riders, restaurants, customers int) city {
	t.Helper()
	near := point{rand.Float64()*120 - 60, rand.Float64()*358 - 179} //nolint:gosec // any place will do
	res := call(t, "POST", "/api/eval/actors", "", map[string]any{
		"riders": riders, "restaurants": restaurants, "customers": customers,
		"near": near, "rider_capacity": 2,
	})
	if res.status == http.StatusNotFound {
		t.Fatal("POST /api/eval/actors is a 404: is EVAL_MODE on?")
	}
	c := parse[city](t, res, http.StatusCreated)
	c.near = near
	return c
}

func parse[T any](t *testing.T, res response, status int) T {
	t.Helper()
	res.wantStatus(t, status)
	var v T
	if err := json.Unmarshal(res.body, &v); err != nil {
		t.Fatalf("%v: %s", err, res.body)
	}
	return v
}

func (c city) orderBody(quantity int) map[string]any {
	return map[string]any{
		"restaurant_id": c.Restaurants[0].ID,
		"items":         []map[string]any{{"name": "Masala Dosa", "quantity": quantity, "price": 120.5}},
		"dropoff":       c.near.north(1500),
	}
}

func (c city) place(t *testing.T, customer int) order {
	t.Helper()
	return parse[order](t, call(t, "POST", "/api/orders", c.Customers[customer].Token, c.orderBody(2),
		"Idempotency-Key", unique("key")), http.StatusCreated)
}

func (c city) placePaid(t *testing.T) order {
	t.Helper()
	o := c.place(t, 0)
	sendEvent(t, unique("evt"), o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
	return o
}

func setStatus(t *testing.T, id, status, token string) response {
	t.Helper()
	return call(t, "POST", "/api/orders/"+id+"/status", token, map[string]string{"status": status})
}

func (c city) wantOrder(t *testing.T, id, status string) {
	t.Helper()
	if got := parse[order](t, call(t, "GET", "/api/orders/"+id, c.Customers[0].Token, nil), http.StatusOK); got.Status != status {
		t.Errorf("the order is %s, want %s", got.Status, status)
	}
}

func sign(secret string, at time.Time, body string) string {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(h, "%d.%s", at.Unix(), body)
	return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(h.Sum(nil)))
}

func eventBody(id, orderID, amount string) string {
	return fmt.Sprintf(`{"id":%q,"type":"payment.succeeded","data":{"order_id":%q,"amount":%s}}`, id, orderID, amount)
}

func sendEvent(t *testing.T, id, orderID, amount string) response {
	t.Helper()
	body := eventBody(id, orderID, amount)
	return call(t, "POST", "/api/payments/webhook", "", body, "X-Signature", sign(webhookSecret, time.Now(), body))
}

func evalActors(t *testing.T) {
	t.Run("shape", evalActorsShape)
	c := newCity(t, 3, 2, 4)
	if len(c.Riders) != 3 || len(c.Restaurants) != 2 || len(c.Customers) != 4 {
		t.Fatalf("got %d riders, %d restaurants, %d customers", len(c.Riders), len(c.Restaurants), len(c.Customers))
	}
	for _, r := range c.Riders {
		if r.Capacity != 2 {
			t.Errorf("rider capacity is %d, want 2", r.Capacity)
		}
	}
	for _, list := range [][]account{c.Riders, c.Restaurants, c.Customers} {
		for _, a := range list {
			if a.ID == "" {
				t.Error("an actor has no id")
			}
			call(t, "GET", "/api/orders", a.Token, nil).wantStatus(t, http.StatusOK)
		}
	}
}

// The brief doesn't say how numbers and paths are written, so a client may send
// either. The whole way to ACCEPTED, with everything in the less usual form.
func twoWays(t *testing.T) {
	c := parse[city](t, call(t, "POST", "/api/eval/actors/", "",
		`{"riders":"1","restaurants":"1","customers":"1","near":{"lat":"12.9716","lng":"77.5946"},"rider_capacity":"2"}`), http.StatusCreated)
	if len(c.Riders) != 1 || len(c.Restaurants) != 1 || len(c.Customers) != 1 {
		t.Fatalf("got %d riders, %d restaurants, %d customers", len(c.Riders), len(c.Restaurants), len(c.Customers))
	}
	call(t, "POST", "/api/riders/"+c.Riders[0].ID+"/location/", c.Riders[0].Token, `{"lat":"12.9716","lon":"77.5946"}`).wantStatus(t, http.StatusOK)
	o := parse[order](t, call(t, "POST", "/api/orders/", c.Customers[0].Token, map[string]any{
		"restaurantId": c.Restaurants[0].ID,
		"items":        []map[string]any{{"name": "Masala Dosa", "qty": "2", "unitPrice": "120.50"}},
		"destination":  map[string]string{"lat": "12.98", "lng": "77.6"},
	}, "Idempotency-Key", unique("key")), http.StatusCreated)
	if o.Total.String() != "241" {
		t.Errorf("the total is %s, want 241", o.Total)
	}
	sendEvent(t, unique("evt"), o.ID, `"24100"`).wantError(t, http.StatusUnprocessableEntity) // paise are never guessed
	sendEvent(t, unique("evt"), o.ID, `"241.00"`).wantStatus(t, http.StatusOK)
	c.wantOrder(t, o.ID, "ACCEPTED")
}

// PICKED_UP and DELIVERED need an assigned rider, so M4_dispatch tests them.
func orderStateMachine(t *testing.T) {
	c := newCity(t, 1, 1, 2)
	restaurant, customer := c.Restaurants[0].Token, c.Customers[0].Token

	t.Run("idempotent_create", func(t *testing.T) {
		key := unique("key")
		create := func(token string, quantity int) response {
			return call(t, "POST", "/api/orders", token, c.orderBody(quantity), "Idempotency-Key", key)
		}
		first := parse[order](t, create(customer, 2), http.StatusCreated)
		if first.ID == "" || first.Status != "PLACED" || first.Total != "241" {
			t.Errorf("unexpected order: %+v", first)
		}
		if again := parse[order](t, create(customer, 2), http.StatusCreated); again.ID != first.ID {
			t.Error("the same key made a second order")
		}
		create(customer, 3).wantError(t, http.StatusUnprocessableEntity)
		if other := parse[order](t, create(c.Customers[1].Token, 2), http.StatusCreated); other.ID == first.ID {
			t.Error("two customers share an order")
		}
		call(t, "POST", "/api/orders", customer, c.orderBody(1)).wantError(t, http.StatusBadRequest)
	})
	t.Run("legal_path_to_ready", func(t *testing.T) {
		o := c.place(t, 0)
		setStatus(t, o.ID, "ACCEPTED", restaurant).wantError(t, http.StatusConflict) // not paid
		sendEvent(t, unique("evt"), o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
		c.wantOrder(t, o.ID, "ACCEPTED")
		setStatus(t, o.ID, "ACCEPTED", restaurant).wantStatus(t, http.StatusOK) // already is
		setStatus(t, o.ID, "READY", restaurant).wantStatus(t, http.StatusOK)
		c.wantOrder(t, o.ID, "READY")
	})
	t.Run("illegal_transitions", func(t *testing.T) {
		o := c.placePaid(t)
		for _, status := range []string{"PLACED", "PICKED_UP", "DELIVERED"} {
			setStatus(t, o.ID, status, restaurant).wantError(t, http.StatusConflict)
		}
		setStatus(t, o.ID, "READY", restaurant).wantStatus(t, http.StatusOK)
		setStatus(t, o.ID, "READY", restaurant).wantError(t, http.StatusConflict)
		setStatus(t, o.ID, "nonsense", restaurant).wantError(t, http.StatusBadRequest)
		c.wantOrder(t, o.ID, "READY")
	})
	t.Run("who_may_move_it", func(t *testing.T) {
		o := c.placePaid(t)
		setStatus(t, o.ID, "READY", customer).wantError(t, http.StatusForbidden)
		setStatus(t, o.ID, "CANCELLED", c.Customers[1].Token).wantError(t, http.StatusForbidden)
		setStatus(t, o.ID, "READY", c.Riders[0].Token).wantError(t, http.StatusForbidden)
	})
	t.Run("cancellation", func(t *testing.T) {
		o := c.placePaid(t)
		setStatus(t, o.ID, "CANCELLED", customer).wantStatus(t, http.StatusOK)
		setStatus(t, o.ID, "READY", restaurant).wantError(t, http.StatusConflict)
		c.wantOrder(t, o.ID, "CANCELLED")

		o = c.placePaid(t)
		setStatus(t, o.ID, "READY", restaurant).wantStatus(t, http.StatusOK)
		setStatus(t, o.ID, "CANCELLED", customer).wantError(t, http.StatusForbidden) // too late for them
		setStatus(t, o.ID, "CANCELLED", restaurant).wantStatus(t, http.StatusOK)
	})
	t.Run("unknown_order", func(t *testing.T) {
		call(t, "GET", "/api/orders/no-such-order", customer, nil).wantError(t, http.StatusNotFound)
	})
}

func payments(t *testing.T) {
	c := newCity(t, 0, 1, 1)

	t.Run("forged_and_stale_events_are_refused", func(t *testing.T) {
		o := c.place(t, 0)
		good := eventBody(unique("evt"), o.ID, o.Total.String())
		now := time.Now()
		for name, req := range map[string]struct{ body, signature string }{
			"wrong secret":    {good, sign("whsec_wrong", now, good)},
			"changed body":    {strings.Replace(good, o.Total.String(), "1", 1), sign(webhookSecret, now, good)},
			"10 minutes old":  {good, sign(webhookSecret, now.Add(-10*time.Minute), good)},
			"10 minutes away": {good, sign(webhookSecret, now.Add(10*time.Minute), good)},
			"no signature":    {good, ""},
		} {
			t.Run(name, func(t *testing.T) {
				call(t, "POST", "/api/payments/webhook", "", req.body, "X-Signature", req.signature).
					wantError(t, http.StatusUnauthorized)
			})
		}
		c.wantOrder(t, o.ID, "PLACED")
	})
	t.Run("a_payment_accepts_the_order_once", func(t *testing.T) {
		o, id := c.place(t, 0), unique("evt")
		sendEvent(t, id, o.ID, "1").wantError(t, http.StatusUnprocessableEntity)
		c.wantOrder(t, o.ID, "PLACED")
		for range 3 { // corrected, then replayed twice
			sendEvent(t, id, o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
			c.wantOrder(t, o.ID, "ACCEPTED")
		}
	})
	t.Run("a_replay_does_not_undo_later_changes", func(t *testing.T) {
		o, id := c.place(t, 0), unique("evt")
		sendEvent(t, id, o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
		setStatus(t, o.ID, "READY", c.Restaurants[0].Token).wantStatus(t, http.StatusOK)
		sendEvent(t, id, o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
		c.wantOrder(t, o.ID, "READY")
	})
	t.Run("an_event_without_a_type_is_refused", func(t *testing.T) {
		body := `{"id":"evt_1"}`
		call(t, "POST", "/api/payments/webhook", "", body, "X-Signature", sign(webhookSecret, time.Now(), body)).wantError(t, http.StatusBadRequest)
	})
	t.Run("unknown_order", func(t *testing.T) {
		sendEvent(t, unique("evt"), "00000000-0000-4000-8000-000000000000", "1").wantError(t, http.StatusNotFound)
	})
	t.Run("mock_provider", func(t *testing.T) {
		o := c.place(t, 0)
		pay := map[string]string{"order_id": o.ID}
		call(t, "POST", "/api/payments/mock/pay", c.Restaurants[0].Token, pay).wantError(t, http.StatusForbidden)
		call(t, "POST", "/api/payments/mock/pay", c.Customers[0].Token, pay).wantStatus(t, http.StatusOK)
		c.wantOrder(t, o.ID, "ACCEPTED")
	})
}
