//go:build contract

package contract

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"
)

// What the frontend needs beyond docs/BRIEF.md.

type shown struct {
	order
	RestaurantName  string     `json:"restaurant_name"`
	RiderName       *string    `json:"rider_name"`
	StopsBefore     *int       `json:"stops_before"`
	PrepMinutes     *int       `json:"prep_minutes"`
	RiderAssignedAt *time.Time `json:"rider_assigned_at"`
}

type opsRider struct {
	ID, Name  string
	Lat, Lng  *float64
	Online    bool
	UpdatedAt *time.Time `json:"updated_at"`
	Load      *int
	Capacity  int
}

func listOf(t *testing.T, path, token string) []shown {
	t.Helper()
	return parse[struct{ Orders []shown }](t, call(t, "GET", path, token, nil), http.StatusOK).Orders
}

func orderFields(t *testing.T) {
	c := newCity(t, 1, 1, 1)
	customer, kitchen, rider := c.Customers[0], c.Restaurants[0], c.Riders[0]
	o := c.placePaid(t)
	accepted := parse[shown](t, call(t, "GET", "/api/orders/"+o.ID, customer.Token, nil), http.StatusOK)
	if accepted.RestaurantName == "" || accepted.PrepMinutes == nil || *accepted.PrepMinutes < 1 || accepted.RiderName != nil ||
		accepted.StopsBefore != nil || accepted.RiderAssignedAt != nil {
		t.Errorf("ACCEPTED: %+v", accepted)
	}
	ping(t, rider, c.near)
	setStatus(t, o.ID, "READY", kitchen.Token).wantStatus(t, http.StatusOK)
	made := waitForOffer(t, rider, o.ID, soon)
	raw := parse[struct{ Offers []map[string]any }](t, call(t, "GET", riderPath(rider, "/offers"), rider.Token, nil), http.StatusOK).Offers
	if len(raw) != 1 || raw[0]["restaurant_name"] != accepted.RestaurantName {
		t.Errorf("the offer says %v, want restaurant_name %q", raw, accepted.RestaurantName)
	}
	answer(t, rider, made, "accept").wantStatus(t, http.StatusOK)

	one := parse[shown](t, call(t, "GET", "/api/orders/"+o.ID, customer.Token, nil), http.StatusOK)
	list := listOf(t, "/api/orders?status=READY,PICKED_UP", customer.Token)
	if len(list) != 1 {
		t.Fatalf("%d orders are READY or PICKED_UP, want 1", len(list))
	}
	for what, got := range map[string]shown{"GET": one, "list": list[0]} {
		if got.RiderName == nil || *got.RiderName == "" || got.StopsBefore == nil || *got.StopsBefore != 0 || got.RiderAssignedAt == nil {
			t.Errorf("%s: %+v", what, got)
		}
	}
	if other := listOf(t, "/api/orders?status=PLACED", customer.Token); len(other) != 0 {
		t.Errorf("status=PLACED gives %d orders", len(other))
	}
	call(t, "GET", "/api/orders?status=LOST", customer.Token, nil).wantError(t, http.StatusBadRequest)

	s := follow(t, o.ID, customer.Token)
	if e := s.next("snapshot", "READY"); e.RiderName == nil || *e.RiderName != *one.RiderName || e.StopsBefore == nil ||
		e.PlacedAt == nil || e.ReadyAt == nil || e.PickedUpAt != nil {
		t.Errorf("the snapshot is %+v", e)
	}
	facts := parse[struct {
		Facts struct {
			DelayReasons []any `json:"delay_reasons"`
		}
	}](t, call(t, "POST", "/api/support/ask", customer.Token, map[string]any{"question": "Why is it late?", "order_id": o.ID}), http.StatusOK)
	if facts.Facts.DelayReasons == nil {
		t.Error("delay_reasons is missing")
	}
}

