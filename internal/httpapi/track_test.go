package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/logging"
)

// serve runs the router behind the real server, with its time limits, and the hub.
// stop does what a signal does, and returns when the server has stopped.
func (a *api) serve(t *testing.T) (base string, stop func()) {
	t.Helper()
	ln := newListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { a.hub.Run(ctx) })
	running.Go(func() {
		if err := httpapi.Serve(ctx, ln, a.router, 15*time.Second); err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	stop = sync.OnceFunc(func() { cancel(); running.Wait() })
	t.Cleanup(stop)
	return "http://" + ln.Addr().String(), stop
}

type rider struct {
	ID        uuid.UUID  `json:"id"`
	Lat       *float64   `json:"lat"`
	Lng       *float64   `json:"lng"`
	UpdatedAt *time.Time `json:"updated_at"`
	Stale     bool       `json:"stale"`
}

type live struct {
	Rider      *rider     `json:"rider"`
	ETASeconds *int       `json:"eta_seconds"`
	ETAAt      *time.Time `json:"eta_at"`
}

type trackEvent struct {
	name    string
	at      time.Time
	Type    string    `json:"type"`
	OrderID uuid.UUID `json:"order_id"`
	Status  string    `json:"status"`

	RiderName   *string `json:"rider_name"`
	StopsBefore *int    `json:"stops_before"`
	live
	steps
}

// stream is one follower. events is closed when the server ends the stream.
type stream struct {
	t      *testing.T
	res    *http.Response
	events chan trackEvent
	beats  atomic.Int32
	leave  context.CancelFunc
}

// follow connects like EventSource does. It may run in any goroutine, and returns
// nil when it failed.
func follow(t *testing.T, client *http.Client, base string, order uuid.UUID, token string) *stream {
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/api/orders/%s/track?access_token=%s", base, order, token), nil)
	if err != nil {
		t.Error(err)
		cancel()
		return nil
	}
	res, err := client.Do(req) //nolint:bodyclose // read closes it
	if err != nil {
		t.Error(err)
		cancel()
		return nil
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("got %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	s := &stream{t: t, res: res, events: make(chan trackEvent, 10_000), leave: cancel}
	go s.read()
	return s
}

func (s *stream) read() {
	defer close(s.events)
	defer func() { _ = s.res.Body.Close() }()
	var e trackEvent
	for lines := bufio.NewScanner(s.res.Body); lines.Scan(); {
		switch line := lines.Text(); {
		case line == ": ping":
			s.beats.Add(1)
		case strings.HasPrefix(line, "event: "):
			e = trackEvent{name: line[len("event: "):], at: time.Now()}
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(line[len("data: "):]), &e); err != nil || e.Type != e.name {
				s.t.Errorf("bad event %s: %v, %s", e.name, err, line)
			}
			s.events <- e
		}
	}
}

// next returns the first event that match accepts, and skips those before it.
func (s *stream) next(what string, atMost time.Duration, match func(trackEvent) bool) trackEvent {
	s.t.Helper()
	timeout := time.After(atMost)
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				s.t.Fatalf("the stream ended before %s", what)
			}
			if match(e) {
				return e
			}
		case <-timeout:
			s.t.Fatalf("no %s within %v", what, atMost)
		}
	}
}

func (s *stream) nextStatus(status string, atMost time.Duration) trackEvent {
	s.t.Helper()
	return s.next(status, atMost, func(e trackEvent) bool {
		return e.Status == status && (e.Type == "status" || e.Type == "snapshot")
	})
}

func (s *stream) nextOf(kind string) trackEvent {
	s.t.Helper()
	return s.next(kind, 3*time.Second, func(e trackEvent) bool { return e.Type == kind })
}

func (a *api) pingAt(t *testing.T, r actor, lat float64) {
	t.Helper()
	decode[map[string]any](t, a.ping(t, r, fmt.Sprintf(`{"lat":%f,"lng":77.59}`, lat)), http.StatusOK)
}

