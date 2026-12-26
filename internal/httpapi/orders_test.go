package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
)

type actor struct {
	ID       uuid.UUID `json:"id"`
	Token    string    `json:"token"`
	Capacity int       `json:"capacity"`
}

type city struct {
	Riders      []actor `json:"riders"`
	Restaurants []actor `json:"restaurants"`
	Customers   []actor `json:"customers"`
}

func (a *api) city(t *testing.T, riders, restaurants, customers int) city {
	t.Helper()
	body := fmt.Sprintf(`{"riders":%d,"restaurants":%d,"customers":%d,"near":{"lat":12.9716,"lng":77.5946},"rider_capacity":2}`,
		riders, restaurants, customers)
	return decode[city](t, a.do(t, "POST", "/api/eval/actors", body, ""), http.StatusCreated)
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var v T
	if rec.Code != status {
		t.Fatalf("got status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return v
}

type order struct {
	ID            uuid.UUID   `json:"id"`
	Status        string      `json:"status"`
	Total         json.Number `json:"total"`
	PaymentStatus string      `json:"payment_status"`
	Items         []struct {
		MenuItemID string      `json:"menu_item_id"`
		Name       string      `json:"name"`
		Quantity   int         `json:"quantity"`
		Price      json.Number `json:"price"`
	} `json:"items"`
	Dropoff struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	} `json:"dropoff"`
}

func orderBody(restaurant uuid.UUID) string {
	return fmt.Sprintf(`{"restaurant_id":%q,"items":[{"name":"Masala Dosa","quantity":2,"price":120}],"dropoff":{"lat":12.98,"lng":77.6}}`, restaurant)
}

// place posts an order. It may run in any goroutine.
func (a *api) place(t *testing.T, token, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/orders", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	a.router.ServeHTTP(rec, req)
	return rec
}

func (a *api) newOrder(t *testing.T, customer actor, restaurant uuid.UUID) order {
	t.Helper()
	return decode[order](t, a.place(t, customer.Token, uuid.NewString(), orderBody(restaurant)), http.StatusCreated)
}

func (a *api) setStatus(t *testing.T, id uuid.UUID, status, token string) *httptest.ResponseRecorder {
	return a.do(t, "POST", "/api/orders/"+id.String()+"/status", `{"status":"`+status+`"}`, token)
}

func (a *api) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := a.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

// scan reads one value from the database.
func scan[T any](t *testing.T, a *api, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := a.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

// inParallel runs f(0) to f(n-1), all released at the same moment.
func inParallel(n int, f func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			f(i)
		})
	}
	close(start)
	wg.Wait()
}

