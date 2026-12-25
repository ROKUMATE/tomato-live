package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
)

// What the pages need: names, step times, stops_before, a status filter, ops riders.

type steps struct {
	PlacedAt        *time.Time `json:"placed_at"`
	AcceptedAt      *time.Time `json:"accepted_at"`
	ReadyAt         *time.Time `json:"ready_at"`
	RiderAssignedAt *time.Time `json:"rider_assigned_at"`
	PickedUpAt      *time.Time `json:"picked_up_at"`
	DeliveredAt     *time.Time `json:"delivered_at"`
	CancelledAt     *time.Time `json:"cancelled_at"`
	PromisedAt      *time.Time `json:"promised_at"`
}

// reached lists the steps that have a time.
func (s steps) reached() string {
	var out []string
	for _, step := range []struct {
		name string
		at   *time.Time
	}{
		{"placed", s.PlacedAt}, {"accepted", s.AcceptedAt}, {"ready", s.ReadyAt}, {"assigned", s.RiderAssignedAt},
		{"picked_up", s.PickedUpAt}, {"delivered", s.DeliveredAt}, {"cancelled", s.CancelledAt},
	} {
		if step.at != nil {
			out = append(out, step.name)
		}
	}
	return strings.Join(out, " ")
}

type shownOrder struct {
	ID             uuid.UUID `json:"id"`
	Status         string    `json:"status"`
	RestaurantName string    `json:"restaurant_name"`
	RiderName      *string   `json:"rider_name"`
	StopsBefore    *int      `json:"stops_before"`
	PrepMinutes    *int      `json:"prep_minutes"`
	steps
}

type opsRiders struct {
	Riders []struct {
		ID             uuid.UUID
		Name           string
		Lat, Lng       *float64
		UpdatedAt      *time.Time `json:"updated_at"`
		Online         bool
		Load, Capacity int
	}
	Complete bool
}

func (a *api) opsRiders(t *testing.T, token string) opsRiders {
	t.Helper()
	return decode[opsRiders](t, a.do(t, "GET", "/api/ops/riders", "", token), http.StatusOK)
}

