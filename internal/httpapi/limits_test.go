package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/ratelimit"
)

func newLimitedAPI(t *testing.T) *api {
	t.Helper()
	return newAPIWith(t, options{limits: &ratelimit.Config{}})
}

func header(t *testing.T, rec *httptest.ResponseRecorder, name string) int {
	t.Helper()
	n, err := strconv.Atoi(rec.Header().Get(name))
	if err != nil {
		t.Fatalf("%s is %q in a %d", name, rec.Header().Get(name), rec.Code)
	}
	return n
}

// A route that nobody gave a limit would go unnoticed otherwise.
func TestEveryRouteHasItsLimit(t *testing.T) {
	t.Parallel()
	a := newLimitedAPI(t)
	special := map[string]int{
		"POST /api/auth/register":        60,
		"POST /api/auth/login":           60,
		"POST /api/eval/actors":          120,
		"POST /api/eval/viewer":          120,
		"POST /api/orders":               600,
		"POST /api/riders/{id}/location": 600,
		"POST /api/support/ask":          20,
		"POST /api/payments/webhook":     0, // none
	}
	token, spec := a.token(t, uuid.New(), auth.Admin), loadSpec(t, a)
	for _, route := range routes(t, a.router) {
		method, path, _ := strings.Cut(route, " ")
		want, ok := special[route]
		switch {
		case ok:
		case !strings.HasPrefix(path, "/api/"):
			want = 0
		case method == "GET":
			want = 30_000
		default:
			want = 3000
		}
		if spec.Paths.Value(path).GetOperation(method).Responses.Status(http.StatusTooManyRequests) == nil && want > 0 {
			t.Errorf("openapi.yaml has no 429 for %s", route)
		}
		path = strings.NewReplacer("{id}", uuid.NewString(), "{offerId}", uuid.NewString()).Replace(path)
		rec := a.do(t, method, path, `{"question":"where?"}`, token)
		got := rec.Header().Get("RateLimit-Limit")
		if want == 0 {
			if got != "" {
				t.Errorf("%s has a limit of %s, want none", route, got)
			}
			continue
		}
		if got != strconv.Itoa(want) || header(t, rec, "RateLimit-Remaining") >= want || header(t, rec, "RateLimit-Reset") < 0 {
			t.Errorf("%s: limit %q, want %d. %v", route, got, want, rec.Header())
		}
	}
}

// The judges' simulator: everything from one address, one customer who creates all
// 300 orders and asks for each of them, one restaurant. Here the two minutes are
// squeezed into seconds, so nothing has time to refill.
func TestJudgesLoadIsNotLimited(t *testing.T) {
	t.Parallel()
	const orders, riders, pings, polls = 300, 100, 24, 30
	a := newLimitedAPI(t)
	c := a.city(t, riders, 1, 1)
	check := func(what string, rec *httptest.ResponseRecorder, want int) {
		if rec.Code != want {
			t.Errorf("%s: got %d %s", what, rec.Code, rec.Body)
		}
	}
	jobs := make(chan func())
	done := make(chan struct{})
	const workers = 32
	for range workers {
		go func() {
			for job := range jobs {
				job()
			}
			done <- struct{}{}
		}()
	}
	for i := range orders {
		jobs <- func() {
			rec := a.place(t, c.Customers[0].Token, fmt.Sprint("judge ", i), orderBody(c.Restaurants[0].ID))
			check("create", rec, http.StatusCreated)
			if rec.Code != http.StatusCreated {
				return
			}
			o := decode[order](t, rec, http.StatusCreated)
			check("pay", a.signedWebhook(t, paymentEvent("evt "+o.ID.String(), o.ID, "240")), http.StatusOK)
			check("ACCEPTED", a.setStatus(t, o.ID, "ACCEPTED", c.Restaurants[0].Token), http.StatusOK)
			check("READY", a.setStatus(t, o.ID, "READY", c.Restaurants[0].Token), http.StatusOK)
			for range 10 {
				check("get", a.do(t, "GET", "/api/orders/"+o.ID.String(), "", c.Customers[0].Token), http.StatusOK)
			}
		}
	}
	for _, r := range c.Riders {
		jobs <- func() {
			for range pings {
				check("ping", a.ping(t, r, `{"lat":12.97,"lng":77.59}`), http.StatusOK)
			}
			for range polls {
				check("poll", a.do(t, "GET", "/api/riders/"+r.ID.String()+"/offers", "", r.Token), http.StatusOK)
			}
		}
	}
	close(jobs)
	for range workers {
		<-done
	}
}