// accept makes the rider accept order, which must be READY and next in the queue.
func (a *api) accept(t *testing.T, r actor, order uuid.UUID) {
	t.Helper()
	a.dispatchOnce(t)
	for _, o := range a.offers(t, r) {
		if o.OrderID == order {
			decode[map[string]any](t, a.answer(t, r, o.OfferID, "accept"), http.StatusOK)
			return
		}
	}
	t.Fatal("the rider was not offered the order")
}

func TestFollowAnOrderFromPlacedToDelivered(t *testing.T) {
	t.Parallel()
	for _, hurry := range []bool{false, true} { // hurry: nobody waits for an event
		t.Run(fmt.Sprintf("hurry %t", hurry), func(t *testing.T) {
			t.Parallel()
			a := newAPI(t)
			base, _ := a.serve(t)
			c := a.city(t, 1, 1, 1)
			o, r := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID), c.Riders[0]
			a.pingAt(t, r, 12.96)
			s := follow(t, http.DefaultClient, base, o.ID, c.Customers[0].Token)
			var log []trackEvent
			see := func(kind, status string) {
				t.Helper()
				if !hurry {
					s.next(kind+" "+status, 3*time.Second, func(e trackEvent) bool {
						log = append(log, e)
						return e.Type == kind && e.Status == status
					})
				}
			}
			first := s.nextOf("snapshot")
			log = append(log, first)
			if first.Status != "PLACED" || first.Rider != nil || first.ETASeconds == nil || first.OrderID != o.ID {
				t.Errorf("the snapshot is %+v", first)
			}
			a.pay(t, uuid.NewString(), o, http.StatusOK)
			see("status", "ACCEPTED")
			decode[order](t, a.setStatus(t, o.ID, "READY", c.Restaurants[0].Token), http.StatusOK)
			see("status", "READY")
			a.accept(t, r, o.ID)
			see("rider_assigned", "READY")
			a.pingAt(t, r, 12.965)
			see("location", "READY")
			decode[order](t, a.setStatus(t, o.ID, "PICKED_UP", r.Token), http.StatusOK)
			see("status", "PICKED_UP")
			for i := range 3 {
				a.pingAt(t, r, 12.97+float64(i)*0.003)
				see("location", "PICKED_UP")
			}
			decode[order](t, a.setStatus(t, o.ID, "DELIVERED", r.Token), http.StatusOK)
			for ended := false; !ended; {
				select {
				case e, ok := <-s.events:
					if ended = !ok; ok {
						log = append(log, e)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("the stream goes on after the delivery")
				}
			}

			var steps []string
			locations := map[string]int{}
			for _, e := range log {
				switch e.Type {
				case "location":
					locations[e.Status]++
				case "eta":
				default:
					steps = append(steps, e.Type+"/"+e.Status)
				}
				if assigned := slices.Contains(steps, "rider_assigned/READY"); (e.Rider != nil) != assigned {
					t.Errorf("rider in %+v", e)
				}
				if e.ETASeconds == nil || e.ETAAt == nil || *e.ETASeconds < 0 {
					t.Errorf("no good ETA in %+v", e)
				}
			}
			want := "snapshot/PLACED status/ACCEPTED status/READY rider_assigned/READY status/PICKED_UP status/DELIVERED"
			if got := strings.Join(steps, " "); got != want {
				t.Errorf("got\n%s, want\n%s", got, want)
			}
			if !hurry && (locations["READY"] == 0 || locations["PICKED_UP"] < 3) {
				t.Errorf("location events by status: %v", locations)
			}
			if last := log[len(log)-1]; last.Status != "DELIVERED" || *last.ETASeconds != 0 {
				t.Errorf("the last event is %+v", last)
			}
		})
	}
}

