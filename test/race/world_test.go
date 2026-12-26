package race

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/dispatch"
	"github.com/ROKUMATE/tomato-live/internal/evalhooks"
	"github.com/ROKUMATE/tomato-live/internal/httpapi"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/payments"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/redis"
	"github.com/ROKUMATE/tomato-live/internal/ratelimit"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/support"
	"github.com/ROKUMATE/tomato-live/internal/surge"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
	"github.com/ROKUMATE/tomato-live/internal/track"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler)) // thousands of offers
	testkit.Main(m)
}

const (
	copies = 2 // of the app
	secret = "race-test-secret-race-test-secret"
)

var city = geo.Point{Lat: 12.9716, Lng: 77.5946}

func north(metres float64) geo.Point {
	return geo.Point{Lat: city.Lat + metres/111_320, Lng: city.Lng}
}

// The bonus features are on, as in production, but for "make race FLAGS=off".
var rateLimit, batching, surging = flag("RATE_LIMIT"), flag("BATCHING"), flag("SURGE")

func flag(name string) bool { return os.Getenv(name) != "false" }

type options struct {
	workers      int // in each copy of the app
	offerTTL     time.Duration
	reofferAfter time.Duration
	offlineAfter time.Duration // a minute when 0
	lease        time.Duration
	redisURL     string // the shared Redis when ""
}

// app is one copy of the app.
type app struct {
	router     http.Handler
	dispatcher *dispatch.Dispatcher
	store      *riders.Store
	pool       *pgxpool.Pool
	meter      *surge.Meter // nil without surge
}

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool // for looking, not used by the app
	rdb    *goredis.Client
	prefix string
	tokens *auth.Tokens
	apps   [copies]app
	errors *errorLog
	stop   func() // stops the dispatchers and waits for them

	turn         atomic.Uint64
	pingsMayFail bool // while Redis is down
	pingsLost    atomic.Int64
}

func newWorld(t *testing.T, o options) *world {
	t.Helper()
	w := &world{
		t: t, pool: testkit.Postgres(t), prefix: testkit.RedisPrefix(),
		tokens: auth.NewTokens(secret, clock.System), errors: &errorLog{}, stop: func() {},
	}
	connect := func() *goredis.Client {
		if o.redisURL == "" {
			return testkit.Redis(t)
		}
		rdb, err := redis.Connect(t.Context(), o.redisURL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rdb.Close() })
		return rdb
	}
	w.rdb = connect()
	for i := range w.apps {
		pool, err := pg.Connect(t.Context(), w.pool.Config().ConnString(), 30)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		store := riders.NewStore(connect(), w.prefix, clock.System, cmp.Or(o.offlineAfter, time.Minute))
		var meter *surge.Meter
		if surging {
			meter = surge.New(pool, store, clock.System, 50*time.Millisecond)
		}
		var limits *ratelimit.Limiter
		if rateLimit {
			limits = ratelimit.New(w.rdb, ratelimit.Config{KeyPrefix: w.prefix})
		}
		d := dispatch.New(pool, store, dispatch.Config{
			Workers: o.workers, OfferTTL: o.offerTTL, Radius: 5000, MaxRadius: 8000,
			Batching: batching, Surge: meter, SurgeRadius: 12_000,
			Lease: o.lease, ReofferAfter: o.reofferAfter, Logger: slog.New(w.errors),
		})
		hub := track.NewHub(pool, store, clock.System, 5000)
		w.apps[i] = app{dispatcher: d, store: store, pool: pool, meter: meter, router: httpapi.NewRouter(httpapi.Deps{
			Auth:     auth.NewService(pool, w.tokens),
			Orders:   orders.NewService(pool, orders.Config{EvalMode: true, Nudge: d.Nudge, Changed: store.OrderChanged, Live: hub.Live, StopsBefore: hub.StopsBefore}),
			Payments: payments.NewService(pool, payments.Config{Secret: secret, Changed: store.OrderChanged}, clock.System),
			Riders:   riders.NewService(pool, store, d.Nudge),
			Track:    hub,
			Surge:    meter,
			Limits:   limits,
			Support:  support.NewService(pool, w.rdb, support.Config{Live: hub.LiveMany}, clock.System),
			Eval:     evalhooks.NewService(pool, w.tokens, store),
		})}
	}
	return w
}