func (a *api) assertInvariants(t *testing.T) {
	t.Helper()
	query, err := os.ReadFile("../../test/race/invariants.sql")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := a.pool.Query(t.Context(), string(query))
	if err != nil {
		t.Fatal(err)
	}
	violations, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var invariant, subject, detail string
		err := row.Scan(&invariant, &subject, &detail)
		return invariant + " " + subject + ": " + detail, err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func TestParallelCreatesWithOneKeyMakeOneOrder(t *testing.T) {
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	body := orderBody(c.Restaurants[0].ID)

	const n = 50
	responses := make([]*httptest.ResponseRecorder, n)
	inParallel(n, func(i int) { responses[i] = a.place(t, c.Customers[0].Token, "one-key", body) })

	first := decode[order](t, responses[0], http.StatusCreated)
	fresh := 0
	for _, rec := range responses {
		if got := decode[order](t, rec, http.StatusCreated); got.ID != first.ID {
			t.Errorf("got order %s, want %s", got.ID, first.ID)
		}
		if rec.Header().Get("Idempotency-Replayed") != "true" {
			fresh++
		}
	}
	if fresh != 1 {
		t.Errorf("%d responses claim to be the original, want 1", fresh)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM orders`); n != 1 {
		t.Errorf("%d orders exist, want 1", n)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM order_events`); n != 1 {
		t.Errorf("%d events exist, want 1", n)
	}
}

func TestIdempotencyKey(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 2)
	restaurant := c.Restaurants[0].ID
	body := orderBody(restaurant)
	first := decode[order](t, a.place(t, c.Customers[0].Token, "key", body), http.StatusCreated)

	for name, changed := range map[string]string{
		"quantity":      strings.Replace(body, `"quantity":2`, `"quantity":3`, 1),
		"unknown field": strings.Replace(body, `{`, `{"note":"ring twice",`, 1),
	} {
		t.Run("different "+name, func(t *testing.T) {
			assertError(t, a.place(t, c.Customers[0].Token, "key", changed), http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED")
		})
	}
	t.Run("same body with other spacing and key order, after a menu change", func(t *testing.T) {
		a.exec(t, `UPDATE restaurants SET menu = '[]'`)
		same := fmt.Sprintf(`{ "dropoff": {"lng":77.6,"lat":12.98}, "items":[{"price":120,"quantity":2,"name":"Masala Dosa"}], "restaurant_id":%q }`, restaurant)
		rec := a.place(t, c.Customers[0].Token, "key", same)
		if got := decode[order](t, rec, http.StatusCreated); got.ID != first.ID || rec.Header().Get("Idempotency-Replayed") != "true" {
			t.Errorf("got %s, replayed %q", got.ID, rec.Header().Get("Idempotency-Replayed"))
		}
	})
	t.Run("another customer's key is their own", func(t *testing.T) {
		if got := decode[order](t, a.place(t, c.Customers[1].Token, "key", body), http.StatusCreated); got.ID == first.ID {
			t.Error("two customers share an order")
		}
		if n := scan[int](t, a, `SELECT count(*) FROM orders`); n != 2 {
			t.Errorf("%d orders exist, want 2", n)
		}
	})
	for name, key := range map[string]string{"missing": "", "blank": "  ", "too long": strings.Repeat("k", 256), "not printable": "k\xff"} {
		t.Run(name, func(t *testing.T) {
			assertError(t, a.place(t, c.Customers[0].Token, key, body), http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED")
		})
	}
}

const testMenu = `"menu":[{"name":"Masala Dosa","price":110.50},{"name":"Chai","price":20}]`

func (a *api) registerActor(t *testing.T, body string) actor {
	t.Helper()
	s := decodeSession(t, a.do(t, "POST", "/api/auth/register", body, ""), http.StatusCreated)
	return actor{ID: s.User.ID, Token: s.Token}
}

func TestOrderPricing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, items string
		eval, prod  string // the total, or "" for a 400
	}{
		{"menu item by id", `{"menu_item_id":"m1","quantity":2}`, "221", "221"},
		{"client price can't change a menu item", `{"menu_item_id":"m1","quantity":2,"price":1}`, "221", "221"},
		{"by name, any case", `{"name":"masala dosa"}`, "110.50", "110.50"},
		{"client price for a name", `{"name":"Masala Dosa","quantity":2,"price":99.99}`, "199.98", "221"},
		{"aliases", `{"name":"Masala Dosa","qty":3,"unit_price":10.10}`, "30.30", "331.50"},
		{"more aliases", `{"menuItemId":"m2","quantity":2}`, "40", "40"},
		{"numbers as text", `{"name":"Masala Dosa","quantity":"3","unitPrice":"10.10"}`, "30.30", "331.50"},
		{"unknown item with a price", `{"name":"Sushi","price":500}`, "500", ""},
		{"unknown item without one", `{"name":"Sushi","quantity":2}`, "221", ""},
		{"unknown id", `{"menu_item_id":"m9"}`, "110.50", ""},
		{"item_id", `{"item_id":"m2"}`, "20", "20"},
		{"id", `{"id":"m2"}`, "20", "20"},
		{"menu_item_id wins over its aliases", `{"id":"m1","item_id":"m1","menu_item_id":"m2"}`, "20", "20"},
		{"a client's own numeric id", `{"id":7,"name":"Chai"}`, "20", "20"},
		{"several", `{"menu_item_id":"m1"},{"menu_item_id":"m2","quantity":3}`, "170.50", "170.50"},
	}
	for _, mode := range []string{"eval", "prod"} {
		a := newAPIWith(t, options{evalOff: mode == "prod"})
		restaurant := a.registerActor(t, strings.Replace(registerRestaurant, `"name"`, testMenu+`,"name"`, 1))
		customer := a.registerActor(t, strings.Replace(registerCustomer, `"name"`, `"location":{"lat":12.9,"lng":77.5},"name"`, 1))
		for _, tt := range tests {
			t.Run(mode+"/"+tt.name, func(t *testing.T) {
				want := tt.eval
				if mode == "prod" {
					want = tt.prod
				}
				rec := a.place(t, customer.Token, uuid.NewString(), fmt.Sprintf(`{"restaurantId":%q,"items":[%s]}`, restaurant.ID, tt.items))
				if want == "" {
					assertFields(t, assertError(t, rec, http.StatusBadRequest, "VALIDATION_FAILED"), "items[0]")
					return
				}
				got := decode[order](t, rec, http.StatusCreated)
				if got.Total.String() != want {
					t.Errorf("total is %s, want %s", got.Total, want)
				}
				if got.Status != "PLACED" || got.PaymentStatus != "PENDING" {
					t.Errorf("a new order is %s and %s", got.Status, got.PaymentStatus)
				}
				if stored := scan[string](t, a, `SELECT trim_scale(total)::text FROM orders WHERE id = $1`, got.ID); stored != strings.TrimSuffix(want, "0") && stored != want {
					t.Errorf("stored total is %s, want %s", stored, want)
				}
			})
		}
	}
}