func value[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestOrderFieldsForThePages(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	customer, kitchen, r := c.Customers[0], c.Restaurants[0], c.Riders[0]
	a.exec(t, `UPDATE restaurants SET prep_minutes = 11, lat = 12.97, lng = 77.59`)
	kitchenName := scan[string](t, a, `SELECT name FROM users WHERE id = $1`, kitchen.ID)
	created := decode[shownOrder](t, a.place(t, customer.Token, uuid.NewString(), orderBody(kitchen.ID)), http.StatusCreated)
	id := created.ID

	check := func(what string, o shownOrder, riderName, stops, prep any, reached string) {
		t.Helper()
		if o.RestaurantName != kitchenName || value(o.RiderName) != riderName || value(o.StopsBefore) != stops ||
			value(o.PrepMinutes) != prep || o.reached() != reached {
			t.Errorf("%s: restaurant %q, rider %v, stops before %v, prep %v, reached %q", what,
				o.RestaurantName, value(o.RiderName), value(o.StopsBefore), value(o.PrepMinutes), o.reached())
		}
	}
	// everywhere checks the answers of one moment: single, list and the last change.
	everywhere := func(what string, riderName, stops, prep any, reached string) {
		t.Helper()
		check(what, decode[shownOrder](t, a.do(t, "GET", "/api/orders/"+id.String(), "", customer.Token), http.StatusOK),
			riderName, stops, prep, reached)
		list := decode[struct{ Orders []shownOrder }](t, a.do(t, "GET", "/api/orders", "", customer.Token), http.StatusOK).Orders
		if len(list) != 1 {
			t.Fatalf("%d orders", len(list))
		}
		check(what+" in the list", list[0], riderName, stops, prep, reached)
	}
	check("created", created, nil, nil, nil, "placed")
	everywhere("PLACED", nil, nil, nil, "placed")

	a.exec(t, `UPDATE orders SET payment_status = 'PAID' WHERE id = $1`, id)
	check("accept", decode[shownOrder](t, a.setStatus(t, id, "ACCEPTED", kitchen.Token), http.StatusOK), nil, nil, 11, "placed accepted")
	// The plan of that moment stays, also after the restaurant changes its mind.
	a.exec(t, `UPDATE restaurants SET prep_minutes = 40`)
	decode[order](t, a.setStatus(t, id, "ACCEPTED", kitchen.Token), http.StatusOK)
	everywhere("ACCEPTED", nil, nil, 11, "placed accepted")

	a.pingAt(t, r, 12.971)
	decode[order](t, a.setStatus(t, id, "READY", kitchen.Token), http.StatusOK)
	a.accept(t, r, id)
	everywhere("assigned", "Rider 1", 0, 11, "placed accepted ready assigned")
	if same := scan[bool](t, a, `SELECT o.rider_assigned_at = f.responded_at FROM orders o JOIN offers f ON f.order_id = o.id WHERE o.id = $1`, id); !same {
		t.Error("rider_assigned_at is not when the rider accepted")
	}
	check("pick up", decode[shownOrder](t, a.setStatus(t, id, "PICKED_UP", r.Token), http.StatusOK),
		"Rider 1", 0, 11, "placed accepted ready assigned picked_up")
	decode[order](t, a.setStatus(t, id, "DELIVERED", r.Token), http.StatusOK)
	everywhere("DELIVERED", "Rider 1", nil, 11, "placed accepted ready assigned picked_up delivered")
}

// batch gives one rider two orders of one restaurant, both picked up. near is
// delivered first, far second.
func (a *api) batch(t *testing.T, c city) (near, far uuid.UUID) {
	t.Helper()
	r := c.Riders[0]
	a.pingAt(t, r, 12.97)
	place := func(lat float64) uuid.UUID {
		id := a.raceOrder(t, c.Customers[0].ID, c.Restaurants[0].ID)
		a.exec(t, `UPDATE orders SET status = 'PICKED_UP', rider_id = $2, drop_lat = $3, drop_lng = 77.59, accepted_at = clock_timestamp(),
			ready_at = clock_timestamp(), rider_assigned_at = clock_timestamp(), picked_up_at = clock_timestamp() WHERE id = $1`, id, r.ID, lat)
		return id
	}
	near, far = place(12.975), place(12.985)
	a.exec(t, `UPDATE orders SET batched_with = $2 WHERE id = $1`, far, near)
	a.exec(t, `UPDATE riders SET load = 2 WHERE id = $1`, r.ID)
	return near, far
}

func TestStopsBefore(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	base, _ := a.serve(t)
	c := a.city(t, 1, 1, 1)
	near, far := a.batch(t, c)
	stream := follow(t, http.DefaultClient, base, far, c.Customers[0].Token)
	if first := stream.nextOf("snapshot"); value(first.StopsBefore) != 1 || value(first.RiderName) != "Rider 1" {
		t.Errorf("the snapshot says %v stops, rider %v", value(first.StopsBefore), value(first.RiderName))
	}
	for id, want := range map[uuid.UUID]int{near: 0, far: 1} {
		if got := decode[shownOrder](t, a.do(t, "GET", "/api/orders/"+id.String(), "", c.Customers[0].Token), http.StatusOK); value(got.StopsBefore) != want {
			t.Errorf("%v stops before, want %d", value(got.StopsBefore), want)
		}
	}
	decode[order](t, a.setStatus(t, near, "DELIVERED", c.Riders[0].Token), http.StatusOK)
	stream.next("an event with no stop before", 8*time.Second, func(e trackEvent) bool { return value(e.StopsBefore) == 0 })
}

// An event has the times of its own step, also when the feed was too late to see it.
func TestTrackEventsHaveTheirOwnTimes(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	base, _ := a.serve(t)
	c := a.city(t, 1, 1, 1)
	kitchen, r := c.Restaurants[0], c.Riders[0]
	o := a.newOrder(t, c.Customers[0], kitchen.ID)
	a.exec(t, `UPDATE orders SET pickup_lat = 12.97, pickup_lng = 77.59 WHERE id = $1`, o.ID)
	a.pingAt(t, r, 12.971)
	s := follow(t, http.DefaultClient, base, o.ID, c.Customers[0].Token)
	log := []trackEvent{s.nextOf("snapshot")}
	// All at once in the database, and the feed hears only of the last.
	a.exec(t, `UPDATE orders SET status = 'DELIVERED', payment_status = 'PAID', rider_id = $2, accepted_at = clock_timestamp(),
		promised_at = clock_timestamp(), ready_at = clock_timestamp(), rider_assigned_at = clock_timestamp(),
		picked_up_at = clock_timestamp(), delivered_at = clock_timestamp() WHERE id = $1`, o.ID, r.ID)
	for _, to := range []string{"ACCEPTED", "READY", "PICKED_UP", "DELIVERED"} {
		a.exec(t, `INSERT INTO order_events (order_id, type, to_status) VALUES ($1, 'status', $2)`, o.ID, to)
	}
	a.store.OrderChanged(t.Context(), o.ID)
	for e := range s.events {
		log = append(log, e)
	}
	var got []string
	for _, e := range log {
		if e.Type != "location" && e.Type != "eta" {
			got = append(got, fmt.Sprintf("%s %s %v: %s", e.Type, e.Status, value(e.RiderName), e.reached()))
		}
	}
	want := []string{
		"snapshot PLACED <nil>: placed",
		"status ACCEPTED <nil>: placed accepted",
		"status READY <nil>: placed accepted ready",
		"rider_assigned READY Rider 1: placed accepted ready assigned",
		"status PICKED_UP Rider 1: placed accepted ready assigned picked_up",
		"status DELIVERED Rider 1: placed accepted ready assigned picked_up delivered",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestOrdersByStatus(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	admin := a.token(t, uuid.New(), auth.Admin)
	for _, status := range []string{"PLACED", "ACCEPTED", "READY", "PICKED_UP", "DELIVERED", "CANCELLED"} {
		id := a.raceOrder(t, c.Customers[0].ID, c.Restaurants[0].ID)
		a.exec(t, `UPDATE orders SET status = $2 WHERE id = $1`, id, status)
	}
	for query, want := range map[string]string{
		"":                           "ACCEPTED CANCELLED DELIVERED PICKED_UP PLACED READY",
		"?status=":                   "ACCEPTED CANCELLED DELIVERED PICKED_UP PLACED READY",
		"?status=READY":              "READY",
		"?status=READY,PICKED_UP":    "PICKED_UP READY",
		"?status=ready,%20placed":    "PLACED READY",
		"?status=READY&status=":      "READY",
		"?status=PLACED&limit=5":     "PLACED",
		"?status=READY&status=READY": "READY",
	} {
		for _, token := range []string{admin, c.Customers[0].Token, c.Restaurants[0].Token} {
			var got []string
			for _, o := range decode[struct{ Orders []shownOrder }](t, a.do(t, "GET", "/api/orders"+query, "", token), http.StatusOK).Orders {
				got = append(got, o.Status)
			}
			slices.Sort(got)
			if strings.Join(got, " ") != want {
				t.Errorf("%q: got %v, want %s", query, got, want)
			}
		}
	}
	// Pages of a filtered list.
	first := decode[struct {
		Orders []shownOrder
		Next   *string `json:"next_cursor"`
	}](t, a.do(t, "GET", "/api/orders?status=READY,PLACED&limit=1", "", admin), http.StatusOK)
	if first.Next == nil {
		t.Fatal("no second page")
	}
	second := decode[struct{ Orders []shownOrder }](t, a.do(t, "GET", "/api/orders?status=READY,PLACED&limit=1&cursor="+*first.Next, "", admin), http.StatusOK)
	if len(second.Orders) != 1 || second.Orders[0].Status != "PLACED" {
		t.Errorf("the second page is %+v", second.Orders)
	}
	for _, bad := range []string{"LOST", "READY,LOST", "READY;PLACED"} {
		assertFields(t, assertError(t, a.do(t, "GET", "/api/orders?status="+strings.ReplaceAll(bad, ";", "%3B"), "", admin),
			http.StatusBadRequest, "VALIDATION_FAILED"), "status")
	}
}

type queryCounter struct{ n atomic.Int32 }

func (q *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.n.Add(1)
	return ctx
}
func (q *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestListsCostTheSameForOneOrderAndAHundred(t *testing.T) {
	t.Parallel()
	var queries queryCounter
	a := newAPIWith(t, options{tracer: &queries})
	admin := a.token(t, uuid.New(), auth.Admin)
	for range 50 {
		a.batch(t, a.city(t, 1, 1, 1))
	}
	cost := func(limit int) int32 {
		t.Helper()
		path := fmt.Sprintf("/api/orders?status=PICKED_UP&limit=%d", limit)
		a.do(t, "GET", path, "", admin) // prepares the statements
		before := queries.n.Load()
		list := decode[struct{ Orders []shownOrder }](t, a.do(t, "GET", path, "", admin), http.StatusOK).Orders
		if len(list) != limit || list[0].StopsBefore == nil || list[0].RiderName == nil {
			t.Fatalf("%d orders of %d: %+v", len(list), limit, list[0])
		}
		return queries.n.Load() - before
	}
	if one, hundred := cost(1), cost(100); one != hundred {
		t.Errorf("%d queries for one order, %d for a hundred", one, hundred)
	}
}

func TestOpsRiders(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	admin := a.token(t, uuid.New(), auth.Admin)
	if rec := a.do(t, "GET", "/api/ops/riders", "", admin); rec.Body.String() != `{"riders":[],"complete":true}`+"\n" {
		t.Errorf("without riders: %s", rec.Body)
	}
	c := a.city(t, 3, 1, 1)
	a.batch(t, c) // c.Riders[0], two orders
	a.pingAt(t, c.Riders[1], 12.98)
	// c.Riders[2] fell silent long ago, with an order. Another one without is not listed.
	silent := scan[uuid.UUID](t, a, `INSERT INTO users (role, name) VALUES ('rider', 'Silent') RETURNING id`)
	a.exec(t, `INSERT INTO riders (id, capacity, load) VALUES ($1, 3, 1)`, silent)
	id := a.raceOrder(t, c.Customers[0].ID, c.Restaurants[0].ID)
	a.exec(t, `UPDATE orders SET status = 'READY', rider_id = $2 WHERE id = $1`, id, silent)
	idle := scan[uuid.UUID](t, a, `INSERT INTO users (role, name) VALUES ('rider', 'Idle') RETURNING id`)
	a.exec(t, `INSERT INTO riders (id, capacity) VALUES ($1, 2)`, idle)

	got := a.opsRiders(t, admin)
	if len(got.Riders) != 4 || !got.Complete {
		t.Fatalf("got %+v", got)
	}
	for i, r := range got.Riders {
		if (r.Load > 0) != (i == 0 || i == 3) || r.Online != (i < 3) {
			t.Errorf("rider %d has load %d, online %v, want those online first, and among them those with orders", i, r.Load, r.Online)
		}
		switch r.ID {
		case c.Riders[0].ID:
			if !r.Online || r.Load != 2 || r.Capacity != 2 || r.Lat == nil || *r.Lat != 12.97 || *r.Lng != 77.59 || r.UpdatedAt == nil || r.Name != "Rider 1" {
				t.Errorf("the one with two orders: %+v", r)
			}
		case silent:
			if r.Online || r.Load != 1 || r.Capacity != 3 || r.Lat != nil || r.Lng != nil || r.UpdatedAt != nil {
				t.Errorf("the silent one: %+v", r)
			}
		default:
			if !r.Online || r.Lat == nil || r.Lng == nil {
				t.Errorf("an idle one: %+v", r)
			}
		}
	}
	assertError(t, a.do(t, "GET", "/api/ops/riders", "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
	for _, token := range []string{c.Customers[0].Token, c.Restaurants[0].Token, c.Riders[0].Token} {
		assertError(t, a.do(t, "GET", "/api/ops/riders", "", token), http.StatusForbidden, "FORBIDDEN")
	}
}

func TestOpsRidersAreAtMost2000(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for range 3 {
		a.city(t, 700, 0, 0)
	}
	got := a.opsRiders(t, a.token(t, uuid.New(), auth.Admin))
	if len(got.Riders) != 2000 || got.Complete {
		t.Errorf("%d riders, complete %v", len(got.Riders), got.Complete)
	}
}

func TestOpsRidersWithoutRedis(t *testing.T) {
	t.Parallel()
	var proxy *redisProxy
	a := newAPIWith(t, options{redisVia: func(server string) string {
		proxy = newRedisProxy(t, server)
		return proxy.addr
	}})
	proxy.down()
	rec := a.do(t, "GET", "/api/ops/riders", "", a.token(t, uuid.New(), auth.Admin))
	assertError(t, rec, http.StatusServiceUnavailable, "LOCATION_STORE_UNAVAILABLE")
}

func TestSupportNamesTheMinutes(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	customer := c.Customers[0]
	id := a.delayed(t, "RIDER_SLOW", customer, c.Restaurants[0])
	got := a.ask(t, customer.Token, "Why is it late?", id).Facts
	if len(got.DelayReasons) == 0 || got.DelayReason == nil {
		t.Fatalf("got %+v", got)
	}
	most, main := 0, ""
	for _, r := range got.DelayReasons {
		if r.Minutes < 1 {
			t.Errorf("%s costs %d minutes", r.Reason, r.Minutes)
		}
		if r.Minutes > most {
			most, main = r.Minutes, r.Reason
		}
	}
	if main != *got.DelayReason {
		t.Errorf("most minutes are for %s, but the reason is %s: %+v", main, *got.DelayReason, got.DelayReasons)
	}

	// Never null, also when there is no order to talk about, and no evidence: that is
	// for ops.
	other := a.city(t, 0, 0, 1).Customers[0]
	for _, token := range []string{other.Token, customer.Token} {
		var body struct {
			Facts struct {
				DelayReasons []map[string]json.RawMessage `json:"delay_reasons"`
			}
		}
		rec := a.askRaw(t, token, map[string]any{"question": "Why is it late?"})
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Facts.DelayReasons == nil {
			t.Errorf("%v: %s", err, rec.Body)
		}
		for _, r := range body.Facts.DelayReasons {
			if len(r) != 2 {
				t.Errorf("a reason has %v", r)
			}
		}
	}
}

// leftovers adds n orders of an old test run, READY and PICKED_UP in turns, each on a
// rider of its own who fell silent long ago.
func (a *api) leftovers(t *testing.T, n int, customer, kitchen uuid.UUID) {
	t.Helper()
	a.exec(t, `
		WITH people AS (
			INSERT INTO users (role, name, eval_batch)
			SELECT 'rider', 'Old ' || i, (SELECT eval_batch FROM users WHERE id = $1) FROM generate_series(1, $3) i
			RETURNING id
		), riding AS (
			INSERT INTO riders (id, capacity, load) SELECT id, 2, 1 FROM people RETURNING id
		)
		INSERT INTO orders (customer_id, restaurant_id, rider_id, status, payment_status, items, total, pickup_lat, pickup_lng,
		                    drop_lat, drop_lng, idempotency_key, request_hash, placed_at, accepted_at, promised_at, ready_at, picked_up_at)
		SELECT $1, $2, id, CASE WHEN n % 2 = 0 THEN 'READY' ELSE 'PICKED_UP' END, 'PAID', '[]', 240, 12.97, 77.59, 12.98, 77.6,
		       gen_random_uuid()::text, '', ago, ago, ago + interval '30 minutes', ago, CASE WHEN n % 2 = 1 THEN ago END
		FROM (SELECT id, row_number() OVER () AS n, clock_timestamp() - interval '61 minutes' AS ago FROM riding) r`,
		customer, kitchen, n)
}

type recentOrders struct {
	Orders     []shownOrder
	Leftovers  *int
	NextCursor *string `json:"next_cursor"`
}

func (a *api) listOrders(t *testing.T, query, token string) recentOrders {
	t.Helper()
	return decode[recentOrders](t, a.do(t, "GET", "/api/orders"+query, "", token), http.StatusOK)
}

func TestLeftoversDontHideTheRest(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	admin, viewer := a.token(t, uuid.New(), auth.Admin), a.viewer(t)
	c := a.city(t, 5, 1, 1)
	customer, kitchen := c.Customers[0].ID, c.Restaurants[0].ID
	const many = 3000
	a.leftovers(t, many, customer, kitchen)

	// One silent rider with a recent order, and one order without a rider.
	silent := scan[uuid.UUID](t, a, `WITH u AS (INSERT INTO users (role, name, eval_batch) SELECT 'rider', 'Silent', eval_batch FROM users WHERE id = $1 RETURNING id)
		INSERT INTO riders (id, capacity, load) SELECT id, 2, 1 FROM u RETURNING id`, customer)
	carried, waiting := a.raceOrder(t, customer, kitchen), a.raceOrder(t, customer, kitchen)
	a.exec(t, `UPDATE orders SET status = 'PICKED_UP', rider_id = $2, placed_at = clock_timestamp() - interval '59 minutes' WHERE id = $1`, carried, silent)
	a.exec(t, `UPDATE orders SET status = 'READY' WHERE id = $1`, waiting)
	// A finished order is no leftover, however old it is.
	ended := a.raceOrder(t, customer, kitchen)
	a.exec(t, `UPDATE orders SET status = 'DELIVERED', placed_at = clock_timestamp() - interval '1 day' WHERE id = $1`, ended)

	for name, token := range map[string]string{"admin": admin, "viewer": viewer} {
		got := a.opsRiders(t, token)
		if len(got.Riders) != 6 || !got.Complete {
			t.Fatalf("%s: %d riders, complete %v, want the 5 online ones and the silent one", name, len(got.Riders), got.Complete)
		}
		for i, r := range got.Riders {
			if r.Online != (i < 5) || r.Online == (r.ID == silent) {
				t.Errorf("%s: rider %d is %+v, want those online first", name, i, r)
			}
		}

		open := a.listOrders(t, "?status=READY,PICKED_UP&recent=true&limit=100", token)
		if len(open.Orders) != 2 || open.Orders[0].ID != waiting || open.Orders[1].ID != carried || open.NextCursor != nil {
			t.Errorf("%s: got %d recent open orders", name, len(open.Orders))
		}
		if open.Leftovers == nil || *open.Leftovers != many {
			t.Errorf("%s: %v leftovers, want %d", name, value(open.Leftovers), many)
		}
		if ready := a.listOrders(t, "?status=READY&recent=true", token); value(ready.Leftovers) != many/2 || len(ready.Orders) != 1 {
			t.Errorf("%s: %v READY leftovers and %d orders", name, value(ready.Leftovers), len(ready.Orders))
		}
		if all := a.listOrders(t, "?recent=true", token); len(all.Orders) != 3 || all.Orders[2].ID != ended {
			t.Errorf("%s: %d orders with finished ones, want 3", name, len(all.Orders))
		}
	}
	// Without the filter nothing changes, and nobody counts.
	for _, query := range []string{"?status=READY,PICKED_UP&limit=100", "?status=READY,PICKED_UP&limit=100&recent=false"} {
		if all := a.listOrders(t, query, admin); len(all.Orders) != 100 || all.NextCursor == nil || all.Leftovers != nil {
			t.Errorf("%s: %d orders, %v leftovers", query, len(all.Orders), value(all.Leftovers))
		}
	}
	assertFields(t, assertError(t, a.do(t, "GET", "/api/orders?recent=maybe", "", admin), http.StatusBadRequest, "VALIDATION_FAILED"), "recent")

	// Nobody touched them.
	if n := scan[int](t, a, `SELECT count(*) FROM orders WHERE status IN ('READY', 'PICKED_UP')`); n != many+2 {
		t.Errorf("%d open orders are left, want %d", n, many+2)
	}
}

func TestLeftoversOfRegisteredPeopleStayPrivate(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 2)
	a.leftovers(t, 3, c.Customers[0].ID, c.Restaurants[0].ID)
	a.leftovers(t, 4, c.Customers[1].ID, c.Restaurants[0].ID)
	a.exec(t, `UPDATE users SET eval_batch = NULL WHERE id = $1`, c.Customers[1].ID) // like somebody who registered
	for token, want := range map[string]int{
		a.token(t, uuid.New(), auth.Admin): 7, a.viewer(t): 3, c.Restaurants[0].Token: 7, c.Customers[0].Token: 3, c.Riders[0].Token: 0,
	} {
		if got := a.listOrders(t, "?recent=true", token); value(got.Leftovers) != want || len(got.Orders) != 0 {
			t.Errorf("%v leftovers and %d orders, want %d and none", value(got.Leftovers), len(got.Orders), want)
		}
	}
}

func TestOnlineRidersAreNeverCutOff(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 700, 1, 1)
	a.city(t, 700, 0, 0)
	// 1,500 silent riders with orders of the last hour.
	a.leftovers(t, 1500, c.Customers[0].ID, c.Restaurants[0].ID)
	a.exec(t, `UPDATE orders SET placed_at = clock_timestamp()`)
	got := a.opsRiders(t, a.token(t, uuid.New(), auth.Admin))
	online := 0
	for _, r := range got.Riders {
		if r.Online {
			online++
		}
	}
	if len(got.Riders) != 2000 || got.Complete || online != 1400 {
		t.Errorf("%d riders, %d online, complete %v, want all 1,400 who are online", len(got.Riders), online, got.Complete)
	}
}
