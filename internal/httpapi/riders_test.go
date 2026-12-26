package httpapi_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

func (a *api) ping(t *testing.T, rider actor, body string) *httptest.ResponseRecorder {
	return a.do(t, "POST", "/api/riders/"+rider.ID.String()+"/location", body, rider.Token)
}

func TestPing(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	rider := actor{ID: uuid.New()}
	rider.Token = a.token(t, rider.ID, auth.Rider)

	for name, body := range map[string]string{
		"short names":     `{"lat":12.97,"lng":77.59}`,
		"long names":      `{"latitude":12.97,"longitude":77.59}`,
		"numbers as text": `{"lat":"12.97","lng":"77.59"}`,
		"lon":             `{"lat":12.97,"lon":77.59}`,
		"unknown fields":  `{"lat":12.97,"lng":77.59,"ts":1,"rider_id":"someone else"}`,
	} {
		t.Run(name, func(t *testing.T) {
			decode[map[string]any](t, a.ping(t, rider, body), http.StatusOK)
			found, _, err := a.store.Nearest(t.Context(), geo.Point{Lat: 12.97, Lng: 77.59}, 100, 10)
			if err != nil || len(found) != 1 || found[0].ID != rider.ID || found[0].Seeded {
				t.Errorf("found %+v, %v", found, err)
			}
		})
	}
	for name, tt := range map[string]struct {
		body   string
		fields []string
	}{
		"empty":            {`{}`, []string{"lat", "lng"}},
		"half":             {`{"lat":1}`, []string{"lng"}},
		"off the map":      {`{"lat":91,"lng":181}`, []string{"lat", "lng"}},
		"beyond Redis GEO": {`{"lat":85.06,"lng":1}`, []string{"lat"}},
		"far south":        {`{"lat":-85.06,"lng":1}`, []string{"lat"}},
		"a word":           {`{"lat":"north","lng":77.59}`, []string{"lat"}},
		"null as text":     {`{"lat":"null","lng":77.59}`, []string{"lat"}},
		"NaN":              {`{"lat":"NaN","lng":"Inf"}`, []string{"lat", "lng"}},
	} {
		t.Run(name, func(t *testing.T) {
			assertFields(t, assertError(t, a.ping(t, rider, tt.body), http.StatusBadRequest, "VALIDATION_FAILED"), tt.fields...)
		})
	}
	t.Run("the edge of Redis GEO", func(t *testing.T) {
		decode[map[string]any](t, a.ping(t, rider, `{"lat":85.05,"lng":180}`), http.StatusOK)
	})
}

func TestWhoMayPing(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	id := uuid.New()
	path, body := "/api/riders/"+id.String()+"/location", `{"lat":1,"lng":1}`
	assertError(t, a.do(t, "POST", path, body, ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertError(t, a.do(t, "POST", path, body, a.token(t, uuid.New(), auth.Rider)), http.StatusForbidden, "NOT_YOURS")
	// Their own id, but not a rider: they must not appear on the map.
	assertError(t, a.do(t, "POST", path, body, a.token(t, id, auth.Customer)), http.StatusForbidden, "FORBIDDEN")
	decode[map[string]any](t, a.do(t, "POST", path, body, a.token(t, uuid.New(), auth.Admin)), http.StatusOK)
}

func TestPingNeverTouchesPostgres(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	rider := actor{ID: uuid.New()}
	rider.Token = a.token(t, rider.ID, auth.Rider)
	a.pool.Close()
	decode[map[string]any](t, a.ping(t, rider, `{"lat":1,"lng":1}`), http.StatusOK)
}

// redisProxy stands between the app and Redis, and can cut it off.
type redisProxy struct {
	server, addr string
	hang         atomic.Bool
	mu           sync.Mutex
	ln           net.Listener
	open         []net.Conn
}

func newRedisProxy(t *testing.T, server string) *redisProxy {
	t.Helper()
	ln := newListener(t)
	p := &redisProxy{server: server, addr: ln.Addr().String()}
	t.Cleanup(p.down)
	p.serve(ln)
	return p
}

func (p *redisProxy) serve(ln net.Listener) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ln = ln
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			to, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", p.server)
			if err != nil {
				_ = from.Close()
				return
			}
			p.mu.Lock()
			if p.ln != ln { // cut off in the meantime
				_, _ = from.Close(), to.Close()
			}
			p.open = append(p.open, from, to)
			p.mu.Unlock()
			for _, pair := range [][2]net.Conn{{from, to}, {to, from}} {
				go func() {
					_, _ = io.Copy(writer(func(b []byte) (int, error) {
						if p.hang.Load() {
							return len(b), nil // swallowed: the other side waits for ever
						}
						return pair[1].Write(b)
					}), pair[0])
				}()
			}
		}
	}()
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }

