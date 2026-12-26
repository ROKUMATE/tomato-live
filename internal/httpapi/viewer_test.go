package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
)

func (a *api) viewer(t *testing.T) string {
	t.Helper()
	return decode[struct{ Token string }](t, a.do(t, "POST", "/api/eval/viewer", "", ""), http.StatusCreated).Token
}

func TestViewerToken(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	got := decode[map[string]any](t, a.do(t, "POST", "/api/eval/viewer", "", ""), http.StatusCreated)
	raw, _ := got["token"].(string)
	if p, err := a.tokens.Verify(raw); err != nil || p.Role != auth.Viewer || p.ID == uuid.Nil {
		t.Errorf("the token is for %+v, %v", p, err)
	}
	expires, err := time.Parse(time.RFC3339, got["expires_at"].(string))
	if len(got) != 3 || got["token_type"] != "Bearer" || err != nil || time.Until(expires) <= 0 {
		t.Errorf("got %v", got)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM users`); n != 0 {
		t.Errorf("a viewer made %d accounts", n)
	}
	// Nobody can register as one.
	body := strings.Replace(registerCustomer, `"customer"`, `"viewer"`, 1)
	assertFields(t, assertError(t, a.do(t, "POST", "/api/auth/register", body, ""), http.StatusBadRequest, "VALIDATION_FAILED"), "role")
}

// Every route is tried, so one that is added later is closed to viewers too.
func TestViewerMayOnlyRead(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	token := a.viewer(t)
	open := []string{"GET /api/orders", "GET /api/ops/delays", "GET /api/ops/riders", "GET /api/ops/surge"}
	noToken := []string{
		"GET /healthz", "GET /readyz", "POST /api/auth/register", "POST /api/auth/login",
		"POST /api/payments/webhook", "POST /api/eval/actors", "POST /api/eval/viewer",
	}
	for _, route := range routes(t, a.router) {
		if slices.Contains(noToken, route) {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = strings.NewReplacer("{id}", uuid.NewString(), "{offerId}", uuid.NewString()).Replace(path)
		for _, path := range []string{path, path + "/"} {
			rec := a.do(t, method, path, `{}`, token)
			if slices.Contains(open, route) {
				if rec.Code != http.StatusOK {
					t.Errorf("%s: got %d: %s", route, rec.Code, rec.Body)
				}
				continue
			}
			assertError(t, rec, http.StatusForbidden, "FORBIDDEN")
		}
	}
	for _, route := range open {
		if !slices.Contains(routes(t, a.router), route) {
			t.Errorf("%s does not exist", route)
		}
	}
	rec := a.do(t, "GET", "/api/orders/"+uuid.NewString()+"/track?access_token="+token, "", "")
	assertError(t, rec, http.StatusForbidden, "FORBIDDEN")
}

func TestNoViewerOutsideEvalMode(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{evalOff: true})
	assertError(t, a.do(t, "POST", "/api/eval/viewer", "", ""), http.StatusNotFound, "NOT_FOUND")
	// A token from before EVAL_MODE was turned off.
	old := a.token(t, uuid.New(), auth.Viewer)
	for _, path := range []string{"/api/orders", "/api/ops/delays", "/api/ops/riders", "/api/ops/surge", "/api/orders/" + uuid.NewString()} {
		assertError(t, a.do(t, "GET", path, "", old), http.StatusUnauthorized, "INVALID_TOKEN")
	}
	assertError(t, a.do(t, "GET", "/api/orders/"+uuid.NewString()+"/track?access_token="+old, "", ""), http.StatusUnauthorized, "INVALID_TOKEN")
}

// A viewer sees an order only when nobody in it is a registered person.
func TestViewerNeverSeesRegisteredPeople(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 2, 1, 1)
	customer := a.registerActor(t, registerCustomer)
	kitchen := a.registerActor(t, registerRestaurant)
	courier := a.registerActor(t, registerRider)
	viewer, admin := a.viewer(t), a.token(t, uuid.New(), auth.Admin)
	a.pingFrom(t, c.Riders[0], courier) // c.Riders[1] stays where they were seeded

	a.exec(t, `UPDATE riders SET capacity = 5`)
	// Every order is an hour late, on its way, and brought by the given rider.
	late := func(customer, kitchen, rider uuid.UUID) uuid.UUID {
		id := a.raceOrder(t, customer, kitchen)
		a.exec(t, `UPDATE orders SET status = 'PICKED_UP', rider_id = $2, placed_at = clock_timestamp() - interval '2 hours',
			accepted_at = clock_timestamp() - interval '2 hours', ready_at = clock_timestamp() - interval '110 minutes',
			picked_up_at = clock_timestamp() - interval '100 minutes', promised_at = clock_timestamp() - interval '1 hour'
			WHERE id = $1`, id, rider)
		a.exec(t, `UPDATE riders SET load = load + 1 WHERE id = $1`, rider)
		return id
	}
	judge, cook, rider := c.Customers[0].ID, c.Restaurants[0].ID, c.Riders[0].ID
	visible := late(judge, cook, rider)
	hidden := []uuid.UUID{
		late(customer.ID, cook, rider), late(judge, kitchen.ID, rider),
		late(judge, cook, courier.ID), late(customer.ID, kitchen.ID, courier.ID),
	}

	type listed struct {
		Orders []struct {
			ID      uuid.UUID
			OrderID uuid.UUID `json:"order_id"`
		}
		Counts map[string]int
	}
	for _, path := range []string{"/api/orders", "/api/orders?status=PICKED_UP", "/api/ops/delays"} {
		seen := decode[listed](t, a.do(t, "GET", path, "", viewer), http.StatusOK)
		if len(seen.Orders) != 1 || seen.Orders[0].ID != visible && seen.Orders[0].OrderID != visible {
			t.Errorf("%s: a viewer sees %v, want only %s", path, seen.Orders, visible)
		}
		total := 0
		for _, n := range seen.Counts {
			total += n
		}
		if path == "/api/ops/delays" && total != 1 {
			t.Errorf("the counts tell of %d orders: %v", total, seen.Counts)
		}
		if all := decode[listed](t, a.do(t, "GET", path, "", admin), http.StatusOK); len(all.Orders) != 1+len(hidden) {
			t.Errorf("%s: an admin sees %d orders", path, len(all.Orders))
		}
	}

	names := func(token string) (out []string) {
		for _, r := range a.opsRiders(t, token).Riders {
			out = append(out, r.Name)
		}
		slices.Sort(out)
		return out
	}
	if got := names(viewer); !slices.Equal(got, []string{"Rider 1", "Rider 2"}) {
		t.Errorf("a viewer sees the riders %v", got)
	}
	if got := names(admin); !slices.Equal(got, []string{"Ravi", "Rider 1", "Rider 2"}) {
		t.Errorf("an admin sees the riders %v", got)
	}

	// Two waiting orders in one cell, one of them a registered customer's, and two
	// riders there.
	a.exec(t, `UPDATE riders SET load = 0`)
	a.exec(t, `UPDATE orders SET status = 'DELIVERED', delivered_at = clock_timestamp()`)
	for _, id := range []uuid.UUID{judge, customer.ID} {
		decode[order](t, a.setStatus(t, a.raceOrder(t, id, cook), "READY", c.Restaurants[0].Token), http.StatusOK)
	}
	if err := a.meter.Measure(t.Context()); err != nil {
		t.Fatal(err)
	}
	surge := func(token string) (demand, supply int) {
		for _, cell := range decode[struct{ Cells []surgeCell }](t, a.do(t, "GET", "/api/ops/surge", "", token), http.StatusOK).Cells {
			demand, supply = max(demand, cell.Demand), max(supply, cell.Supply)
		}
		return demand, supply
	}
	theirDemand, theirSupply := surge(viewer)
	demand, supply := surge(admin)
	if theirDemand != 1 || demand != 2 || supply != theirSupply+5 {
		t.Errorf("a viewer sees %d orders and %d places, an admin %d and %d", theirDemand, theirSupply, demand, supply)
	}
}
