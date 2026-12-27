package track

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

const soon = 3 * time.Second

// Every restaurant is at 0 and every customer 3 km north of it.
func north(metres float64) geo.Point { return geo.Point{Lat: 12.97 + metres/111_195, Lng: 77.59} }

const dropAt = 3000

// fixture is a running hub whose clock stands still until a test moves it.
type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	store *riders.Store
	hub   *Hub

	mu  sync.Mutex
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, pool: testkit.Postgres(t), now: time.Now().UTC().Truncate(time.Second)}
	clock := func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	}
	f.store = riders.NewStore(testkit.Redis(t), testkit.RedisPrefix(), clock, time.Minute)
	f.hub = NewHub(f.pool, f.store, clock, 5000)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.hub.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return f
}

func (f *fixture) wait(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func scan[T any](f *fixture, sql string, args ...any) T {
	f.t.Helper()
	var v T
	if err := f.pool.QueryRow(f.t.Context(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

// change updates the order behind the hub's back, and says so in Redis.
func (f *fixture) change(order uuid.UUID, set string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), "UPDATE orders SET "+set+" WHERE id = $1", append([]any{order}, args...)...); err != nil {
		f.t.Fatal(err)
	}
	f.store.OrderChanged(f.t.Context(), order)
}

func (f *fixture) user(role string) uuid.UUID {
	f.t.Helper()
	return scan[uuid.UUID](f, `INSERT INTO users (role, name) VALUES ($1, 'X') RETURNING id`, role)
}

func (f *fixture) rider() uuid.UUID {
	f.t.Helper()
	return scan[uuid.UUID](f, `INSERT INTO riders (id, capacity) VALUES ($1, 5) RETURNING id`, f.user("rider"))
}

func (f *fixture) order(status string, rider *uuid.UUID) uuid.UUID {
	f.t.Helper()
	kitchen := scan[uuid.UUID](f, `INSERT INTO restaurants (id, lat, lng) VALUES ($1, $2, $3) RETURNING id`,
		f.user("restaurant"), north(0).Lat, north(0).Lng)
	return scan[uuid.UUID](f, `
		INSERT INTO orders (customer_id, restaurant_id, rider_id, status, payment_status, items, total,
		                    pickup_lat, pickup_lng, drop_lat, drop_lng, idempotency_key, request_hash)
		VALUES ($1, $2, $3, $4, 'PAID', '[]', 240, $5, $6, $7, $8, gen_random_uuid()::text, '') RETURNING id`,
		f.user("customer"), kitchen, rider, status, north(0).Lat, north(0).Lng, north(dropAt).Lat, north(dropAt).Lng)
}

func (f *fixture) ping(rider uuid.UUID, at geo.Point) {
	f.t.Helper()
	if err := f.store.Ping(f.t.Context(), rider, at); err != nil {
		f.t.Fatal(err)
	}
}

// follower is a client who reads everything.
type follower struct {
	*client
	t       *testing.T
	pending []payload
}

func (f *fixture) join(order uuid.UUID) *follower {
	f.t.Helper()
	c, leave, err := f.hub.join(order)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(leave)
	return &follower{client: c, t: f.t}
}

func decodeAll(t *testing.T, events [][]byte) (out []payload) {
	t.Helper()
	for _, e := range events {
		name, data, _ := strings.Cut(string(e), "\ndata: ")
		var p payload
		if err := json.Unmarshal([]byte(data), &p); err != nil {
			t.Fatalf("%v: %s", err, e)
		}
		if name != "event: "+p.Type || !strings.HasSuffix(data, "\n\n") {
			t.Errorf("not a well-formed event: %q", e)
		}
		out = append(out, p)
	}
	return out
}

// next returns the first event that match accepts, and skips those before it.
func (f *follower) next(what string, match func(payload) bool) payload {
	f.t.Helper()
	timeout := time.After(soon)
	for {
		for len(f.pending) > 0 {
			p := f.pending[0]
			f.pending = f.pending[1:]
			if match(p) {
				return p
			}
		}
		select {
		case <-f.ready:
			events, _ := f.take()
			f.pending = append(f.pending, decodeAll(f.t, events)...)
		case <-timeout:
			f.t.Fatalf("no %s within %v", what, soon)
		}
	}
}

func (f *follower) nextOf(kind string) payload {
	f.t.Helper()
	return f.next(kind+" event", func(p payload) bool { return p.Type == kind })
}

// ends waits until the stream is over, as the handler does: the last event and the
// end are two steps, and somebody fast sees the first without the second.
func (f *follower) ends() bool {
	timeout := time.After(soon)
	for {
		// Looked at before waiting: next may have used up the signal for both.
		if _, finished := f.take(); finished {
			return true
		}
		select {
		case <-f.ready:
		case <-timeout:
			return false
		}
	}
}

// A rider at a steady pace, seen through real pings, ping.lua and the hub.
func TestETAFallsSteadily(t *testing.T) {
	t.Parallel()
	for _, speed := range []float64{4, 6, 9} { // the smoothed speed starts at 5.5
		f := newFixture(t)
		rider := f.rider()
		c := f.join(f.order("PICKED_UP", &rider))
		c.nextOf(eventSnapshot)

		const every = 5 // seconds
		f.ping(rider, north(0))
		first := *c.nextOf(eventLocation).ETASeconds
		before, pings := first, 0
		for metres := speed * every; metres < dropAt; metres += speed * every {
			f.wait(every * time.Second)
			f.ping(rider, north(metres))
			now := *c.next("location at the new place", func(p payload) bool {
				return p.Type == eventLocation && math.Abs(*p.Rider.Lat-north(metres).Lat) < 1e-9
			}).ETASeconds
			pings++
			if now > before && pings > 10 { // by then the smoothed speed has settled
				t.Errorf("%g m/s: at %.0f m the ETA rose from %ds to %ds", speed, metres, before, now)
			}
			// In the last half minute the ETA falls by more than 30% simply because time
			// goes by. There it is compared with what the ping before said about now.
			expected := before
			if before <= 30 {
				expected = before - every
			}
			if jump := math.Abs(float64(now - expected)); jump > 0.3*float64(before) {
				t.Errorf("%g m/s: at %.0f m the ETA went from %ds to %ds", speed, metres, before, now)
			}
			before = now
		}
		if before > 10 || first < 300 {
			t.Errorf("%g m/s: the ETA went from %ds to %ds", speed, first, before)
		}
	}
}

// One read may find several steps. Each must be sent, once, as the order was then.
func TestEveryStepIsSent(t *testing.T) {
	t.Parallel()
	const accepted = "accepted_at = clock_timestamp()"
	const ready = accepted + ", ready_at = clock_timestamp()"
	tests := []struct {
		name, from, set, want string
		rider                 bool
	}{
		{"one", "PLACED", "status = 'ACCEPTED', " + accepted, "status/ACCEPTED", false},
		{"paid and ready at once", "PLACED", "status = 'READY', " + ready, "status/ACCEPTED status/READY", false},
		{"the whole way", "PLACED", "status = 'DELIVERED', rider_id = $2, delivered_at = clock_timestamp(), " + ready,
			"status/ACCEPTED status/READY rider_assigned/READY/rider status/PICKED_UP/rider status/DELIVERED/rider", true},
		{"assigned", "READY", "rider_id = $2", "rider_assigned/READY/rider", true},
		{"assigned and picked up", "READY", "rider_id = $2, status = 'PICKED_UP'", "rider_assigned/READY/rider status/PICKED_UP/rider", true},
		{"cancelled before the payment", "PLACED", "status = 'CANCELLED'", "status/CANCELLED", false},
		{"cancelled after two more steps", "PLACED", "status = 'CANCELLED', " + ready, "status/ACCEPTED status/READY status/CANCELLED", false},
		{"assigned and cancelled", "READY", "rider_id = $2, status = 'CANCELLED', " + ready, "rider_assigned/READY/rider status/CANCELLED/rider", true},
		{"nothing", "READY", "payment_status = 'PAID'", "", false},
	}
	f := newFixture(t)
	for _, tt := range tests {
		order := f.order(tt.from, nil)
		c := f.join(order)
		if first := c.nextOf(eventSnapshot); string(first.Status) != tt.from || first.Rider != nil {
			t.Errorf("%s: the snapshot is %+v", tt.name, first)
		}
		var args []any
		if tt.rider {
			args = append(args, f.rider())
		}
		f.change(order, tt.set, args...)
		var got []string
		for deadline := time.Now().Add(soon); time.Now().Before(deadline) && len(got) < len(strings.Fields(tt.want)); time.Sleep(5 * time.Millisecond) {
			events, _ := c.take()
			for _, p := range decodeAll(t, events) {
				if p.Type == eventLocation || p.Type == eventETA {
					continue
				}
				line := p.Type + "/" + string(p.Status)
				if p.Rider != nil {
					line += "/rider"
				}
				got = append(got, line)
			}
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%s: got\n%v, want\n%s", tt.name, got, tt.want)
		}
	}
}

// What waits for a slow reader: every step, the newest location and ETA, and never
// a location from before the last step.
func TestSlowReader(t *testing.T) {
	t.Parallel()
	c := newClient()
	push := func(kind, event string) { c.push(kind, []byte(event)) }
	assertTake := func(want string, wantFinished bool) {
		t.Helper()
		events, finished := c.take()
		var got []string
		for _, e := range events {
			got = append(got, string(e))
		}
		if strings.Join(got, " ") != want || finished != wantFinished {
			t.Errorf("got %v, %t, want %s, %t", got, finished, want, wantFinished)
		}
	}
	push(eventSnapshot, "snapshot")
	for range 1000 {
		push(eventLocation, "old")
		push(eventETA, "old-eta")
	}
	push(eventLocation, "new")
	push(eventETA, "new-eta")
	assertTake("snapshot new new-eta", false)
	assertTake("", false)

	push(eventLocation, "here")
	push(eventETA, "eta-of-here")
	push(eventLocation, "there") // with the same ETA
	assertTake("eta-of-here there", false)

	push(eventLocation, "at-the-restaurant")
	push(eventStatus, "PICKED_UP")
	push(eventLocation, "on-the-way")
	push(eventStatus, "DELIVERED")
	c.finish()
	push(eventLocation, "too-late")
	assertTake("PICKED_UP DELIVERED", true)
}

func TestSilentRiderBecomesStale(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	order := f.order("PICKED_UP", &rider)
	f.ping(rider, north(1000))
	c := f.join(order)
	fresh := c.nextOf(eventSnapshot)
	if fresh.Rider == nil || fresh.Rider.Lat == nil || fresh.Rider.Stale || fresh.ETASeconds == nil {
		t.Fatalf("the snapshot is %+v", fresh)
	}
	f.wait(21 * time.Second)
	f.store.OrderChanged(t.Context(), order) // rather than wait for the next read
	stale := c.nextOf(eventLocation)
	if !stale.Rider.Stale || *stale.Rider.Lat != *fresh.Rider.Lat {
		t.Errorf("after 21s of silence: %+v", stale.Rider)
	}
	if *stale.ETASeconds != *fresh.ETASeconds {
		t.Errorf("the ETA went from %ds to %ds, want the last one", *fresh.ETASeconds, *stale.ETASeconds)
	}
	f.ping(rider, north(1100))
	c.next("fresh location", func(p payload) bool { return p.Type == eventLocation && !p.Rider.Stale })
}

// The clock has milliseconds, and two pings may share one.
func TestTwoPingsInOneMillisecond(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	c := f.join(f.order("PICKED_UP", &rider))
	c.nextOf(eventSnapshot)
	for i := range 20 { // the clock stands still
		at := north(float64(i) * 100)
		f.ping(rider, at)
		c.next("location at the new place", func(p payload) bool {
			return p.Type == eventLocation && math.Abs(*p.Rider.Lat-at.Lat) < 1e-9
		})
	}
}

// brokenConn is a connection that breaks when somebody subscribes while broken is
// set. Whoever reads from it doesn't notice.
type brokenConn struct {
	net.Conn
	broken *atomic.Bool
}

func (c brokenConn) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte("\r\nsubscribe\r\n")) && c.broken.CompareAndSwap(true, false) {
		return 0, errors.New("broken pipe")
	}
	return c.Conn.Write(b)
}