// Longer than both time limits of the server, with nothing to say.
func TestStreamOutlivesTheTimeLimits(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	base, _ := a.serve(t)
	c := a.city(t, 0, 1, 1)
	o := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	s := follow(t, http.DefaultClient, base, o.ID, c.Customers[0].Token)
	if cache, buffering := s.res.Header.Get("Cache-Control"), s.res.Header.Get("X-Accel-Buffering"); cache != "no-store" || buffering != "no" {
		t.Errorf("Cache-Control is %q, X-Accel-Buffering is %q", cache, buffering)
	}
	s.nextOf("snapshot")
	time.Sleep(60 * time.Second)
	if beats := s.beats.Load(); beats < 3 || beats > 4 {
		t.Errorf("%d heartbeats in 60s, want one every 15s", beats)
	}
	a.pay(t, uuid.NewString(), o, http.StatusOK)
	s.nextStatus("ACCEPTED", 3*time.Second)
}

func TestRedisGoneFor10Seconds(t *testing.T) {
	t.Parallel()
	var proxy *redisProxy
	a := newAPIWith(t, options{redisVia: func(server string) string {
		proxy = newRedisProxy(t, server)
		return proxy.addr
	}})
	base, _ := a.serve(t)
	c := a.city(t, 1, 1, 1)
	r := c.Riders[0]
	id := a.raceOrder(t, c.Customers[0].ID, c.Restaurants[0].ID)
	decode[order](t, a.setStatus(t, id, "READY", c.Restaurants[0].Token), http.StatusOK)
	a.pingAt(t, r, 12.96)
	a.accept(t, r, id)
	s := follow(t, http.DefaultClient, base, id, c.Customers[0].Token)
	if at := s.nextOf("snapshot"); at.Rider == nil || at.Rider.Lat == nil || *at.Rider.Lat != 12.96 {
		t.Fatalf("the snapshot is %+v", at)
	}

	proxy.down()
	down := time.Now()
	decode[order](t, a.setStatus(t, id, "PICKED_UP", r.Token), http.StatusOK) // can't be published
	seen := s.nextStatus("PICKED_UP", 8*time.Second)
	if seen.Rider == nil || seen.Rider.Lat == nil || *seen.Rider.Lat != 12.96 {
		t.Errorf("without Redis the rider's last position is gone: %+v", seen.Rider)
	}
	got := decode[live](t, a.do(t, "GET", "/api/orders/"+id.String(), "", c.Customers[0].Token), http.StatusOK)
	if got.Rider == nil || got.Rider.ID != r.ID || got.Rider.Lat != nil || !got.Rider.Stale || got.ETASeconds == nil {
		t.Errorf("GET without Redis: %+v, rider %+v", got, got.Rider)
	}
	time.Sleep(time.Until(down.Add(10 * time.Second)))
	proxy.up(t)

	// Pings reach the stream again, through the same connection of the hub.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if a.ping(t, r, `{"lat":12.975,"lng":77.59}`).Code == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pings still fail")
		}
	}
	s.next("location after the outage", 15*time.Second, func(e trackEvent) bool {
		return e.Type == "location" && *e.Rider.Lat == 12.975
	})
	decode[order](t, a.setStatus(t, id, "DELIVERED", r.Token), http.StatusOK)
	s.nextStatus("DELIVERED", 8*time.Second)
}

// carried puts n orders on their way, each with its own rider and customer.
func (a *api) carried(t *testing.T, n int) (orders []uuid.UUID, riders []uuid.UUID, tokens []string) {
	t.Helper()
	c := a.city(t, 0, 1, n)
	for i := range n {
		order, rider := a.orderAt(t, "PICKED_UP", "PAID", c.Customers[i].ID, c.Restaurants[0].ID)
		orders, riders, tokens = append(orders, order), append(riders, rider), append(tokens, c.Customers[i].Token)
	}
	return orders, riders, tokens
}

// silentReader follows an order and never reads what it gets.
func silentReader(t *testing.T, base string, order uuid.UUID, token string) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", strings.TrimPrefix(base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.(*net.TCPConn).SetReadBuffer(1)
	if _, err := fmt.Fprintf(conn, "GET /api/orders/%s/track HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\n\r\n", order, token); err != nil {
		t.Fatal(err)
	}
}