func (p *redisProxy) down() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ln != nil {
		_ = p.ln.Close()
	}
	for _, c := range p.open {
		_ = c.Close()
	}
	p.ln, p.open = nil, nil
}

// up lets the app reach Redis again, at the same address.
func (p *redisProxy) up(t *testing.T) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", p.addr)
	if err != nil {
		t.Fatal(err)
	}
	p.serve(ln)
}

func TestPingWithoutRedisIs503(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(*redisProxy){
		"down":    (*redisProxy).down,
		"hanging": func(p *redisProxy) { p.hang.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var proxy *redisProxy
			a := newAPIWith(t, options{redisVia: func(server string) string {
				proxy = newRedisProxy(t, server)
				return proxy.addr
			}})
			rider := actor{ID: uuid.New()}
			rider.Token = a.token(t, rider.ID, auth.Rider)
			decode[map[string]any](t, a.ping(t, rider, `{"lat":1,"lng":1}`), http.StatusOK)

			fail(proxy)
			start := time.Now()
			assertError(t, a.ping(t, rider, `{"lat":1,"lng":1}`), http.StatusServiceUnavailable, "LOCATION_STORE_UNAVAILABLE")
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("the rider waited %v for it", took)
			}
			assertError(t, a.do(t, "POST", "/api/eval/actors", `{"riders":1,"near":{"lat":1,"lng":1}}`, ""),
				http.StatusServiceUnavailable, "LOCATION_STORE_UNAVAILABLE")
		})
	}
}

func TestEvalRidersArePlacedNearby(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 60, 0, 0)
	found, _, err := a.store.Nearest(t.Context(), geo.Point{Lat: 12.9716, Lng: 77.5946}, 1010, 100)
	if err != nil {
		t.Fatal(err)
	}
	placed := map[uuid.UUID]bool{}
	for _, f := range found {
		if !f.Seeded {
			t.Errorf("%s counts as a rider who pinged", f.ID)
		}
		placed[f.ID] = true
	}
	for _, r := range c.Riders {
		if !placed[r.ID] {
			t.Errorf("rider %s is not within 1 km of near", r.ID)
		}
	}
	decode[map[string]any](t, a.ping(t, c.Riders[0], `{"lat":12.9716,"lng":77.5946}`), http.StatusOK)
	found, _, err = a.store.Nearest(t.Context(), geo.Point{Lat: 12.9716, Lng: 77.5946}, 10, 1)
	if err != nil || len(found) != 1 || found[0].ID != c.Riders[0].ID || found[0].Seeded {
		t.Errorf("after a ping: %+v, %v", found, err)
	}
}