// When a subscription fails, go-redis connects again, but without the new channel.
func TestSubscriptionThatFailsIsRepeated(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var broken atomic.Bool
	opts := *testkit.Redis(t).Options()
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		return brokenConn{conn, &broken}, err
	}
	rdb := goredis.NewClient(&opts)
	t.Cleanup(func() { _ = rdb.Close() })
	f.store = riders.NewStore(rdb, testkit.RedisPrefix(), f.hub.now, time.Minute)
	f.hub = NewHub(f.pool, f.store, f.hub.now, 5000)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.hub.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	f.join(f.order("PLACED", nil)).nextOf(eventSnapshot) // now there is a connection
	order := f.order("PLACED", nil)
	broken.Store(true)
	c := f.join(order)
	c.nextOf(eventSnapshot)
	for deadline := time.Now().Add(soon); ; time.Sleep(10 * time.Millisecond) {
		n, err := rdb.PubSubNumSub(t.Context(), f.store.OrderChannel(order)).Result()
		if err != nil {
			t.Fatal(err)
		}
		if n[f.store.OrderChannel(order)] == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no subscription within %v", soon)
		}
	}
	if broken.Load() {
		t.Error("nothing broke, so this test proves nothing")
	}
}

func TestSeededRider(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	if err := f.store.Seed(t.Context(), map[uuid.UUID]geo.Point{rider: north(-1000)}); err != nil {
		t.Fatal(err)
	}
	c := f.join(f.order("READY", &rider))
	got := c.nextOf(eventSnapshot)
	if got.Rider == nil || got.Rider.Lat == nil || math.Abs(*got.Rider.Lat-north(-1000).Lat) > 1e-4 || !got.Rider.Stale {
		t.Fatalf("the rider is %+v, want their seeded position, marked stale", got.Rider)
	}
	// 1 km, the handoff and 3 km at 5.5 m/s.
	if want := 245 + 120 + 736; math.Abs(float64(*got.ETASeconds-want)) > 5 {
		t.Errorf("the ETA is %ds, want about %ds", *got.ETASeconds, want)
	}
}