func TestDropoff(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	restaurant := a.city(t, 0, 1, 0).Restaurants[0].ID
	home := a.registerActor(t, strings.Replace(registerCustomer, `"name"`, `"location":{"lat":1.5,"lng":2.5},"name"`, 1))
	homeless := a.registerActor(t, strings.Replace(registerCustomer, "Asha@", "nohome@", 1))

	body := func(dropoff string) string {
		return fmt.Sprintf(`{"restaurant_id":%q,"items":[{"name":"Tea"}]%s}`, restaurant, dropoff)
	}
	for name, field := range map[string]string{
		"dropoff": "dropoff", "delivery_location": "delivery_location", "delivery_address": "delivery_address", "drop": "drop",
		"dropoff_location": "dropoff_location", "destination": "destination", "location": "location", "address": "address",
	} {
		t.Run(name, func(t *testing.T) {
			got := decode[order](t, a.place(t, home.Token, uuid.NewString(), body(`,"`+field+`":{"lat":12.5,"lng":77.5}`)), http.StatusCreated)
			if got.Dropoff.Lat != 12.5 || got.Dropoff.Lng != 77.5 {
				t.Errorf("goes to %+v", got.Dropoff)
			}
			got = decode[order](t, a.place(t, home.Token, uuid.NewString(), body(`,"`+field+`":{"latitude":12.5,"longitude":77.5}`)), http.StatusCreated)
			if got.Dropoff.Lat != 12.5 || got.Dropoff.Lng != 77.5 {
				t.Errorf("with the long names it goes to %+v", got.Dropoff)
			}
			got = decode[order](t, a.place(t, home.Token, uuid.NewString(), body(`,"`+field+`":{"lat":"12.5","lon":"77.5"}`)), http.StatusCreated)
			if got.Dropoff.Lat != 12.5 || got.Dropoff.Lng != 77.5 {
				t.Errorf("with text and lon it goes to %+v", got.Dropoff)
			}
		})
	}
	for name, field := range map[string]string{
		"none":                      ``,
		"null":                      `,"dropoff":null`,
		"address as text":           `,"delivery_address":"12 MG Road"`,
		"short address as text":     `,"address":"12 MG Road"`,
		"address as text in fields": `,"delivery_address":{"street":"12 MG Road"}`,
	} {
		t.Run(name, func(t *testing.T) {
			got := decode[order](t, a.place(t, home.Token, uuid.NewString(), body(field)), http.StatusCreated)
			if got.Dropoff.Lat != 1.5 || got.Dropoff.Lng != 2.5 {
				t.Errorf("goes to %+v, want the stored address", got.Dropoff)
			}
			rec := a.place(t, homeless.Token, uuid.NewString(), body(field))
			assertFields(t, assertError(t, rec, http.StatusBadRequest, "VALIDATION_FAILED"), "dropoff")
		})
	}
}

// Text in a field meant for a position is a mistake that only eval mode forgives.
func TestDropoffAsText(t *testing.T) {
	t.Parallel()
	for _, evalOff := range []bool{false, true} {
		a := newAPIWith(t, options{evalOff: evalOff})
		restaurant := a.registerActor(t, strings.Replace(registerRestaurant, `"name"`, testMenu+`,"name"`, 1))
		home := a.registerActor(t, strings.Replace(registerCustomer, `"name"`, `"location":{"lat":1.5,"lng":2.5},"name"`, 1))
		for _, field := range []string{"dropoff", "delivery_location", "drop", "dropoff_location", "destination", "location", "delivery_address", "address"} {
			for text, problems := range map[string][]string{
				`"12 MG Road"`:            {field},
				`{"street":"12 MG Road"}`: {"dropoff.lat", "dropoff.lng"},
			} {
				t.Run(fmt.Sprintf("%s %s, eval mode %t", field, text, !evalOff), func(t *testing.T) {
					rec := a.place(t, home.Token, uuid.NewString(),
						fmt.Sprintf(`{"restaurant_id":%q,"items":[{"name":"Chai"}],%q:%s}`, restaurant.ID, field, text))
					if evalOff && !strings.HasSuffix(field, "address") {
						assertFields(t, assertError(t, rec, http.StatusBadRequest, "VALIDATION_FAILED"), problems...)
						return
					}
					if got := decode[order](t, rec, http.StatusCreated); got.Dropoff.Lat != 1.5 || got.Dropoff.Lng != 2.5 {
						t.Errorf("goes to %+v, want the stored address", got.Dropoff)
					}
				})
			}
		}
	}
}