func TestFloodIsLimitedAndThenWorksAgain(t *testing.T) {
	t.Parallel()
	a := newLimitedAPI(t)
	c := a.city(t, 2, 0, 0)
	const body = `{"lat":12.97,"lng":77.59}`
	began := time.Now()
	recs := make([]*httptest.ResponseRecorder, 1000)
	inParallel(50, func(worker int) {
		for i := worker; i < len(recs); i += 50 {
			recs[i] = a.ping(t, c.Riders[0], body)
		}
	})
	refilled := int(time.Since(began).Seconds()*10) + 1
	passed := 0
	for _, rec := range recs {
		if rec.Code == http.StatusOK {
			passed++
			continue
		}
		assertError(t, rec, http.StatusTooManyRequests, "RATE_LIMITED")
		if after := header(t, rec, "Retry-After"); after != 1 { // ten come back per second
			t.Fatalf("Retry-After is %d", after)
		}
		if header(t, rec, "RateLimit-Remaining") != 0 || header(t, rec, "RateLimit-Reset") < 50 {
			t.Fatalf("wrong headers: %v", rec.Header())
		}
	}
	if passed < 600 || passed > 600+refilled {
		t.Errorf("%d of %d pings passed, want 600 and at most %d more that came back", passed, len(recs), refilled)
	}
	t.Logf("%d of %d passed in %v", passed, len(recs), time.Since(began).Round(time.Millisecond))

	// The others don't notice, and neither does the rider elsewhere.
	decode[any](t, a.ping(t, c.Riders[1], body), http.StatusOK)
	decode[any](t, a.do(t, "GET", "/api/riders/"+c.Riders[0].ID.String()+"/offers", "", c.Riders[0].Token), http.StatusOK)
	time.Sleep(time.Second) // Retry-After
	decode[any](t, a.ping(t, c.Riders[0], body), http.StatusOK)
}

// login tries to log in from an address, through a proxy when via is not "".
func (a *api) login(t *testing.T, remote string, forwarded ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/auth/login", strings.NewReader(`{}`))
	req.RemoteAddr = remote
	for _, line := range forwarded {
		req.Header.Add("X-Forwarded-For", line)
	}
	rec := httptest.NewRecorder()
	a.router.ServeHTTP(rec, req)
	return rec
}

func TestFakedAddressChangesNothing(t *testing.T) {
	t.Parallel()
	for name, proxy := range map[string]bool{"direct": false, "behind Caddy": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAPIWith(t, options{limits: &ratelimit.Config{TrustedProxy: proxy}})
			// Caddy sends one address for everybody, and adds the real one at the end.
			from := func(client, fake string) *httptest.ResponseRecorder {
				if proxy {
					return a.login(t, "172.18.0.2:4711", fake+", "+client)
				}
				return a.login(t, client+":4711", fake)
			}
			refused := 0
			for i := range 90 {
				if from("203.0.113.7", fmt.Sprintf("10.0.0.%d", i)).Code == http.StatusTooManyRequests {
					refused++
				}
			}
			if refused < 20 {
				t.Errorf("only %d of 90 were refused, so a new made-up address helps", refused)
			}
			if code := from("203.0.113.8", "203.0.113.7").Code; code != http.StatusBadRequest {
				t.Errorf("another client got %d, for what the first one did", code)
			}
		})
	}
}

// Whatever happens to Redis, nobody is refused, and a Redis that hangs doesn't hold
// up every request.
func TestNoLimitsWithoutRedis(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(*redisProxy){
		"down":    (*redisProxy).down,
		"hanging": func(p *redisProxy) { p.hang.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var proxy *redisProxy
			a := newAPIWith(t, options{limits: &ratelimit.Config{}, redisVia: func(server string) string {
				proxy = newRedisProxy(t, server)
				return proxy.addr
			}})
			token := a.token(t, uuid.New(), auth.Customer)
			if rec := a.do(t, "GET", "/api/orders", "", token); header(t, rec, "RateLimit-Remaining") != 29_999 {
				t.Errorf("wrong headers: %v", rec.Header())
			}
			fail(proxy)
			took := make([]time.Duration, 80)
			for i := range took {
				start := time.Now()
				rec := a.do(t, "GET", "/api/orders", "", token)
				took[i] = time.Since(start)
				if rec.Code != http.StatusOK || rec.Header().Get("RateLimit-Limit") != "" {
					t.Fatalf("got %d with %v", rec.Code, rec.Header())
				}
			}
			slices.Sort(took)
			if took[len(took)-1] > 2*time.Second || took[len(took)/2] > 200*time.Millisecond {
				t.Errorf("requests took %v, and %v at most", took[len(took)/2], took[len(took)-1])
			}
			for range 70 { // more than the limit for logins
				if code := a.login(t, "203.0.113.7:4711").Code; code != http.StatusBadRequest {
					t.Fatalf("a login got %d", code)
				}
			}
		})
	}
}