// start runs the workers of both copies until stop, or the end of the test.
func (w *world) start() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, a := range w.apps {
		wg.Go(func() { a.dispatcher.Run(ctx) })
		if a.meter != nil {
			wg.Go(func() { a.meter.Run(ctx) })
		}
	}
	w.stop = sync.OnceFunc(func() { cancel(); wg.Wait() })
	w.t.Cleanup(w.stop)
}

// errorLog keeps what the dispatchers log as errors. There should be nothing.
type errorLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *errorLog) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelError }
func (l *errorLog) WithAttrs([]slog.Attr) slog.Handler               { return l }
func (l *errorLog) WithGroup(string) slog.Handler                    { return l }
func (l *errorLog) Handle(_ context.Context, r slog.Record) error {
	line := r.Message
	r.Attrs(func(a slog.Attr) bool { line += " " + a.String(); return true })
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	return nil
}

func (w *world) assertNoErrorsLogged() {
	w.t.Helper()
	w.errors.mu.Lock()
	defer w.errors.mu.Unlock()
	for i, line := range w.errors.lines {
		if i == 5 {
			w.t.Errorf("and %d more", len(w.errors.lines)-i)
			break
		}
		w.t.Errorf("dispatch logged an error: %s", line)
	}
}

type actor struct {
	ID    uuid.UUID `json:"id"`
	Token string    `json:"token"`
}

// call sends a request to the copies of the app in turn. It may run in any
// goroutine. An answer in the 500s is always a failure, but for a ping without
// Redis.
func (w *world) call(method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.apps[w.turn.Add(1)%copies].router.ServeHTTP(rec, req)
	if rec.Code == http.StatusServiceUnavailable && w.pingsMayFail && strings.HasSuffix(path, "/location") {
		w.pingsLost.Add(1)
	} else if rec.Code >= 500 {
		w.t.Errorf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
	return rec
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%v\n%s", err, sql)
	}
}

func scan[T any](w *world, sql string, args ...any) T {
	w.t.Helper()
	var v T
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&v); err != nil {
		w.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func (w *world) token(id uuid.UUID, role auth.Role) string {
	w.t.Helper()
	raw, _, err := w.tokens.Issue(auth.Principal{ID: id, Role: role})
	if err != nil {
		w.t.Fatal(err)
	}
	return raw
}

func (w *world) user(role auth.Role) actor {
	w.t.Helper()
	id := scan[uuid.UUID](w, `INSERT INTO users (role, name) VALUES ($1, $1) RETURNING id`, role)
	return actor{ID: id, Token: w.token(id, role)}
}

// rider creates a rider who has not pinged, and so is offline.
func (w *world) rider(capacity int) actor {
	w.t.Helper()
	r := w.user(auth.Rider)
	w.exec(`INSERT INTO riders (id, capacity) VALUES ($1, $2)`, r.ID, capacity)
	return r
}

func (w *world) restaurant(at geo.Point) actor {
	w.t.Helper()
	r := w.user(auth.Restaurant)
	w.exec(`INSERT INTO restaurants (id, lat, lng) VALUES ($1, $2, $3)`, r.ID, at.Lat, at.Lng)
	return r
}

// accepted creates n paid orders that wait for the restaurant to mark them READY.
func (w *world) accepted(restaurant actor, n int) []uuid.UUID {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `
		INSERT INTO orders (customer_id, restaurant_id, status, payment_status, items, total, pickup_lat, pickup_lng,
		                    drop_lat, drop_lng, idempotency_key, request_hash)
		SELECT $1, r.id, 'ACCEPTED', 'PAID', '[]', 240, r.lat, r.lng, 12.98, 77.6, 'key ' || i, ''
		FROM restaurants r, generate_series(1, $3) i WHERE r.id = $2
		RETURNING id`, w.user(auth.Customer).ID, restaurant.ID, n)
	if err != nil {
		w.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		w.t.Fatal(err)
	}
	return ids
}

func (w *world) setStatus(order uuid.UUID, status, token string) int {
	return w.call("POST", "/api/orders/"+order.String()+"/status", `{"status":"`+status+`"}`, token).Code
}