func TestInvalidOrders(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	restaurant := c.Restaurants[0].ID.String()
	valid := orderBody(c.Restaurants[0].ID)
	customer := c.Customers[0].Token

	tests := []struct {
		name, body string
		fields     []string
	}{
		{"empty object", `{}`, []string{"restaurant_id", "items"}},
		{"bad restaurant id", strings.Replace(valid, restaurant, "1", 1), []string{"restaurant_id"}},
		{"no items", `{"restaurant_id":"` + restaurant + `","items":[]}`, []string{"items"}},
		{"nameless item", strings.Replace(valid, `"name":"Masala Dosa",`, ``, 1), []string{"items[0]"}},
		{"zero quantity", strings.Replace(valid, `:2`, `:0`, 1), []string{"items[0].quantity"}},
		{"negative quantity", strings.Replace(valid, `:2`, `:-1`, 1), []string{"items[0].quantity"}},
		{"3 decimals", strings.Replace(valid, `120`, `1.005`, 1), []string{"items[0].price"}},
		{"negative price", strings.Replace(valid, `120`, `-1`, 1), []string{"items[0].price"}},
		{"price as a word", strings.Replace(valid, `120`, `"free"`, 1), []string{"items[0].price"}},
		{"3 decimals as text", strings.Replace(valid, `120`, `"1.005"`, 1), []string{"items[0].price"}},
		{"null as text", strings.Replace(valid, `120`, `"null"`, 1), []string{"items[0].price"}},
		{"quantity as a word", strings.Replace(valid, `:2`, `:"two"`, 1), []string{"items[0].quantity"}},
		{"half a dosa", strings.Replace(valid, `:2`, `:1.5`, 1), []string{"items[0].quantity"}},
		{"dropoff as words", strings.Replace(valid, `"lat":12.98`, `"lat":"north"`, 1), []string{"dropoff.lat"}},
		{"total over the limit", strings.Replace(valid, `120`, `9999999999`, 1), []string{"items"}},
		{"half a dropoff", strings.Replace(valid, `"lat":12.98,`, ``, 1), []string{"dropoff.lat"}},
		{"control character", strings.Replace(valid, `Masala`, `\u0000`, 1), []string{"items[0].name"}},
		{"control character in the menu item id", strings.Replace(valid, `"name":"Masala Dosa"`, `"menu_item_id":"m\u0000"`, 1), []string{"items[0].menu_item_id"}},
		{"control character in an alias", strings.Replace(valid, `"name":"Masala Dosa"`, `"id":"m\u0000"`, 1), []string{"items[0].menu_item_id"}},
		{"menu item id is an object", strings.Replace(valid, `"name":"Masala Dosa"`, `"item_id":{}`, 1), []string{"items[0].menu_item_id"}},
		{"long name off the map", strings.Replace(valid, `"lat":12.98`, `"latitude":91`, 1), []string{"dropoff.lat"}},
		{"menu item id too long", strings.Replace(valid, `"name":"Masala Dosa"`, `"menu_item_id":"`+strings.Repeat("m", 201)+`"`, 1), []string{"items[0].menu_item_id"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := a.place(t, customer, uuid.NewString(), tt.body)
			assertFields(t, assertError(t, rec, http.StatusBadRequest, "VALIDATION_FAILED"), tt.fields...)
		})
	}
	unknown := strings.Replace(valid, restaurant, uuid.NewString(), 1)
	assertError(t, a.place(t, customer, uuid.NewString(), unknown), http.StatusNotFound, "RESTAURANT_NOT_FOUND")
	for _, token := range []string{c.Riders[0].Token, c.Restaurants[0].Token, a.token(t, uuid.New(), auth.Admin)} {
		assertError(t, a.place(t, token, uuid.NewString(), valid), http.StatusForbidden, "FORBIDDEN")
	}
	assertError(t, a.place(t, "bad", uuid.NewString(), valid), http.StatusUnauthorized, "INVALID_TOKEN")
	gone := a.token(t, uuid.New(), auth.Customer) // signed by us, but the account does not exist
	assertError(t, a.place(t, gone, uuid.NewString(), valid), http.StatusUnauthorized, "INVALID_TOKEN")
	if n := scan[int](t, a, `SELECT count(*) FROM orders`); n != 0 {
		t.Errorf("%d orders were created", n)
	}
}