type offer struct {
	OfferID   uuid.UUID `json:"offer_id"`
	OrderID   uuid.UUID `json:"order_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (a *api) offers(t *testing.T, rider actor) []offer {
	t.Helper()
	rec := a.do(t, "GET", "/api/riders/"+rider.ID.String()+"/offers", "", rider.Token)
	return decode[struct{ Offers []offer }](t, rec, http.StatusOK).Offers
}

func (a *api) answer(t *testing.T, rider actor, id uuid.UUID, answer string) *httptest.ResponseRecorder {
	return a.do(t, "POST", "/api/riders/"+rider.ID.String()+"/offers/"+id.String()+"/"+answer, "", rider.Token)
}

// offered makes an order READY and dispatches it to the only rider who is
// online, nearest first when there are several.
func (a *api) offered(t *testing.T, c city, rider actor) offer {
	t.Helper()
	id := a.raceOrder(t, c.Customers[0].ID, c.Restaurants[0].ID)
	decode[order](t, a.setStatus(t, id, "READY", c.Restaurants[0].Token), http.StatusOK)
	a.dispatchOnce(t)
	for _, o := range a.offers(t, rider) {
		if o.OrderID == id {
			return o
		}
	}
	t.Fatalf("rider %s did not get order %s", rider.ID, id)
	return offer{}
}

func (a *api) dispatchOnce(t *testing.T) {
	t.Helper()
	if worked, err := a.dispatcher.RunOnce(t.Context()); err != nil || !worked {
		t.Fatalf("dispatch: %t, %v", worked, err)
	}
}

// pingFrom places riders in a row north of the restaurants of raceOrder, so that
// the first is the nearest.
func (a *api) pingFrom(t *testing.T, riders ...actor) {
	t.Helper()
	for i, r := range riders {
		decode[map[string]any](t, a.ping(t, r, fmt.Sprintf(`{"lat":%f,"lng":77.59}`, 12.97+float64(i+1)*0.002)), http.StatusOK)
	}
}

func (a *api) load(t *testing.T, rider actor) int {
	t.Helper()
	return scan[int](t, a, `SELECT load FROM riders WHERE id = $1`, rider.ID)
}

func (a *api) timeline(t *testing.T, id uuid.UUID) string {
	t.Helper()
	return scan[string](t, a, `SELECT string_agg(concat_ws('/', type, to_status, actor_role), ' ' ORDER BY id) FROM order_events WHERE order_id = $1`, id)
}

// The brief fixes offers, offer_id and order_id.
func TestOffersShape(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 2, 1, 1)
	path := "/api/riders/" + c.Riders[0].ID.String() + "/offers"
	if got := a.do(t, "GET", path, "", c.Riders[0].Token).Body.String(); got != `{"offers":[]}`+"\n" {
		t.Errorf("no offers: %s", got)
	}
	a.pingFrom(t, c.Riders...)
	made := a.offered(t, c, c.Riders[0])
	body := decode[map[string][]map[string]any](t, a.do(t, "GET", path, "", c.Riders[0].Token), http.StatusOK)
	if len(body) != 1 || len(body["offers"]) != 1 {
		t.Fatalf("got %v", body)
	}
	got := body["offers"][0]
	for _, key := range []string{"offer_id", "order_id", "expires_at", "distance_m", "pickup", "dropoff", "restaurant_name"} {
		if got[key] == nil {
			t.Errorf("%s is missing in %v", key, got)
		}
	}
	if d, _ := got["distance_m"].(float64); d < 215 || d > 230 {
		t.Errorf("distance is %v, want about 223 m", d)
	}
	if left := time.Until(made.ExpiresAt); left < 25*time.Second || left > 35*time.Second {
		t.Errorf("%v left to accept, want about 30s", left)
	}

	assertError(t, a.do(t, "GET", path, "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertError(t, a.do(t, "GET", path, "", c.Riders[1].Token), http.StatusForbidden, "NOT_YOURS")
	assertError(t, a.do(t, "GET", path, "", c.Customers[0].Token), http.StatusForbidden, "FORBIDDEN")
	decode[map[string]any](t, a.do(t, "GET", path, "", a.token(t, uuid.New(), auth.Admin)), http.StatusOK)
}

func TestAcceptAndDeliver(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 2, 1, 1)
	rider, other := c.Riders[0], c.Riders[1]
	a.pingFrom(t, rider, other)
	o := a.offered(t, c, rider)

	assertError(t, a.answer(t, other, o.OfferID, "accept"), http.StatusNotFound, "OFFER_NOT_FOUND")
	assertError(t, a.answer(t, rider, uuid.New(), "accept"), http.StatusNotFound, "OFFER_NOT_FOUND")
	assertError(t, a.do(t, "POST", "/api/riders/"+rider.ID.String()+"/offers/1/accept", "", rider.Token), http.StatusNotFound, "OFFER_NOT_FOUND")
	assertError(t, a.do(t, "POST", "/api/riders/"+rider.ID.String()+"/offers/"+o.OfferID.String()+"/accept", "", other.Token), http.StatusForbidden, "NOT_YOURS")
	assertError(t, a.setStatus(t, o.OrderID, "PICKED_UP", rider.Token), http.StatusForbidden, "NOT_YOURS") // not accepted yet

	// Phones retry: every answer is the same, and it happens once.
	const taps = 10
	answers := make([]*httptest.ResponseRecorder, taps)
	inParallel(taps, func(i int) { answers[i] = a.answer(t, rider, o.OfferID, "accept") })
	for _, rec := range answers {
		if rec.Code != http.StatusOK || rec.Body.String() != answers[0].Body.String() {
			t.Errorf("got %d %s, want the same as %s", rec.Code, rec.Body, answers[0].Body)
		}
	}
	if load := a.load(t, rider); load != 1 {
		t.Errorf("load is %d after accepting, want the slot of the offer", load)
	}
	if left := a.offers(t, rider); len(left) != 0 {
		t.Errorf("still offered: %v", left)
	}
	assertError(t, a.answer(t, rider, o.OfferID, "decline"), http.StatusConflict, "OFFER_NOT_AVAILABLE")

	for _, status := range []string{"PICKED_UP", "DELIVERED"} {
		decode[order](t, a.setStatus(t, o.OrderID, status, rider.Token), http.StatusOK)
	}
	if load := a.load(t, rider); load != 0 {
		t.Errorf("load is %d after delivery", load)
	}
	decode[map[string]any](t, a.answer(t, rider, o.OfferID, "accept"), http.StatusOK) // a very late retry
	if got, want := a.timeline(t, o.OrderID), "status/READY/restaurant rider_assigned/rider status/PICKED_UP/rider status/DELIVERED/rider"; got != want {
		t.Errorf("timeline is\n%s, want\n%s", got, want)
	}
	a.assertInvariants(t)
}

func TestDecline(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 2, 1, 1)
	first, second := c.Riders[0], c.Riders[1]
	a.pingFrom(t, first, second)
	o := a.offered(t, c, first)

	for range 2 { // the second is a retry
		decode[map[string]any](t, a.answer(t, first, o.OfferID, "decline"), http.StatusOK)
	}
	if load := a.load(t, first); load != 0 {
		t.Errorf("load is %d after declining", load)
	}
	assertError(t, a.answer(t, first, o.OfferID, "accept"), http.StatusConflict, "OFFER_NOT_AVAILABLE")

	a.dispatchOnce(t) // due at once
	next := a.offers(t, second)
	if len(next) != 1 || next[0].OrderID != o.OrderID {
		t.Fatalf("the next rider has %v", next)
	}
	decode[map[string]any](t, a.answer(t, second, next[0].OfferID, "accept"), http.StatusOK)
	if got, want := a.timeline(t, o.OrderID), "status/READY/restaurant offer_declined/rider rider_assigned/rider"; got != want {
		t.Errorf("timeline is\n%s, want\n%s", got, want)
	}
	a.assertInvariants(t)
}

func TestAnswerAfterCancel(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	rider, restaurant := c.Riders[0], c.Restaurants[0].Token
	for _, acceptFirst := range []bool{false, true} {
		o := a.offered(t, c, rider)
		if acceptFirst {
			decode[map[string]any](t, a.answer(t, rider, o.OfferID, "accept"), http.StatusOK)
		}
		decode[order](t, a.setStatus(t, o.OrderID, "CANCELLED", restaurant), http.StatusOK)
		assertError(t, a.answer(t, rider, o.OfferID, "accept"), http.StatusConflict, "OFFER_NOT_AVAILABLE")
		if acceptFirst {
			assertError(t, a.setStatus(t, o.OrderID, "PICKED_UP", rider.Token), http.StatusConflict, "ILLEGAL_TRANSITION")
		}
		if load := a.load(t, rider); load != 0 {
			t.Errorf("load is %d after the cancellation", load)
		}
		if left := a.offers(t, rider); len(left) != 0 {
			t.Errorf("still offered: %v", left)
		}
	}
	a.assertInvariants(t)
}

func TestAnswerAfterTheDeadline(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{offerTTL: 300 * time.Millisecond})
	c := a.city(t, 1, 1, 1)
	rider := c.Riders[0]
	o := a.offered(t, c, rider)
	a.exec(t, `SELECT pg_sleep_until(expires_at) FROM offers WHERE id = $1`, o.OfferID)

	refused := func(when string) {
		t.Helper()
		for _, answer := range []string{"accept", "decline"} {
			assertError(t, a.answer(t, rider, o.OfferID, answer), http.StatusConflict, "OFFER_EXPIRED")
		}
		if left := a.offers(t, rider); len(left) != 0 {
			t.Errorf("%s: still offered: %v", when, left)
		}
	}
	refused("before a worker expires it")
	if load := a.load(t, rider); load != 1 {
		t.Errorf("load is %d, but only the worker may release the slot", load)
	}
	a.dispatchOnce(t)
	refused("after")
	if load := a.load(t, rider); load != 0 {
		t.Errorf("load is %d after the expiry", load)
	}
	a.assertInvariants(t)
}

// The rider and everybody who may see the order learn which other order it goes with.
func TestBatchedOrderNamesTheOther(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	rider := c.Riders[0]
	a.pingFrom(t, rider)
	batchedWith := func(rec *httptest.ResponseRecorder, list string) any {
		t.Helper()
		body := decode[map[string]any](t, rec, http.StatusOK)
		if list != "" {
			body = body[list].([]any)[0].(map[string]any)
		}
		got, present := body["batched_with"]
		if !present {
			t.Errorf("batched_with is missing in %v", body)
		}
		return got
	}
	offers := func() *httptest.ResponseRecorder {
		return a.do(t, "GET", "/api/riders/"+rider.ID.String()+"/offers", "", rider.Token)
	}
	first := a.offered(t, c, rider)
	if got := batchedWith(offers(), "offers"); got != nil {
		t.Errorf("the first offer is batched with %v", got)
	}
	decode[any](t, a.answer(t, rider, first.OfferID, "accept"), http.StatusOK)
	second := a.offered(t, c, rider)
	want := first.OrderID.String()
	if got := batchedWith(offers(), "offers"); got != want {
		t.Errorf("the second offer is batched with %v, want %s", got, want)
	}
	path := "/api/orders/" + second.OrderID.String()
	if got := batchedWith(a.do(t, "GET", path, "", c.Customers[0].Token), ""); got != nil {
		t.Errorf("nobody has accepted it, but it is batched with %v", got)
	}
	decode[any](t, a.answer(t, rider, second.OfferID, "accept"), http.StatusOK)
	for what, rec := range map[string]*httptest.ResponseRecorder{
		"GET":    a.do(t, "GET", path, "", c.Customers[0].Token),
		"status": a.setStatus(t, second.OrderID, "PICKED_UP", rider.Token),
	} {
		if got := batchedWith(rec, ""); got != want {
			t.Errorf("%s: batched with %v, want %s", what, got, want)
		}
	}
	if got := batchedWith(a.do(t, "GET", "/api/orders?limit=1", "", rider.Token), "orders"); got != want {
		t.Errorf("list: batched with %v, want %s", got, want)
	}
	a.assertInvariants(t)
}
