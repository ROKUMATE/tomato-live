package httpapi_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/dispatch"
	"github.com/ROKUMATE/tomato-live/internal/evalhooks"
	"github.com/ROKUMATE/tomato-live/internal/httpapi"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/payments"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/platform/redis"
	"github.com/ROKUMATE/tomato-live/internal/ratelimit"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/support"
	"github.com/ROKUMATE/tomato-live/internal/surge"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
	"github.com/ROKUMATE/tomato-live/internal/track"
)

func TestMain(m *testing.M) { testkit.Main(m) }

var secret = strings.Repeat("s", 32)

const webhookSecret = "whsec_test"

// api is the real router on a real database. server is the same router behind a
// real port, which the mock payment provider calls.
type api struct {
	meter  *surge.Meter
	router *chi.Mux
	server *httptest.Server
	pool   *pgxpool.Pool
	rdb    *goredis.Client
	store  *riders.Store
	hub    *track.Hub // gets nothing from Redis until a test calls Run
	// dispatcher does nothing until a test calls RunOnce or Run.
	dispatcher *dispatch.Dispatcher
	auth       *auth.Service
	tokens     *auth.Tokens
}

type options struct {
	evalOff      bool
	mockPayOff   bool
	manualAccept bool                       // a payment does not accept the order
	offerTTL     time.Duration              // 30s when 0
	redisVia     func(server string) string // returns the address to use instead
	redisUpFor   time.Duration              // what support believes, if not 0
	support      support.Config             // templates only when empty
	limits       *ratelimit.Config          // no limits when nil
	surgeOff     bool
	maxStreams   int             // over all accounts, 5000 when 0
	pages        fs.FS           // none when nil
	tracer       pgx.QueryTracer // sees every query of the app
}

func newAPI(t *testing.T) *api {
	t.Helper()
	return newAPIWith(t, options{})
}

func newAPIWith(t *testing.T, o options) *api {
	t.Helper()
	pool, rdb := testkit.Postgres(t), testkit.Redis(t)
	if o.tracer != nil {
		cfg := pool.Config()
		cfg.ConnConfig.Tracer = o.tracer
		var err error
		if pool, err = pgxpool.NewWithConfig(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
	}
	if o.redisVia != nil {
		direct := *rdb.Options()
		var err error
		if rdb, err = redis.Connect(t.Context(), fmt.Sprintf("redis://%s/%d", o.redisVia(direct.Addr), direct.DB)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rdb.Close() })
	}
	tokens := auth.NewTokens(secret, clock.System)
	accounts := auth.NewService(pool, tokens)
	store := riders.NewStore(rdb, testkit.RedisPrefix(), clock.System, time.Minute)
	var meter *surge.Meter // measures when the test says so
	if !o.surgeOff {
		meter = surge.New(pool, store, clock.System, 0)
	}
	dispatcher := dispatch.New(pool, store, dispatch.Config{
		Workers: 8, OfferTTL: cmp.Or(o.offerTTL, 30*time.Second), Radius: 5000, MaxRadius: 8000, Batching: true,
		Surge: meter, SurgeRadius: 12_000,
	})
	hub := track.NewHub(pool, store, clock.System, cmp.Or(o.maxStreams, 5000))
	a := &api{pool: pool, rdb: rdb, store: store, hub: hub, meter: meter, dispatcher: dispatcher, auth: accounts, tokens: tokens}
	a.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.router.ServeHTTP(w, r)
	}))
	t.Cleanup(a.server.Close)

	o.support.KeyPrefix, o.support.OfflineAfter, o.support.Live = testkit.RedisPrefix(), time.Minute, hub.LiveMany
	if o.redisUpFor > 0 {
		o.support.Live = func(ctx context.Context, list []dbgen.Order) (map[uuid.UUID]orders.Live, error) {
			all, err := hub.LiveMany(ctx, list)
			for _, live := range all {
				if live.Rider != nil && live.Rider.UnseenSince != nil {
					live.Rider.UnseenSince = new(time.Now().Add(-o.redisUpFor))
				}
			}
			return all, err
		}
	}
	deps := httpapi.Deps{
		Version: "abc123",
		Surge:   meter,
		Auth:    accounts,
		Orders: orders.NewService(pool, orders.Config{
			EvalMode: !o.evalOff, Nudge: dispatcher.Nudge, Changed: store.OrderChanged, Live: hub.Live, StopsBefore: hub.StopsBefore,
		}),
		Payments: payments.NewService(pool, payments.Config{
			Secret:     webhookSecret,
			AutoAccept: !o.manualAccept,
			WebhookURL: a.server.URL + "/api/payments/webhook",
			Changed:    store.OrderChanged,
		}, clock.System),
		Riders:       riders.NewService(pool, store, dispatcher.Nudge),
		Track:        hub,
		Support:      support.NewService(pool, rdb, o.support, clock.System),
		MockPayments: !o.mockPayOff,
		Pages:        o.pages,
		Ready: []httpapi.Dependency{
			{Name: "postgres", Ping: pool.Ping},
			{Name: "redis", Ping: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }},
		},
	}
	if !o.evalOff {
		deps.Eval = evalhooks.NewService(pool, tokens, store)
	}
	if o.limits != nil {
		o.limits.KeyPrefix = testkit.RedisPrefix()
		deps.Limits = ratelimit.New(rdb, *o.limits)
	}
	a.router = httpapi.NewRouter(deps)
	return a
}