// orderAt puts an order in a given state directly, with its own rider. From READY
// until delivery, that rider holds it through an accepted offer.
func (a *api) orderAt(t *testing.T, status, payment string, customer, restaurant uuid.UUID) (id, rider uuid.UUID) {
	t.Helper()
	load := 0
	if status == "READY" || status == "PICKED_UP" {
		load = 1
	}
	rider = scan[uuid.UUID](t, a, `INSERT INTO users (role, name) VALUES ('rider', 'R') RETURNING id`)
	a.exec(t, `INSERT INTO riders (id, capacity, load) VALUES ($1, 2, $2)`, rider, load)
	id = scan[uuid.UUID](t, a, `
		INSERT INTO orders (customer_id, restaurant_id, rider_id, status, payment_status, items, total,
		                    pickup_lat, pickup_lng, drop_lat, drop_lng, idempotency_key, request_hash)
		VALUES ($1, $2, $3, $4, $5, '[]', 240, 12.97, 77.59, 12.98, 77.6, gen_random_uuid()::text, '')
		RETURNING id`, customer, restaurant, rider, status, payment)
	if load == 1 {
		a.exec(t, `INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at)
			VALUES ($1, $2, 'ACCEPTED', 100, clock_timestamp())`, id, rider)
	}
	return id, rider
}

// TestEveryTransition tries every (from, to, role) there is. The expected result
// comes from the list below, which is written from ARCHITECTURE section 5 and
// shares nothing with the code.
func TestEveryTransition(t *testing.T) {
	t.Parallel()
	statuses := []string{"PLACED", "ACCEPTED", "READY", "PICKED_UP", "DELIVERED", "CANCELLED"}
	roles := []auth.Role{auth.Customer, auth.Restaurant, auth.Rider, auth.Admin, orders.PaymentWebhook}
	who := map[string]string{
		"PLACED>ACCEPTED":     "payment restaurant",
		"ACCEPTED>ACCEPTED":   "restaurant", // the no-op
		"ACCEPTED>READY":      "restaurant",
		"READY>PICKED_UP":     "rider",
		"PICKED_UP>DELIVERED": "rider",
		"PLACED>CANCELLED":    "customer restaurant admin",
		"ACCEPTED>CANCELLED":  "customer restaurant admin",
		"READY>CANCELLED":     "restaurant admin",
	}
	stamps := map[string]string{
		"ACCEPTED": "accepted_at", "READY": "ready_at", "PICKED_UP": "picked_up_at",
		"DELIVERED": "delivered_at", "CANCELLED": "cancelled_at",
	}

	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	customer, restaurant := c.Customers[0], c.Restaurants[0]
	admin := a.token(t, uuid.New(), auth.Admin)
	tried := 0
	for _, from := range statuses {
		for _, to := range statuses {
			for _, role := range roles {
				tried++
				t.Run(fmt.Sprintf("%s to %s by %s", from, to, role), func(t *testing.T) {
					allowed, legal := who[from+">"+to]
					want, code := http.StatusOK, ""
					if !legal {
						want, code = http.StatusConflict, "ILLEGAL_TRANSITION"
					} else if !slices.Contains(strings.Fields(allowed), string(role)) {
						want, code = http.StatusForbidden, "FORBIDDEN"
					}

					id, rider := a.orderAt(t, from, "PAID", customer.ID, restaurant.ID)
					loadBefore := scan[int](t, a, `SELECT load FROM riders WHERE id = $1`, rider)
					if role == orders.PaymentWebhook { // has no token
						err := pgx.BeginFunc(t.Context(), a.pool, func(tx pgx.Tx) error {
							_, err := orders.Transition(t.Context(), tx, id, orders.Status(to), orders.Actor{Role: role})
							return err
						})
						assertAPIError(t, err, want, code)
					} else {
						token := map[auth.Role]string{
							auth.Customer: customer.Token, auth.Restaurant: restaurant.Token,
							auth.Rider: a.token(t, rider, auth.Rider), auth.Admin: admin,
						}[role]
						rec := a.setStatus(t, id, to, token)
						if code != "" {
							assertError(t, rec, want, code)
						} else if got := decode[order](t, rec, want); got.Status != to {
							t.Errorf("the response says %s", got.Status)
						}
					}

					wantStatus, wantEvents, wantLoad := from, 0, loadBefore
					if want == http.StatusOK && from != to {
						wantStatus, wantEvents = to, 1
						if to == "DELIVERED" || (from == "READY" && to == "CANCELLED") {
							wantLoad--
						}
						if !scan[bool](t, a, `SELECT `+stamps[to]+` IS NOT NULL FROM orders WHERE id = $1`, id) {
							t.Errorf("%s is not set", stamps[to])
						}
						wantPayment := "PAID"
						if to == "CANCELLED" {
							wantPayment = "REFUND_DUE"
						}
						if got := scan[string](t, a, `SELECT payment_status FROM orders WHERE id = $1`, id); got != wantPayment {
							t.Errorf("payment_status is %s, want %s", got, wantPayment)
						}
					}
					if got := scan[string](t, a, `SELECT status FROM orders WHERE id = $1`, id); got != wantStatus {
						t.Errorf("status is %s, want %s", got, wantStatus)
					}
					if got := scan[int](t, a, `SELECT count(*) FROM order_events WHERE order_id = $1`, id); got != wantEvents {
						t.Errorf("%d events, want %d", got, wantEvents)
					}
					if got := scan[int](t, a, `SELECT load FROM riders WHERE id = $1`, rider); got != wantLoad {
						t.Errorf("load is %d, want %d", got, wantLoad)
					}
				})
			}
		}
	}
	if tried != 180 {
		t.Errorf("tried %d combinations, want 6 × 6 × 5", tried)
	}
}