func TestAtMost1000Streams(t *testing.T) {
	t.Parallel()
	const most, batch = 1000, 50 // see Test500ClientsOn100Orders
	a := newLimitedAPI(t)
	base, _ := a.serve(t)
	c := a.city(t, 0, 1, 2)
	mine := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
	theirs := a.newOrder(t, c.Customers[1], c.Restaurants[0].ID)
	client := &http.Client{Transport: &http.Transport{}}
	streams := make([]*stream, most)
	for from := 0; from < most; from += batch {
		inParallel(batch, func(i int) { streams[from+i] = follow(t, client, base, mine.ID, c.Customers[0].Token) })
	}
	if t.Failed() {
		t.FailNow()
	}
	try := func() *httptest.ResponseRecorder {
		return a.do(t, "GET", "/api/orders/"+mine.ID.String()+"/track", "", c.Customers[0].Token)
	}
	rec := try()
	assertError(t, rec, http.StatusTooManyRequests, "TOO_MANY_STREAMS")
	if header(t, rec, "Retry-After") < 1 {
		t.Error("Retry-After must be at least a second")
	}
	follow(t, client, base, theirs.ID, c.Customers[1].Token).nextOf("snapshot") // somebody else still can

	streams[0].leave()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		// The recorder has no deadlines to set, so a stream that may start is a 500 here.
		if code := try().Code; code != http.StatusTooManyRequests {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a closed stream still counts")
		}
	}
}

func TestAtMostMaxStreams(t *testing.T) {
	t.Parallel()
	for name, limits := range map[string]*ratelimit.Config{"with rate limits": {}, "without": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAPIWith(t, options{maxStreams: 3, limits: limits})
			base, _ := a.serve(t)
			c := a.city(t, 0, 1, 2)
			first := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)
			other := a.newOrder(t, c.Customers[1], c.Restaurants[0].ID)
			client := &http.Client{Transport: &http.Transport{}}
			streams := []*stream{
				follow(t, client, base, first.ID, c.Customers[0].Token),
				follow(t, client, base, first.ID, c.Customers[0].Token),
				follow(t, client, base, other.ID, c.Customers[1].Token),
			}
			if t.Failed() {
				t.FailNow()
			}
			for _, s := range streams {
				s.nextOf("snapshot")
			}
			try := func(order uuid.UUID, token string) *httptest.ResponseRecorder {
				return a.do(t, "GET", "/api/orders/"+order.String()+"/track", "", token)
			}
			for order, token := range map[uuid.UUID]string{first.ID: c.Customers[0].Token, other.ID: c.Customers[1].Token} {
				rec := try(order, token)
				assertError(t, rec, http.StatusServiceUnavailable, "TOO_MANY_STREAMS_OPEN")
				if header(t, rec, "Retry-After") != 10 {
					t.Errorf("wrong headers: %v", rec.Header())
				}
			}
			// Who may not follow the order hears that, not that the server is full.
			assertError(t, try(first.ID, c.Customers[1].Token), http.StatusForbidden, "NOT_YOURS")

			a.pay(t, "evt_"+first.ID.String(), first, http.StatusOK) // those who are in notice nothing
			streams[0].nextOf("status")
			streams[1].nextOf("status")

			streams[2].leave()
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				// The recorder has no deadlines to set, so a stream that may start is a 500 here.
				if try(other.ID, c.Customers[1].Token).Code != http.StatusServiceUnavailable {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("a closed stream still counts")
				}
			}
			follow(t, client, base, other.ID, c.Customers[1].Token).nextOf("snapshot")
			assertError(t, try(first.ID, c.Customers[0].Token), http.StatusServiceUnavailable, "TOO_MANY_STREAMS_OPEN")
		})
	}
}