// flood pings as fast as it can, until the test ends or stop is called.
func (a *api) flood(t *testing.T, rider uuid.UUID) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ctx.Err() == nil; i++ {
			if err := a.store.Ping(ctx, rider, geo.Point{Lat: 12.97 + float64(i%1000)*1e-5, Lng: 77.59}); err != nil && ctx.Err() == nil {
				t.Errorf("ping: %v", err)
			}
		}
	})
	stop = sync.OnceFunc(func() { cancel(); wg.Wait() })
	t.Cleanup(stop)
	return stop
}

// Not parallel: it measures time.
func Test500ClientsOn100Orders(t *testing.T) {
	const orders, clients, rounds = 100, 500, 10
	a := newAPI(t)
	base, _ := a.serve(t)
	ids, riders, tokens := a.carried(t, orders+1)
	httpClient := &http.Client{Transport: &http.Transport{}}
	streams := make([]*stream, clients)
	const batch = 50 // macOS lets 128 connections wait to be accepted, and resets the rest
	for from := 0; from < clients; from += batch {
		inParallel(batch, func(i int) {
			i += from
			streams[i] = follow(t, httpClient, base, ids[i%orders], tokens[i%orders])
		})
	}
	if t.Failed() {
		t.FailNow()
	}
	for _, s := range streams {
		s.next("snapshot", 10*time.Second, func(e trackEvent) bool { return e.Type == "snapshot" })
	}
	// The last order has a client who never reads, and far more to say than fits
	// into the buffers of a connection. It shares the hub with all others.
	silentReader(t, base, ids[orders], tokens[orders])
	a.flood(t, riders[orders])

	sent := make([]map[float64]time.Time, orders) // by latitude
	for i := range sent {
		sent[i] = map[float64]time.Time{}
	}
	for round := range rounds {
		began := time.Now()
		for i := range orders {
			at := geo.Point{Lat: 12.97 + float64(round+1)*0.0005, Lng: 77.59}
			sent[i][at.Lat] = time.Now()
			if err := a.store.Ping(t.Context(), riders[i], at); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Until(began.Add(time.Second)))
	}
	time.Sleep(time.Second)

	var took []time.Duration
	for i, s := range streams {
		s.leave()
		for e := range s.events {
			if e.Type != "location" {
				continue
			}
			for lat, at := range sent[i%orders] {
				if diff := *e.Rider.Lat - lat; diff < 1e-9 && diff > -1e-9 {
					took = append(took, e.at.Sub(at))
				}
			}
		}
	}
	// Also not more: the feeds read their order again meanwhile, which is no news.
	if len(took) < clients*rounds*99/100 || len(took) > clients*rounds {
		t.Errorf("%d location events arrived, want %d", len(took), clients*rounds)
	}
	slices.Sort(took)
	p50, p95 := took[len(took)/2], took[len(took)*95/100]
	t.Logf("%d location events: p50 %v, p95 %v, max %v", len(took), p50, p95, took[len(took)-1])
	if p95 > 500*time.Millisecond {
		t.Errorf("p95 is %v, want at most 500ms", p95)
	}
}

// A client who stops reading may not keep a goroutine for ever.
func TestClientWhoNeverReadsIsCut(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	base, _ := a.serve(t)
	ids, riders, tokens := a.carried(t, 1)
	silentReader(t, base, ids[0], tokens[0])
	a.waitForChannels(t, 2)
	a.flood(t, riders[0])
	for deadline := time.Now().Add(40 * time.Second); a.channels(t) > 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the server still holds the stream")
		}
	}
}

// channels returns how many Redis channels the hub is subscribed to. The hub is
// the only one that subscribes under this test's prefix.
func (a *api) channels(t *testing.T) int {
	t.Helper()
	pattern := strings.TrimSuffix(a.store.OrderChannel(uuid.Nil), "order:"+uuid.Nil.String()) + "*"
	names, err := a.rdb.PubSubChannels(t.Context(), pattern).Result()
	if err != nil {
		t.Fatal(err)
	}
	return len(names)
}

func (a *api) waitForChannels(t *testing.T, want int) {
	t.Helper()
	got := -1
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got = a.channels(t); got == want {
			return
		}
	}
	t.Fatalf("%d Redis subscriptions, want %d", got, want)
}