func assertAPIError(t *testing.T, err error, status int, code string) {
	t.Helper()
	if code == "" {
		if err != nil {
			t.Errorf("got %v, want no error", err)
		}
		return
	}
	var apiErr *respond.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != status || apiErr.Code != code {
		t.Errorf("got %v, want %d %s", err, status, code)
	}
}

func TestOrdersOfOthersAre403(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 2, 2)
	id, _ := a.orderAt(t, "READY", "PAID", c.Customers[0].ID, c.Restaurants[0].ID)
	unassigned := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)

	for name, token := range map[string]string{
		"customer": c.Customers[1].Token, "restaurant": c.Restaurants[1].Token, "rider": c.Riders[0].Token,
	} {
		t.Run("another "+name, func(t *testing.T) {
			for _, order := range []uuid.UUID{id, unassigned.ID} {
				assertError(t, a.do(t, "GET", "/api/orders/"+order.String(), "", token), http.StatusForbidden, "NOT_YOURS")
				for _, status := range []string{"ACCEPTED", "PICKED_UP", "CANCELLED", "PLACED"} {
					assertError(t, a.setStatus(t, order, status, token), http.StatusForbidden, "NOT_YOURS")
				}
			}
			list := decode[struct{ Orders []order }](t, a.do(t, "GET", "/api/orders", "", token), http.StatusOK)
			if len(list.Orders) != 0 {
				t.Errorf("sees %d orders of others", len(list.Orders))
			}
		})
	}
	for name, token := range map[string]string{
		"customer": c.Customers[0].Token, "restaurant": c.Restaurants[0].Token, "admin": a.token(t, uuid.New(), auth.Admin),
	} {
		t.Run("the order's own "+name, func(t *testing.T) {
			if got := decode[order](t, a.do(t, "GET", "/api/orders/"+id.String(), "", token), http.StatusOK); got.ID != id {
				t.Errorf("got %s", got.ID)
			}
		})
	}
}

func TestUnknownOrdersAre404(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	token := a.city(t, 0, 0, 1).Customers[0].Token
	for _, id := range []string{"1", "not-a-uuid", uuid.NewString()} {
		assertError(t, a.do(t, "GET", "/api/orders/"+id, "", token), http.StatusNotFound, "ORDER_NOT_FOUND")
		assertError(t, a.do(t, "POST", "/api/orders/"+id+"/status", `{"status":"READY"}`, token), http.StatusNotFound, "ORDER_NOT_FOUND")
	}
}

func TestAcceptAndReady(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 1, 1)
	restaurant := c.Restaurants[0].Token
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)

	assertError(t, a.setStatus(t, o.ID, "ACCEPTED", restaurant), http.StatusConflict, "PAYMENT_REQUIRED")
	a.pay(t, "evt_1", o, http.StatusOK)

	events := func() int { return scan[int](t, a, `SELECT count(*) FROM order_events WHERE order_id = $1`, o.ID) }
	before := events()
	if got := decode[order](t, a.setStatus(t, o.ID, "accepted", restaurant), http.StatusOK); got.Status != "ACCEPTED" {
		t.Errorf("status is %s", got.Status)
	}
	if after := events(); after != before {
		t.Errorf("the no-op added %d events", after-before)
	}

	decode[order](t, a.setStatus(t, o.ID, "Ready", restaurant), http.StatusOK)
	assertError(t, a.setStatus(t, o.ID, "READY", restaurant), http.StatusConflict, "ILLEGAL_TRANSITION")
	if n := scan[int](t, a, `SELECT count(*) FROM dispatch_jobs j JOIN orders o ON o.id = j.order_id AND o.ready_at = j.ready_at`); n != 1 {
		t.Errorf("%d dispatch jobs, want 1", n)
	}
	rec := a.setStatus(t, o.ID, "COOKING", restaurant)
	assertFields(t, assertError(t, rec, http.StatusBadRequest, "VALIDATION_FAILED"), "status")
}