func (w *world) markReady(order uuid.UUID, restaurant actor) {
	if code := w.setStatus(order, "READY", restaurant.Token); code != http.StatusOK {
		w.t.Errorf("READY: got %d", code)
	}
}

// readyOrder creates one order and marks it READY.
func (w *world) readyOrder(restaurant actor) uuid.UUID {
	w.t.Helper()
	id := w.accepted(restaurant, 1)[0]
	w.markReady(id, restaurant)
	return id
}

func (w *world) ping(r actor, at geo.Point) {
	body := fmt.Sprintf(`{"lat":%v,"lng":%v}`, at.Lat, at.Lng)
	if code := w.call("POST", "/api/riders/"+r.ID.String()+"/location", body, r.Token).Code; code != http.StatusOK && !w.pingsMayFail {
		w.t.Errorf("ping: got %d", code)
	}
}

type offer struct {
	OfferID   uuid.UUID `json:"offer_id"`
	OrderID   uuid.UUID `json:"order_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (w *world) offers(r actor) []offer {
	rec := w.call("GET", "/api/riders/"+r.ID.String()+"/offers", "", r.Token)
	var body struct{ Offers []offer }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		w.t.Errorf("offers: %d %s", rec.Code, rec.Body)
	}
	return body.Offers
}

// accept returns the status and the error code.
func (w *world) accept(r actor, offerID uuid.UUID) (status int, code string) {
	rec := w.call("POST", "/api/riders/"+r.ID.String()+"/offers/"+offerID.String()+"/accept", "", r.Token)
	var body struct{ Error struct{ Code string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		w.t.Errorf("accept: %d %s", rec.Code, rec.Body)
	}
	return rec.Code, body.Error.Code
}

func (w *world) assertAccept(r actor, offerID uuid.UUID, status int, code string) {
	w.t.Helper()
	if gotStatus, gotCode := w.accept(r, offerID); gotStatus != status || gotCode != code {
		w.t.Errorf("accept: got %d %s, want %d %s", gotStatus, gotCode, status, code)
	}
}

// waitForOffer polls until r is offered the order.
func (w *world) waitForOffer(r actor, order uuid.UUID, atMost time.Duration) offer {
	w.t.Helper()
	for deadline := time.Now().Add(atMost); ; {
		for _, o := range w.offers(r) {
			if o.OrderID == order {
				return o
			}
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("rider %s was not offered the order within %v", r.ID, atMost)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (w *world) assertNoOffers(r actor) {
	w.t.Helper()
	if n := scan[int](w, `SELECT count(*) FROM offers WHERE rider_id = $1`, r.ID); n != 0 {
		w.t.Errorf("rider %s got %d offers, want none", r.ID, n)
	}
}

func (w *world) assertAssigned(order uuid.UUID, r actor) {
	w.t.Helper()
	if got := scan[*uuid.UUID](w, `SELECT rider_id FROM orders WHERE id = $1`, order); got == nil || *got != r.ID {
		w.t.Errorf("the order belongs to %v, want %s", got, r.ID)
	}
}

// waitUntil polls a query until it returns 0.
func (w *world) waitUntil(what, sql string, atMost time.Duration) {
	w.t.Helper()
	for deadline := time.Now().Add(atMost); ; time.Sleep(25 * time.Millisecond) {
		n := scan[int](w, sql)
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			states := scan[string](w, `SELECT string_agg(s, ', ') FROM (
				SELECT count(*) || ' ' || status || CASE WHEN rider_id IS NULL THEN '' ELSE ' with a rider' END AS s
				FROM orders GROUP BY status, rider_id IS NULL) x`)
			w.t.Fatalf("after %v there are still %d %s. Orders: %s", atMost, n, what, states)
		}
	}
}

var invariants = sync.OnceValues(func() (string, error) {
	b, err := os.ReadFile("invariants.sql")
	return string(b), err
})

// violations runs invariants.sql, which is one snapshot and so valid at any time.
func (w *world) violations(ctx context.Context) ([]string, error) {
	query, err := invariants()
	if err != nil {
		return nil, err
	}
	rows, err := w.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var invariant, subject, detail string
		err := row.Scan(&invariant, &subject, &detail)
		return invariant + " " + subject + ": " + detail, err
	})
}

func (w *world) assertInvariants() {
	w.t.Helper()
	found, err := w.violations(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	for _, v := range found {
		w.t.Error(v)
	}
}

// assertBatches checks that every offer that names another order went to the rider who
// had accepted that one, from the same restaurant. It returns how many there are. It
// reads the events, because a cancellation revokes even an accepted offer.
func (w *world) assertBatches() int {
	w.t.Helper()
	if n := scan[int](w, `
		SELECT count(*) FROM offers f JOIN orders o ON o.id = f.order_id
		WHERE f.batched_with IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM order_events e JOIN orders mate ON mate.id = e.order_id
			WHERE e.order_id = f.batched_with AND e.order_id <> f.order_id AND e.type = 'rider_assigned'
			  AND e.actor_id = f.rider_id AND e.at <= f.created_at AND mate.restaurant_id = o.restaurant_id)`); n > 0 {
		w.t.Errorf("%d offers are batched with an order that the rider had not accepted", n)
	}
	if n := scan[int](w, `
		SELECT count(*) FROM orders o LEFT JOIN offers f ON f.order_id = o.id AND f.status = 'ACCEPTED'
		WHERE o.status <> 'CANCELLED' AND o.batched_with IS DISTINCT FROM f.batched_with`); n > 0 {
		w.t.Errorf("%d orders name another batch than the offer that was accepted", n)
	}
	return scan[int](w, `SELECT count(*) FROM offers WHERE batched_with IS NOT NULL`)
}

// monitor checks the invariants over and over until stop, which returns how
// often it did.
func (w *world) monitor() (stop func() int) {
	ctx, cancel := context.WithCancel(context.Background())
	checks := make(chan int, 1)
	go func() {
		n := 0
		defer func() { checks <- n }()
		for ctx.Err() == nil {
			found, err := w.violations(context.Background())
			if err != nil {
				w.t.Errorf("monitor: %v", err)
				return
			}
			n++
			if len(found) > 0 {
				w.t.Errorf("during the run, check %d found %d violations: %s", n, len(found), strings.Join(found[:min(5, len(found))], "; "))
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	return func() int { cancel(); return <-checks }
}

// assertPeakLoad works out from the history how much every rider held at any
// time, so that it also sees what happened between two checks of the monitor. A
// slot is held from the offer until it is declined, revoked, expired or delivered.
// Those times are read inside the transactions that hold the rider's row, so
// slots that were never held together never overlap here.
func (w *world) assertPeakLoad() (peak int) {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `
		WITH held AS (
			SELECT f.rider_id, f.created_at AS since, CASE f.status
				WHEN 'ACCEPTED' THEN o.delivered_at
				WHEN 'EXPIRED' THEN (SELECT e.at FROM order_events e
					WHERE e.order_id = f.order_id AND e.type = 'offer_expired' AND e.data->>'offer_id' = f.id::text)
				ELSE f.responded_at END AS until
			FROM offers f JOIN orders o ON o.id = f.order_id)
		SELECT r.id::text, r.capacity, max(n)::int FROM riders r JOIN (
			SELECT a.rider_id, count(*) AS n FROM held a
			JOIN held b ON b.rider_id = a.rider_id AND b.since <= a.since AND COALESCE(b.until, 'infinity') > a.since
			GROUP BY a.rider_id, a.since) x ON x.rider_id = r.id
		GROUP BY r.id, r.capacity`)
	if err != nil {
		w.t.Fatal(err)
	}
	var id string
	var capacity, most int
	_, err = pgx.ForEachRow(rows, []any{&id, &capacity, &most}, func() error {
		peak = max(peak, most)
		if most > capacity {
			w.t.Errorf("rider %s held %d orders at once, with capacity %d", id, most, capacity)
		}
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return peak
}

// deadlocks returns how many Postgres has seen in this database. A backend
// reports them at the latest when it exits, so this closes the app's connections.
func (w *world) deadlocks() int {
	w.t.Helper()
	w.stop()
	for _, a := range w.apps {
		a.pool.Close()
	}
	w.pool.Reset()
	w.waitUntil("connections", `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND backend_type = 'client backend' AND pid <> pg_backend_pid()`, 10*time.Second)
	return scan[int](w, `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`)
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