// addTestRoutes mounts routes that isolate each auth guard and each way to fail.
// They sit behind the real middleware stack.
func (a *api) addTestRoutes() {
	ok := func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	}
	a.router.Group(func(r chi.Router) {
		r.Use(a.tokens.Authenticate)
		r.Get("/test/any-role", ok)
		r.With(auth.RequireRole(auth.Restaurant)).Get("/test/restaurants-only", ok)
		r.With(auth.RequireSelf("id")).Get("/test/users/{id}", ok)
	})
	a.router.Get("/test/panic", func(http.ResponseWriter, *http.Request) { panic("secret cause") })
	a.router.Get("/test/failure", func(w http.ResponseWriter, r *http.Request) {
		respond.Error(r.Context(), w, errors.New("secret cause"))
	})
}

func (a *api) do(t *testing.T, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	a.router.ServeHTTP(rec, req)
	return rec
}

func (a *api) token(t *testing.T, id uuid.UUID, role auth.Role) string {
	t.Helper()
	raw, _, err := a.tokens.Issue(auth.Principal{ID: id, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// assertError checks the status, the code and the exact shape of the envelope,
// and returns its details.
func assertError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("got status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type is %q", ct)
	}
	var body map[string]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("not the envelope: %v: %s", err, rec.Body)
	}
	e, ok := body["error"]
	if !ok || len(body) != 1 {
		t.Fatalf("want exactly one top-level key, error: %s", rec.Body)
	}
	keys := make([]string, 0, len(e))
	for k := range e {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"code", "details", "message", "request_id"}; !slices.Equal(keys, want) {
		t.Errorf("error has keys %v, want %v", keys, want)
	}
	if e["code"] != code {
		t.Errorf("got code %v, want %s", e["code"], code)
	}
	if m, _ := e["message"].(string); m == "" {
		t.Error("message is empty")
	}
	if id, _ := e["request_id"].(string); id == "" || id != rec.Header().Get("X-Request-ID") {
		t.Errorf("request_id %q does not match the header %q", id, rec.Header().Get("X-Request-ID"))
	}
	details, ok := e["details"].(map[string]any)
	if !ok {
		t.Errorf("details is not an object: %v", e["details"])
	}
	return details
}