func TestRestaurantAcceptsWhenAutoAcceptIsOff(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{manualAccept: true})
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	a.pay(t, "evt_1", o, http.StatusOK)
	got := decode[order](t, a.do(t, "GET", "/api/orders/"+o.ID.String(), "", c.Customers[0].Token), http.StatusOK)
	if got.Status != "PLACED" || got.PaymentStatus != "PAID" {
		t.Errorf("after payment: %s, %s", got.Status, got.PaymentStatus)
	}
	decode[order](t, a.setStatus(t, o.ID, "ACCEPTED", c.Restaurants[0].Token), http.StatusOK)
}

func TestOrderListPages(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 2, 2)
	var want []uuid.UUID
	for i := range 5 {
		want = append(want, a.newOrder(t, c.Customers[0], c.Restaurants[i%2].ID).ID)
	}
	other := a.newOrder(t, c.Customers[1], c.Restaurants[0].ID).ID
	slices.Reverse(want)
	// Equal timestamps must not lose or repeat a row.
	a.exec(t, `UPDATE orders SET placed_at = '2026-01-01' WHERE id = ANY($1)`, want[3:])

	list := func(token, query string) (ids []uuid.UUID, next *string) {
		page := decode[struct {
			Orders     []order
			NextCursor *string `json:"next_cursor"`
		}](t, a.do(t, "GET", "/api/orders"+query, "", token), http.StatusOK)
		for _, o := range page.Orders {
			ids = append(ids, o.ID)
		}
		return ids, page.NextCursor
	}
	var got []uuid.UUID
	pages, query := 0, "?limit=2"
	for {
		ids, next := list(c.Customers[0].Token, query)
		got, pages = append(got, ids...), pages+1
		if next == nil || pages > 5 {
			break
		}
		query = "?limit=2&cursor=" + *next
	}
	if pages != 3 || !slices.Equal(got[:3], want[:3]) || len(got) != 5 {
		t.Errorf("%d pages with %v, want 3 with %v", pages, got, want)
	}
	slices.SortFunc(got, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
	if len(slices.Compact(got)) != 5 {
		t.Error("a row came twice")
	}

	if ids, _ := list(c.Restaurants[1].Token, ""); len(ids) != 2 {
		t.Errorf("the second restaurant sees %d orders, want 2", len(ids))
	}
	if ids, _ := list(a.token(t, uuid.New(), auth.Admin), ""); len(ids) != 6 || !slices.Contains(ids, other) {
		t.Errorf("the admin sees %d orders, want 6", len(ids))
	}
	for _, bad := range []string{"?limit=0", "?limit=101", "?limit=x", "?cursor=x", "?cursor=OTk5OTk5OTk5OTk5OTk5OTk5OS54"} {
		assertError(t, a.do(t, "GET", "/api/orders"+bad, "", c.Customers[0].Token), http.StatusBadRequest, "VALIDATION_FAILED")
	}
}