func viewers(t *testing.T) {
	got := parse[struct{ Token string }](t, call(t, "POST", "/api/eval/viewer", "", nil), http.StatusCreated)
	viewer := got.Token
	c := newCity(t, 1, 1, 1)
	ping(t, c.Riders[0], c.near)
	o := c.placePaid(t)
	for _, path := range []string{"/api/orders", "/api/ops/riders", "/api/ops/delays", "/api/ops/surge"} {
		call(t, "GET", path, viewer, nil).wantStatus(t, http.StatusOK)
	}
	t.Run("sees_test_accounts", func(t *testing.T) {
		if list := listOf(t, "/api/orders?status=ACCEPTED&limit=100", viewer); !slices.ContainsFunc(list, func(x shown) bool { return x.ID == o.ID }) {
			t.Error("the order is not in the viewer's list")
		}
		riders := parse[struct {
			Riders   []opsRider
			Complete *bool
		}](t, call(t, "GET", "/api/ops/riders", viewer, nil), http.StatusOK)
		if riders.Complete == nil {
			t.Fatal("complete is missing")
		}
		i := slices.IndexFunc(riders.Riders, func(r opsRider) bool {
			return r.ID == c.Riders[0].ID
		})
		if i < 0 && *riders.Complete {
			t.Fatal("the rider is missing")
		}
		if i >= 0 {
			if r := riders.Riders[i]; r.Name == "" || !r.Online || r.Lat == nil || r.Lng == nil || r.UpdatedAt == nil || r.Load == nil || r.Capacity != 2 {
				t.Errorf("the rider is %+v", r)
			}
		}
	})
	t.Run("never_sees_registered_people", func(t *testing.T) {
		email := unique("diner") + "@contract.example.com"
		diner := parse[struct{ Token string }](t, call(t, "POST", "/api/auth/register", "", map[string]any{
			"role": "customer", "name": "Diner", "email": email, "password": "correct-horse",
		}), http.StatusCreated)
		theirs := parse[order](t, call(t, "POST", "/api/orders", diner.Token, c.orderBody(1), "Idempotency-Key", unique("key")), http.StatusCreated)
		if list := listOf(t, "/api/orders?status=PLACED&limit=100", viewer); slices.ContainsFunc(list, func(x shown) bool { return x.ID == theirs.ID }) {
			t.Error("a viewer sees the order of a registered customer")
		}
	})
	t.Run("can_do_nothing_else", func(t *testing.T) {
		for _, route := range [][2]string{
			{"GET", "/api/orders/" + o.ID}, {"GET", "/api/orders/" + o.ID + "/track"}, {"POST", "/api/orders"},
			{"POST", "/api/orders/" + o.ID + "/status"}, {"POST", "/api/support/ask"}, {"POST", riderPath(c.Riders[0], "/location")},
			{"GET", riderPath(c.Riders[0], "/offers")},
		} {
			call(t, route[0], route[1], viewer, map[string]any{"status": "CANCELLED"}).wantError(t, http.StatusForbidden)
		}
	})
}

// The judges' tests read these fields, so nothing may be added, renamed or removed.
func evalActorsShape(t *testing.T) {
	res := call(t, "POST", "/api/eval/actors", "", map[string]any{
		"riders": 1, "restaurants": 1, "customers": 1, "near": point{12.9716, 77.5946}, "rider_capacity": 3,
	})
	body := parse[map[string][]map[string]json.RawMessage](t, res, http.StatusCreated)
	want := map[string][]string{"riders": {"capacity", "id", "token"}, "restaurants": {"id", "token"}, "customers": {"id", "token"}}
	if len(body) != len(want) {
		t.Errorf("the keys are %v", slices.Sorted(maps.Keys(body)))
	}
	for list, keys := range want {
		if len(body[list]) != 1 || !slices.Equal(slices.Sorted(maps.Keys(body[list][0])), keys) {
			t.Errorf("%s is %v, want one entry with %v", list, body[list], keys)
		}
	}
	if string(body["riders"][0]["capacity"]) != "3" {
		t.Errorf("capacity is %s, want 3", body["riders"][0]["capacity"])
	}
}