// Only a store that answers can say that a rider never sent a position.
func TestUnseenRider(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	ctx := t.Context()
	order, err := dbgen.New(f.pool).GetOrder(ctx, f.order("READY", &rider))
	if err != nil {
		t.Fatal(err)
	}
	dead := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer func() { _ = dead.Close() }()
	unreachable := NewHub(f.pool, riders.NewStore(dead, "", time.Now, time.Minute), time.Now, 5000)
	unseen := func(h *Hub) *time.Time {
		t.Helper()
		live, err := h.Live(ctx, order)
		if err != nil || live.Rider == nil {
			t.Fatalf("got %+v, %v", live, err)
		}
		return live.Rider.UnseenSince
	}
	// Nothing can be said about the time before Redis started, and that was before now.
	if since := unseen(f.hub); since == nil || since.After(time.Now().Add(time.Second)) || since.Year() < 2026 {
		t.Errorf("a rider who never sent a position is unseen since %v", since)
	}
	if since := unseen(unreachable); since != nil {
		t.Errorf("without Redis nobody knows, but the rider is unseen since %v", since)
	}
	f.ping(rider, north(0))
	if since := unseen(f.hub); since != nil {
		t.Errorf("a rider who sent a position is unseen since %v", since)
	}
}

// The second order waits for the first one. The first one doesn't notice.
func TestTwoOrdersOnOneRider(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	f.ping(rider, north(0))
	snapshot := func(order uuid.UUID) int { return *f.join(order).nextOf(eventSnapshot).ETASeconds }
	offer := func(order uuid.UUID) {
		scan[uuid.UUID](f, `INSERT INTO offers (order_id, rider_id, status, distance_m, expires_at, responded_at)
			VALUES ($1, $2, 'ACCEPTED', 1, clock_timestamp(), clock_timestamp()) RETURNING id`, order, rider)
	}
	first := f.order("READY", &rider)
	offer(first)
	alone := snapshot(first)
	second := f.order("READY", &rider)
	offer(second)
	if now := snapshot(first); now != alone {
		t.Errorf("a second order moved the first one's ETA from %ds to %ds", alone, now)
	}
	// Restaurant, first customer, back, second customer: 3 trips and 3 stops of 2 min.
	trip := alone - 120
	if got, want := snapshot(second), 3*trip+3*120; math.Abs(float64(got-want)) > 5 {
		t.Errorf("the second order's ETA is %ds, want about %ds", got, want)
	}
	// Now the rider carries the second one, so that one comes first.
	f.change(second, "status = 'PICKED_UP', picked_up_at = clock_timestamp()")
	if got := snapshot(second); math.Abs(float64(got-trip)) > 5 {
		t.Errorf("once picked up, its ETA is %ds, want about %ds", got, trip)
	}
	if got, want := snapshot(first), 3*trip+2*120; math.Abs(float64(got-want)) > 5 {
		t.Errorf("the first order's ETA is now %ds, want about %ds", got, want)
	}
}