func TestRestaurantList(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 0, 3, 1)
	page := decode[struct {
		Restaurants []struct {
			ID   uuid.UUID
			Name string
			Menu []struct {
				ID, Name string
				Price    float64
			}
		}
		NextCursor *string `json:"next_cursor"`
	}](t, a.do(t, "GET", "/api/restaurants?limit=2", "", c.Customers[0].Token), http.StatusOK)
	if len(page.Restaurants) != 2 || page.NextCursor == nil {
		t.Fatalf("got %d restaurants, cursor %v", len(page.Restaurants), page.NextCursor)
	}
	for _, r := range page.Restaurants {
		if r.Name == "" || len(r.Menu) < 3 || r.Menu[0].ID != "m1" || r.Menu[0].Price <= 0 {
			t.Errorf("incomplete restaurant: %+v", r)
		}
	}
	assertError(t, a.do(t, "GET", "/api/restaurants", "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
}

func TestCancelReleasesPendingOffer(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	rider := c.Riders[0].ID
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	a.pay(t, "evt_1", o, http.StatusOK)
	decode[order](t, a.setStatus(t, o.ID, "READY", c.Restaurants[0].Token), http.StatusOK)
	if worked, err := a.dispatcher.RunOnce(t.Context()); err != nil || !worked {
		t.Fatalf("dispatch: %v, %v", worked, err)
	}
	if n := scan[int](t, a, `SELECT load FROM riders WHERE id = $1`, rider); n != 1 {
		t.Fatalf("load is %d, so there is no offer to revoke", n)
	}
	a.assertInvariants(t)

	decode[order](t, a.setStatus(t, o.ID, "CANCELLED", c.Restaurants[0].Token), http.StatusOK)
	if s := scan[string](t, a, `SELECT status FROM offers WHERE order_id = $1`, o.ID); s != "REVOKED" {
		t.Errorf("the offer is %s", s)
	}
	if n := scan[int](t, a, `SELECT load FROM riders WHERE id = $1`, rider); n != 0 {
		t.Errorf("load is %d", n)
	}
	a.assertInvariants(t)
}

// Cancel, READY and the dispatch workers all go for the same order. The
// restaurant may cancel before and after READY, so every order must end up
// CANCELLED, whatever came first, with no live offer and no slot still taken.
func TestCancelRacingReady(t *testing.T) {
	a := newAPIWith(t, options{offerTTL: 500 * time.Millisecond})
	c := a.city(t, 10, 1, 1)
	restaurant := c.Restaurants[0]
	ctx, stop := context.WithCancel(t.Context())
	var dispatching sync.WaitGroup
	dispatching.Go(func() { a.dispatcher.Run(ctx) })
	defer dispatching.Wait()
	defer stop()

	const rounds, atOnce = 200, 8
	var readyFirst, cancelFirst atomic.Int64
	next := make(chan int)
	var wg sync.WaitGroup
	for range atOnce {
		wg.Go(func() {
			for round := range next {
				id := a.raceOrder(t, c.Customers[0].ID, restaurant.ID)
				if id == uuid.Nil {
					continue
				}
				inParallel(2, func(who int) {
					if who == 0 {
						time.Sleep(rand.N(2 * time.Millisecond)) //nolint:gosec // jitter
						switch rec := a.setStatus(t, id, "READY", restaurant.Token); rec.Code {
						case http.StatusOK:
							readyFirst.Add(1)
						case http.StatusConflict:
							cancelFirst.Add(1)
						default:
							t.Errorf("READY: %d %s", rec.Code, rec.Body)
						}
						return
					}
					if round%4 == 0 {
						// On a slow machine a random moment is always too early to meet an offer.
						a.waitForAnyOffer(t, id)
					} else {
						time.Sleep(rand.N(15 * time.Millisecond)) //nolint:gosec // as above
					}
					if rec := a.setStatus(t, id, "CANCELLED", restaurant.Token); rec.Code != http.StatusOK {
						t.Errorf("CANCELLED: %d %s", rec.Code, rec.Body)
					}
				})
			}
		})
	}
	for round := range rounds {
		next <- round
	}
	close(next)
	wg.Wait()

	if n := scan[int](t, a, `SELECT count(*) FROM orders WHERE status = 'CANCELLED' AND payment_status = 'REFUND_DUE'`); n != rounds {
		t.Errorf("%d orders are cancelled, want %d", n, rounds)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM offers WHERE status IN ('PENDING', 'ACCEPTED')`); n != 0 {
		t.Errorf("%d cancelled orders still have a live offer", n)
	}
	if n := scan[int](t, a, `SELECT sum(load)::int FROM riders`); n != 0 {
		t.Errorf("%d slots leaked", n)
	}
	a.assertInvariants(t)

	for deadline := time.Now().Add(10 * time.Second); scan[int](t, a, `SELECT count(*) FROM dispatch_jobs`) > 0; {
		if time.Now().After(deadline) {
			t.Fatal("the workers left jobs of cancelled orders behind")
		}
		time.Sleep(20 * time.Millisecond)
	}
	revoked := scan[int](t, a, `SELECT count(*) FROM offers WHERE status = 'REVOKED'`)
	t.Logf("READY won %d, cancel won %d, offers revoked %d", readyFirst.Load(), cancelFirst.Load(), revoked)
	if revoked == 0 {
		t.Error("no round had an offer to revoke, so this run proves nothing")
	}
}

// waitForAnyOffer waits until the order has been offered to somebody. It may run in
// any goroutine.
func (a *api) waitForAnyOffer(t *testing.T, order uuid.UUID) {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		var offered bool
		err := a.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM offers WHERE order_id = $1)`, order).Scan(&offered)
		if err != nil {
			t.Errorf("look for an offer: %v", err)
			return
		}
		if offered {
			return
		}
	}
	t.Errorf("order %s was not offered to anybody within 10s", order)
}

// raceOrder creates a paid, accepted order. It may run in any goroutine.
func (a *api) raceOrder(t *testing.T, customer, restaurant uuid.UUID) uuid.UUID {
	var id uuid.UUID
	err := a.pool.QueryRow(t.Context(), `
		INSERT INTO orders (customer_id, restaurant_id, status, payment_status, items, total,
		                    pickup_lat, pickup_lng, drop_lat, drop_lng, idempotency_key, request_hash)
		VALUES ($1, $2, 'ACCEPTED', 'PAID', '[]', 240, 12.97, 77.59, 12.98, 77.6, gen_random_uuid()::text, '')
		RETURNING id`, customer, restaurant).Scan(&id)
	if err != nil {
		t.Errorf("insert order: %v", err)
	}
	return id
}