// Not parallel: it counts goroutines.
func TestNothingIsLeftAfterClientsLeave(t *testing.T) {
	const orders, clients = 10, 50
	a := newAPI(t)
	base, _ := a.serve(t)
	ids, _, tokens := a.carried(t, orders)
	round := func() {
		transport := &http.Transport{}
		streams := make([]*stream, clients)
		for i := range streams {
			streams[i] = follow(t, &http.Client{Transport: transport}, base, ids[i%orders], tokens[i%orders])
		}
		for _, s := range streams {
			s.nextOf("snapshot")
		}
		a.waitForChannels(t, 2*orders) // each order and its rider once, however many clients
		for _, s := range streams {
			s.leave()
		}
		transport.CloseIdleConnections()
		a.waitForChannels(t, 0)
	}
	round()                 // opens the pools
	settled := func() int { // the lowest count within a second
		lowest := runtime.NumGoroutine()
		for range 20 {
			time.Sleep(50 * time.Millisecond)
			lowest = min(lowest, runtime.NumGoroutine())
		}
		return lowest
	}
	before := settled()
	for range 3 {
		round()
	}
	if after := settled(); after > before {
		stacks := make([]byte, 1<<20)
		t.Errorf("%d goroutines, before %d\n%s", after, before, stacks[:runtime.Stack(stacks, true)])
	}
}

func TestShutdownWith100OpenStreams(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	base, stop := a.serve(t)
	ids, riders, tokens := a.carried(t, 10)
	client := &http.Client{Transport: &http.Transport{}}
	streams := make([]*stream, 100)
	inParallel(len(streams), func(i int) { streams[i] = follow(t, client, base, ids[i%10], tokens[i%10]) })
	if t.Failed() {
		t.FailNow()
	}
	for _, s := range streams {
		s.nextOf("snapshot")
	}
	// One of them is stuck in a write when the signal comes.
	silentReader(t, base, ids[0], tokens[0])
	a.flood(t, riders[0])
	time.Sleep(2 * time.Second)

	start := time.Now()
	stop()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the shutdown took %v", took)
	}
	for _, s := range streams {
		for range s.events { //nolint:revive // it must end by itself
		}
	}
	// Somebody who connects in the last moment gets an answer, not a dead stream.
	assertError(t, a.do(t, "GET", "/api/orders/"+ids[1].String()+"/track", "", tokens[1]), http.StatusServiceUnavailable, "SHUTTING_DOWN")
}