// The delay report reads many orders at once. It must see each as its followers do.
func TestLiveManyIsLiveForEach(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	busy, silent := f.rider(), f.rider()
	f.ping(busy, north(-500))
	if err := f.store.Seed(t.Context(), map[uuid.UUID]geo.Point{f.rider(): north(5)}); err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{
		f.order("PLACED", nil), f.order("ACCEPTED", nil), f.order("READY", nil), f.order("READY", &busy),
		f.order("PICKED_UP", &busy), f.order("READY", &silent), f.order("DELIVERED", &busy), f.order("CANCELLED", nil),
	}
	list := make([]dbgen.Order, len(ids))
	for i, id := range ids {
		var err error
		if list[i], err = dbgen.New(f.pool).GetOrder(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	all, err := f.hub.LiveMany(t.Context(), list)
	if err != nil || len(all) != len(list) {
		t.Fatalf("got %d orders, %v", len(all), err)
	}
	etas := map[int]bool{}
	for _, o := range list {
		one, err := f.hub.Live(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(one, all[o.ID]) {
			t.Errorf("%s: got %+v, want %+v", o.Status, all[o.ID], one)
		}
		if one.ETASeconds != nil {
			etas[*one.ETASeconds] = true
		}
	}
	if len(etas) < 5 {
		t.Errorf("only %d different ETAs, so this test proves little", len(etas))
	}
	if none, err := f.hub.LiveMany(t.Context(), nil); err != nil || len(none) != 0 {
		t.Errorf("without orders: %v, %v", none, err)
	}
}

func TestFinishedOrderHidesTheRider(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rider := f.rider()
	f.ping(rider, north(1))
	for _, status := range []orders.Status{orders.Delivered, orders.Cancelled} {
		order := f.order(string(status), &rider)
		f.change(order, "delivered_at = CASE WHEN status = 'DELIVERED' THEN clock_timestamp() END")
		c := f.join(order)
		got := c.nextOf(eventSnapshot)
		if got.Status != status || got.Rider == nil || got.Rider.ID != rider || got.Rider.Lat != nil {
			t.Errorf("%s: %+v, rider %+v", status, got, got.Rider)
		}
		if delivered := status == orders.Delivered; (got.ETASeconds != nil) != delivered || (delivered && (*got.ETASeconds != 0 || got.ETAAt == nil)) {
			t.Errorf("%s: the ETA is %v at %v", status, got.ETASeconds, got.ETAAt)
		}
		if !c.ends() {
			t.Errorf("%s: the stream goes on", status)
		}
	}
}