func assertFields(t *testing.T, details map[string]any, want ...string) {
	t.Helper()
	fields, _ := details["fields"].(map[string]any)
	got := make([]string, 0, len(fields))
	for name, problem := range fields {
		if s, _ := problem.(string); s == "" {
			t.Errorf("field %s has no explanation", name)
		}
		got = append(got, name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got problems with %v, want %v", got, want)
	}
}

type session struct {
	Token     string    `json:"token"`
	TokenType string    `json:"token_type"`
	ExpiresAt time.Time `json:"expires_at"`
	User      struct {
		ID    uuid.UUID `json:"id"`
		Role  auth.Role `json:"role"`
		Email string    `json:"email"`
	} `json:"user"`
}

func decodeSession(t *testing.T, rec *httptest.ResponseRecorder, status int) session {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("got status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	var s session
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

const (
	registerCustomer   = `{"role":"customer","name":"Asha","email":"Asha@Example.com","password":"correct-horse"}`
	registerRestaurant = `{"role":"restaurant","name":"Dosa","email":"dosa@example.com","password":"correct-horse","location":{"lat":12.97,"lng":77.59}}`
	registerRider      = `{"role":"rider","name":"Ravi","email":"ravi@example.com","password":"correct-horse"}`
)

func TestRegisterAndLogin(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	tests := []struct {
		role    auth.Role
		body    string
		email   string
		profile string // the row that must exist besides users
	}{
		{auth.Customer, registerCustomer, "asha@example.com", `SELECT count(*) FROM users WHERE id = $1`},
		{auth.Restaurant, registerRestaurant, "dosa@example.com", `SELECT count(*) FROM restaurants WHERE id = $1 AND lat = 12.97 AND lng = 77.59 AND prep_minutes = 15`},
		{auth.Rider, registerRider, "ravi@example.com", `SELECT count(*) FROM riders WHERE id = $1 AND capacity = 2 AND load = 0`},
	}
	for _, tt := range tests {
		t.Run(string(tt.role), func(t *testing.T) {
			created := decodeSession(t, a.do(t, "POST", "/api/auth/register", tt.body, ""), http.StatusCreated)
			if created.User.Role != tt.role || created.User.Email != tt.email || created.TokenType != "Bearer" {
				t.Errorf("unexpected session: %+v", created)
			}
			var n int
			if err := a.pool.QueryRow(t.Context(), tt.profile, created.User.ID).Scan(&n); err != nil || n != 1 {
				t.Errorf("profile rows: %d, %v", n, err)
			}

			login := `{"email":" ` + strings.ToUpper(tt.email) + ` ","password":"correct-horse"}`
			loggedIn := decodeSession(t, a.do(t, "POST", "/api/auth/login", login, ""), http.StatusOK)
			for name, s := range map[string]session{"register": created, "login": loggedIn} {
				p, err := a.tokens.Verify(s.Token)
				if err != nil || p.ID != created.User.ID || p.Role != tt.role {
					t.Errorf("%s token is for %+v, %v", name, p, err)
				}
				if left := time.Until(s.ExpiresAt); left < 24*time.Hour-time.Minute || left > 24*time.Hour {
					t.Errorf("%s token lasts %v, want 24h", name, left)
				}
			}
		})
	}
}

// Things that other clients write differently, and that can mean only one thing.
func TestRegisterIsLenient(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	kitchen := decodeSession(t, a.do(t, "POST", "/api/auth/register", `{"role":"RESTAURANT","name":"D","email":"d@example.com","password":"correct-horse",
		"location":{"lat":"12.97","lon":77.59},"prep_minutes":"20","menu":[{"name":"Tea","price":"10.50"}]}`, ""), http.StatusCreated)
	if kitchen.User.Role != auth.Restaurant {
		t.Errorf("the role is %q", kitchen.User.Role)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM restaurants WHERE id = $1 AND lat = 12.97 AND lng = 77.59 AND prep_minutes = 20
		AND (menu->0->>'price')::numeric = 10.5`, kitchen.User.ID); n != 1 {
		t.Error("the restaurant is not as sent")
	}
	courier := decodeSession(t, a.do(t, "POST", "/api/auth/register", strings.Replace(registerRider, `"name"`, `"capacity":"3","name"`, 1), ""), http.StatusCreated)
	if n := scan[int](t, a, `SELECT capacity FROM riders WHERE id = $1`, courier.User.ID); n != 3 {
		t.Errorf("the capacity is %d, want 3", n)
	}
}

// A slash at the end is no other path: not for the route, nor for who may use it.
func TestTrailingSlash(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	created := decodeSession(t, a.do(t, "POST", "/api/auth/register/", registerCustomer, ""), http.StatusCreated)
	decode[map[string]any](t, a.do(t, "GET", "/api/orders/", "", created.Token), http.StatusOK)
	decode[map[string]any](t, a.do(t, "GET", "/api/orders/?status=READY", "", created.Token), http.StatusOK)
	assertError(t, a.do(t, "GET", "/api/orders/", "", ""), http.StatusUnauthorized, "UNAUTHORIZED")
	assertError(t, a.do(t, "GET", "/api/orders/"+uuid.NewString()+"/", "", created.Token), http.StatusNotFound, "ORDER_NOT_FOUND")
	assertError(t, a.do(t, "GET", "/api/ops/riders/", "", created.Token), http.StatusForbidden, "FORBIDDEN")
	assertError(t, a.do(t, "GET", "/api/auth/login/", "", ""), http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
	for _, path := range []string{"/api/", "/api//", "/api/nope/", "/api/orders//", "/api/orders%2F"} {
		assertError(t, a.do(t, "GET", path, "", created.Token), http.StatusNotFound, "NOT_FOUND")
	}
}

func TestPasswordIsStoredHashed(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	s := decodeSession(t, a.do(t, "POST", "/api/auth/register", registerCustomer, ""), http.StatusCreated)
	var hash string
	if err := a.pool.QueryRow(t.Context(), `SELECT password_hash FROM users WHERE id = $1`, s.User.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$2") || strings.Contains(hash, "correct-horse") {
		t.Errorf("password_hash is not a bcrypt hash: %q", hash)
	}
}

func TestLoginRejectsWrongCredentials(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	decodeSession(t, a.do(t, "POST", "/api/auth/register", registerCustomer, ""), http.StatusCreated)
	wrong := a.do(t, "POST", "/api/auth/login", `{"email":"asha@example.com","password":"wrong-password"}`, "")
	assertError(t, wrong, http.StatusUnauthorized, "INVALID_CREDENTIALS")
	unknown := a.do(t, "POST", "/api/auth/login", `{"email":"nobody@example.com","password":"wrong-password"}`, "")
	assertError(t, unknown, http.StatusUnauthorized, "INVALID_CREDENTIALS")
}

func TestRegisterAsAdminIsRejected(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for _, role := range []string{"admin", "ADMIN", " Admin "} {
		rec := a.do(t, "POST", "/api/auth/register", `{"role":"`+role+`","name":"Eve","email":"eve@example.com","password":"correct-horse"}`, "")
		assertError(t, rec, http.StatusForbidden, "ADMIN_SIGNUP_FORBIDDEN")
	}
	var n int
	if err := a.pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d users were created, %v", n, err)
	}
}

func TestDuplicateEmailIs409(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	decodeSession(t, a.do(t, "POST", "/api/auth/register", registerCustomer, ""), http.StatusCreated)
	sameEmailOtherCase := strings.Replace(registerRider, "ravi@example.com", "ASHA@example.com", 1)
	assertError(t, a.do(t, "POST", "/api/auth/register", sameEmailOtherCase, ""), http.StatusConflict, "EMAIL_TAKEN")
}

func TestInvalidBodyIs400WithFieldDetails(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	const register, login = "/api/auth/register", "/api/auth/login"
	tests := []struct {
		name, path, body, code string
		fields                 []string
	}{
		{"empty object", register, `{}`, "VALIDATION_FAILED", []string{"role", "name", "email", "password"}},
		{"viewer in capitals", register, strings.Replace(registerCustomer, "customer", "VIEWER", 1), "VALIDATION_FAILED", []string{"role"}},
		{"capacity that is not a number", register, strings.Replace(registerRider, `"name"`, `"capacity":"two","name"`, 1), "VALIDATION_FAILED", []string{"capacity"}},
		{"half a minute to cook", register, strings.Replace(registerRestaurant, `"name"`, `"prep_minutes":0.5,"name"`, 1), "VALIDATION_FAILED", []string{"prep_minutes"}},
		{"unknown role", register, strings.Replace(registerCustomer, "customer", "chef", 1), "VALIDATION_FAILED", []string{"role"}},
		{"bad email", register, strings.Replace(registerCustomer, "Asha@Example.com", "asha", 1), "VALIDATION_FAILED", []string{"email"}},
		{"short password", register, strings.Replace(registerCustomer, "correct-horse", "short", 1), "VALIDATION_FAILED", []string{"password"}},
		{"wrong type", register, `{"role":"customer","name":7}`, "VALIDATION_FAILED", []string{"name"}},
		{"restaurant without location", register, `{"role":"restaurant","name":"D","email":"d@example.com","password":"correct-horse"}`, "VALIDATION_FAILED", []string{"location"}},
		{"location off the map", register, strings.Replace(registerRestaurant, "12.97", "97", 1), "VALIDATION_FAILED", []string{"location.lat"}},
		{"customer off the map", register, strings.Replace(registerCustomer, `"name"`, `"location":{"lat":1},"name"`, 1), "VALIDATION_FAILED", []string{"location.lng"}},
		{"bad menu", register, strings.Replace(registerRestaurant, `"name"`, `"menu":[{"name":"Tea","price":10.555},{"price":5}],"name"`, 1), "VALIDATION_FAILED", []string{"menu[0].price", "menu[1].name"}},
		{"control character in name", register, strings.Replace(registerCustomer, "Asha\"", "A\\u0000\"", 1), "VALIDATION_FAILED", []string{"name"}},
		{"rider with no capacity", register, strings.Replace(registerRider, `"name"`, `"capacity":0,"name"`, 1), "VALIDATION_FAILED", []string{"capacity"}},
		{"login without password", login, `{"email":"asha@example.com"}`, "VALIDATION_FAILED", []string{"password"}},
		{"empty body", register, ``, "MALFORMED_JSON", nil},
		{"broken json", register, `{"role":`, "MALFORMED_JSON", nil},
		{"not an object", register, `[]`, "MALFORMED_JSON", nil},
		{"two objects", register, registerCustomer + `{}`, "MALFORMED_JSON", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			details := assertError(t, a.do(t, "POST", tt.path, tt.body, ""), http.StatusBadRequest, tt.code)
			assertFields(t, details, tt.fields...)
		})
	}
}

func TestOversizedBodyIs413(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	body := `{"name":"` + strings.Repeat("a", 2<<20) + `"}`
	assertError(t, a.do(t, "POST", "/api/auth/register", body, ""), http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE")
}

func TestProtectedRoutes(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.addTestRoutes()
	me, other := uuid.New(), uuid.New()

	yesterday := auth.NewTokens(secret, func() time.Time { return time.Now().Add(-25 * time.Hour) })
	expired, _, err := yesterday.Issue(auth.Principal{ID: me, Role: auth.Rider})
	if err != nil {
		t.Fatal(err)
	}
	rider := a.token(t, me, auth.Rider)

	tests := []struct {
		name, path, token string
		status            int
		code              string // "" means success
	}{
		{"no token", "/test/any-role", "", 401, "UNAUTHORIZED"},
		{"bad token", "/test/any-role", rider + "x", 401, "INVALID_TOKEN"},
		{"expired token", "/test/any-role", expired, 401, "TOKEN_EXPIRED"},
		{"good token", "/test/any-role", rider, 200, ""},
		{"wrong role", "/test/restaurants-only", rider, 403, "FORBIDDEN"},
		{"admin is not implied", "/test/restaurants-only", a.token(t, me, auth.Admin), 403, "FORBIDDEN"},
		{"right role", "/test/restaurants-only", a.token(t, me, auth.Restaurant), 200, ""},
		{"own resource", "/test/users/" + me.String(), rider, 200, ""},
		{"someone else's resource", "/test/users/" + other.String(), rider, 403, "NOT_YOURS"},
		{"admin on any resource", "/test/users/" + other.String(), a.token(t, me, auth.Admin), 200, ""},
		{"id is not a uuid", "/test/users/1", rider, 400, "VALIDATION_FAILED"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := a.do(t, "GET", tt.path, "", tt.token)
			if tt.code == "" {
				if rec.Code != tt.status {
					t.Errorf("got %d, want %d: %s", rec.Code, tt.status, rec.Body)
				}
				return
			}
			assertError(t, rec, tt.status, tt.code)
			if tt.status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("WWW-Authenticate is missing")
			}
		})
	}
}

func TestErrorsOutsideHandlersUseTheEnvelope(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.addTestRoutes()

	assertError(t, a.do(t, "GET", "/nope", "", ""), http.StatusNotFound, "NOT_FOUND")
	assertError(t, a.do(t, "GET", "/api/nope", "", ""), http.StatusNotFound, "NOT_FOUND")

	rec := a.do(t, "GET", "/api/auth/login", "", "")
	assertError(t, rec, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
	if allow := rec.Header().Values("Allow"); !slices.Equal(allow, []string{"POST"}) {
		t.Errorf("Allow is %v, want POST", allow)
	}

	for _, path := range []string{"/test/panic", "/test/failure"} {
		rec := a.do(t, "GET", path, "", "")
		assertError(t, rec, http.StatusInternalServerError, "INTERNAL")
		if strings.Contains(rec.Body.String(), "secret cause") {
			t.Errorf("%s leaks its cause: %s", path, rec.Body)
		}
	}
}

func TestRequestID(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for given, kept := range map[string]bool{"trace-42": true, "": false, "bad id\n": false, strings.Repeat("a", 65): false} {
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/healthz", nil)
		req.Header.Set("X-Request-ID", given)
		rec := httptest.NewRecorder()
		a.router.ServeHTTP(rec, req)
		got := rec.Header().Get("X-Request-ID")
		if got == "" || (got == given) != kept {
			t.Errorf("sent %q, got back %q", given, got)
		}
	}
}

func TestEnsureAdmin(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	login := func(password string) *httptest.ResponseRecorder {
		return a.do(t, "POST", "/api/auth/login", `{"email":"ops@example.com","password":"`+password+`"}`, "")
	}
	for _, password := range []string{"first-password", "second-password"} {
		if err := a.auth.EnsureAdmin(t.Context(), "ops@example.com", password); err != nil {
			t.Fatal(err)
		}
		if s := decodeSession(t, login(password), http.StatusOK); s.User.Role != auth.Admin {
			t.Errorf("role is %s", s.User.Role)
		}
	}
	assertError(t, login("first-password"), http.StatusUnauthorized, "INVALID_CREDENTIALS")

	decodeSession(t, a.do(t, "POST", "/api/auth/register", registerCustomer, ""), http.StatusCreated)
	if err := a.auth.EnsureAdmin(t.Context(), "asha@example.com", "some-password"); err == nil {
		t.Error("a customer account was turned into an admin")
	}
}

func TestHealthAndReadiness(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		if rec := a.do(t, "GET", path, "", ""); rec.Code != http.StatusOK {
			t.Errorf("%s: got %d: %s", path, rec.Code, rec.Body)
		}
	}

	a.pool.Close()
	if rec := a.do(t, "GET", "/healthz", "", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"ok","version":"abc123"}` {
		t.Errorf("/healthz must have the version and not depend on the database: got %d, %s", rec.Code, rec.Body)
	}
	details := assertError(t, a.do(t, "GET", "/readyz", "", ""), http.StatusServiceUnavailable, "NOT_READY")
	if details["postgres"] != "down" || details["redis"] != "ok" {
		t.Errorf("details are %v, want postgres down and redis ok", details)
	}
}

func TestServeFinishesRequestsInFlightOnShutdown(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "finished")
	})
	ln := newListener(t)
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- httpapi.Serve(ctx, ln, handler, 10*time.Second) }()

	type result struct {
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		if err != nil {
			got <- result{err: err}
			return
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			got <- result{err: err}
			return
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		got <- result{string(b), err}
	}()

	<-started
	cancel()
	select {
	case err := <-served:
		t.Fatalf("server stopped with a request in flight: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if r := <-got; r.err != nil || r.body != "finished" {
		t.Errorf("got %q, %v", r.body, r.err)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}