func TestWhoMayFollow(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	base, _ := a.serve(t)
	c := a.city(t, 1, 2, 2)
	id, riderID := a.orderAt(t, "PICKED_UP", "PAID", c.Customers[0].ID, c.Restaurants[0].ID)
	track := "/api/orders/" + id.String() + "/track"

	for who, token := range map[string]string{
		"customer": c.Customers[0].Token, "restaurant": c.Restaurants[0].Token,
		"rider": a.token(t, riderID, auth.Rider), "admin": a.token(t, uuid.New(), auth.Admin),
	} {
		if s := follow(t, http.DefaultClient, base, id, token); s == nil || s.nextOf("snapshot").Status != "PICKED_UP" {
			t.Errorf("the %s can't follow", who)
		}
	}
	for _, other := range []actor{c.Customers[1], c.Restaurants[1], c.Riders[0]} {
		assertError(t, a.do(t, "GET", track, "", other.Token), http.StatusForbidden, "NOT_YOURS")
		assertError(t, a.do(t, "GET", track+"?access_token="+other.Token, "", ""), http.StatusForbidden, "NOT_YOURS")
		assertError(t, a.do(t, "GET", track+"?token="+other.Token, "", ""), http.StatusForbidden, "NOT_YOURS")
	}
	token := c.Customers[0].Token
	assertError(t, a.do(t, "GET", track, "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertError(t, a.do(t, "GET", track+"?access_token=", "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertError(t, a.do(t, "GET", track+"?access_token="+token+"x", "", ""), http.StatusUnauthorized, "INVALID_TOKEN")
	assertError(t, a.do(t, "GET", track+"?access_token="+token, "", "nonsense"), http.StatusUnauthorized, "INVALID_TOKEN") // the header wins
	assertError(t, a.do(t, "GET", "/api/orders/"+uuid.NewString()+"/track", "", token), http.StatusNotFound, "ORDER_NOT_FOUND")
	assertError(t, a.do(t, "GET", "/api/orders/1/track", "", token), http.StatusNotFound, "ORDER_NOT_FOUND")
}

func TestQueryTokenWorksNowhereElse(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	admin := a.token(t, uuid.New(), auth.Admin)
	open := []string{
		"POST /api/auth/register", "POST /api/auth/login", "POST /api/payments/webhook", "POST /api/eval/actors", "POST /api/eval/viewer",
		"GET /healthz", "GET /readyz",
	}
	checked := 0
	for _, route := range routes(t, a.router) {
		if slices.Contains(open, route) || route == "GET /api/orders/{id}/track" {
			continue
		}
		checked++
		method, path, _ := strings.Cut(route, " ")
		path = strings.NewReplacer("{id}", uuid.NewString(), "{offerId}", uuid.NewString()).Replace(path)
		rec := a.do(t, method, path+"?access_token="+admin+"&token="+admin, "{}", "")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: got %d with a token in the query", route, rec.Code)
		}
	}
	if checked < 8 {
		t.Errorf("checked only %d routes", checked)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Not parallel: it takes over the logger of the process.
func TestNoTokenInTheLogs(t *testing.T) {
	var logs lockedBuffer
	before := slog.Default()
	slog.SetDefault(logging.New(&logs, slog.LevelDebug))
	defer slog.SetDefault(before)

	a := newAPI(t)
	a.router.With(a.tokens.AuthenticateStream).Get("/test/leaky", func(_ http.ResponseWriter, r *http.Request) {
		slog.InfoContext(r.Context(), "a careless handler", "url", r.URL.String(), "uri", r.RequestURI)
		panic(r.URL.String())
	})
	base, stop := a.serve(t)
	ids, _, tokens := a.carried(t, 2)
	s := follow(t, http.DefaultClient, base, ids[0], tokens[0])
	s.nextOf("snapshot")
	for _, path := range []string{
		"/api/orders/" + ids[0].String() + "/track?access_token=" + tokens[1],                          // 403
		"/api/orders/" + ids[0].String() + "/track?access_token=" + tokens[0] + "x",                    // 401
		"/api/orders/" + ids[0].String() + "?access_token=" + tokens[0],                                // not on this route
		"/api/orders/" + ids[0].String() + "/track?token=" + tokens[1],                                 // 403
		"/api/orders/" + ids[0].String() + "/track/?access_token=" + tokens[1] + "&token=" + tokens[0], // 403
		"/api/orders/" + ids[0].String() + "?token=" + tokens[0],                                       // not on this route
		"/test/leaky?a=1&access_token=" + tokens[0] + "&token=" + tokens[1],
	} {
		req, err := http.NewRequestWithContext(t.Context(), "GET", base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	s.leave()
	stop()
	out := logs.String()
	for _, want := range []string{"/track", "a careless handler", "/test/leaky?a=1", `"panic"`} {
		if !strings.Contains(out, want) {
			t.Errorf("%s is not in the logs, so this test proves nothing", want)
		}
	}
	for _, token := range tokens {
		for _, part := range strings.Split(token, ".")[1:] { // the first part is the same in all of them
			if strings.Contains(out, part) {
				t.Errorf("a token is in the logs:\n%s", out)
			}
		}
	}
}

// Every writer that a middleware puts around the server's must pass on Flush, and
// Unwrap for the rest, or a stream would be held back or cut.
func TestMiddlewareSupportsStreams(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	wrappers := make(chan int, 1)
	a.router.Get("/test/stream", func(w http.ResponseWriter, _ *http.Request) {
		rc := http.NewResponseController(w)
		for name, err := range map[string]error{
			"SetReadDeadline": rc.SetReadDeadline(time.Time{}), "SetWriteDeadline": rc.SetWriteDeadline(time.Time{}), "Flush": rc.Flush(),
		} {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		n := 0
		for {
			if _, ok := w.(http.Flusher); !ok {
				t.Errorf("%T can't Flush", w)
			}
			inner, ok := w.(interface{ Unwrap() http.ResponseWriter })
			if !ok {
				break
			}
			w = inner.Unwrap()
			n++
		}
		if got := fmt.Sprintf("%T", w); got != "*http.response" {
			t.Errorf("unwrapping ends at %s, which has no Unwrap", got)
		}
		wrappers <- n
	})
	base, _ := a.serve(t)
	req, err := http.NewRequestWithContext(t.Context(), "GET", base+"/test/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if n := <-wrappers; n == 0 {
		t.Error("no middleware wraps the writer, so this test proves nothing")
	}
}

// Everything a customer can see is published, and once it is, Postgres has it.
func TestEveryChangeIsPublished(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{offerTTL: 300 * time.Millisecond})
	c := a.city(t, 1, 1, 1)
	customer, kitchen, r := c.Customers[0], c.Restaurants[0], c.Riders[0]
	a.pingAt(t, r, 12.971)
	o := a.newOrder(t, customer, kitchen.ID)
	ps := a.store.PubSub(t.Context())
	defer func() { _ = ps.Close() }()
	listen := func(id uuid.UUID) {
		t.Helper()
		if err := ps.Subscribe(t.Context(), a.store.OrderChannel(id)); err != nil {
			t.Fatal(err)
		}
		if _, err := ps.ReceiveTimeout(t.Context(), 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	published := func(what, query string) {
		t.Helper()
		if _, err := ps.ReceiveTimeout(t.Context(), 3*time.Second); err != nil {
			t.Fatalf("%s was not published: %v", what, err)
		}
		if !scan[bool](t, a, query, o.ID) {
			t.Errorf("%s was published before Postgres had it", what)
		}
	}
	silent := func(what string) {
		t.Helper()
		if m, err := ps.ReceiveTimeout(t.Context(), 200*time.Millisecond); err == nil {
			t.Errorf("%s was published: %v", what, m)
		}
	}
	status := func(want string) string {
		return `SELECT status = '` + want + `' FROM orders WHERE id = $1`
	}
	offerOf := func() uuid.UUID {
		t.Helper()
		if len(a.offers(t, r)) != 1 {
			t.Fatal("no offer")
		}
		return a.offers(t, r)[0].OfferID
	}
	// The same rider may be asked again at once.
	forget := func() {
		a.exec(t, `DELETE FROM offers WHERE order_id = $1`, o.ID)
		a.exec(t, `UPDATE dispatch_jobs SET run_at = clock_timestamp() WHERE order_id = $1`, o.ID)
	}

	listen(o.ID)
	event := uuid.NewString()
	assertError(t, a.setStatus(t, o.ID, "READY", kitchen.Token), http.StatusConflict, "ILLEGAL_TRANSITION")
	silent("a refused change")
	a.pay(t, event, o, http.StatusOK)
	published("the payment", status("ACCEPTED"))
	a.pay(t, event, o, http.StatusOK)
	silent("a repeated payment")
	decode[order](t, a.setStatus(t, o.ID, "READY", kitchen.Token), http.StatusOK)
	published("READY", status("READY"))

	a.dispatchOnce(t)
	silent("an offer, which customers can't see,")
	time.Sleep(400 * time.Millisecond)
	a.exec(t, `UPDATE dispatch_jobs SET run_at = clock_timestamp() WHERE order_id = $1`, o.ID)
	a.dispatchOnce(t)
	published("the expired offer", `SELECT EXISTS (SELECT 1 FROM offers WHERE order_id = $1 AND status = 'EXPIRED')`)

	forget()
	a.dispatchOnce(t)
	decode[map[string]any](t, a.answer(t, r, offerOf(), "decline"), http.StatusOK)
	published("the declined offer", `SELECT EXISTS (SELECT 1 FROM offers WHERE order_id = $1 AND status = 'DECLINED')`)

	forget()
	a.dispatchOnce(t)
	accepted := offerOf()
	decode[map[string]any](t, a.answer(t, r, accepted, "accept"), http.StatusOK)
	published("the assigned rider", `SELECT rider_id IS NOT NULL FROM orders WHERE id = $1`)
	decode[map[string]any](t, a.answer(t, r, accepted, "accept"), http.StatusOK)
	silent("a repeated accept")
	for _, next := range []string{"PICKED_UP", "DELIVERED"} {
		decode[order](t, a.setStatus(t, o.ID, next, r.Token), http.StatusOK)
		published(next, status(next))
	}

	o = a.newOrder(t, customer, kitchen.ID)
	listen(o.ID)
	decode[order](t, a.setStatus(t, o.ID, "CANCELLED", customer.Token), http.StatusOK)
	published("the cancellation", status("CANCELLED"))
}

func TestGetOrderShowsRiderAndETA(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	c := a.city(t, 1, 1, 1)
	customer, kitchen, r := c.Customers[0], c.Restaurants[0], c.Riders[0]
	type liveOrder struct {
		live
		Status     string     `json:"status"`
		AcceptedAt *time.Time `json:"accepted_at"`
		PromisedAt *time.Time `json:"promised_at"`
	}
	id := a.newOrder(t, customer, kitchen.ID).ID
	get := func() liveOrder {
		t.Helper()
		return decode[liveOrder](t, a.do(t, "GET", "/api/orders/"+id.String(), "", customer.Token), http.StatusOK)
	}
	placed := get()
	if placed.Rider != nil || placed.ETASeconds == nil || placed.ETAAt == nil || placed.PromisedAt != nil {
		t.Errorf("PLACED: %+v", placed)
	}
	a.exec(t, `UPDATE orders SET payment_status = 'PAID' WHERE id = $1`, id)
	decode[order](t, a.setStatus(t, id, "ACCEPTED", kitchen.Token), http.StatusOK)
	accepted := get()
	if accepted.PromisedAt == nil {
		t.Fatal("promised_at is not set")
	}
	// The ETA at the moment of ACCEPTED, and 5 minutes.
	promise := accepted.PromisedAt.Sub(*accepted.AcceptedAt) - 5*time.Minute
	if off := promise - time.Duration(*placed.ETASeconds)*time.Second; off.Abs() > time.Second {
		t.Errorf("promised %v after ACCEPTED, want the ETA of %ds", promise, *placed.ETASeconds)
	}
	decode[order](t, a.setStatus(t, id, "ACCEPTED", kitchen.Token), http.StatusOK) // the no-op

	a.exec(t, `UPDATE orders SET pickup_lat = 12.97, pickup_lng = 77.59 WHERE id = $1`, id)
	a.pingAt(t, r, 12.971)
	decode[order](t, a.setStatus(t, id, "READY", kitchen.Token), http.StatusOK)
	a.accept(t, r, id)
	assigned := get()
	if assigned.Rider == nil || assigned.Rider.ID != r.ID || assigned.Rider.Lat == nil || *assigned.Rider.Lat != 12.971 ||
		assigned.Rider.UpdatedAt == nil || assigned.Rider.Stale || assigned.ETASeconds == nil {
		t.Errorf("assigned: %+v, rider %+v", assigned, assigned.Rider)
	}
	for _, status := range []string{"PICKED_UP", "DELIVERED"} {
		decode[order](t, a.setStatus(t, id, status, r.Token), http.StatusOK)
	}
	delivered := get()
	if delivered.ETASeconds == nil || *delivered.ETASeconds != 0 || delivered.Rider.Lat != nil {
		t.Errorf("DELIVERED: %+v, rider %+v", delivered, delivered.Rider)
	}
	if !delivered.PromisedAt.Equal(*accepted.PromisedAt) {
		t.Errorf("the promise moved from %v to %v", accepted.PromisedAt, delivered.PromisedAt)
	}
}
