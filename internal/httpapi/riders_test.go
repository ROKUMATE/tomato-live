package httpapi_test

import (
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
		"short names":    `{"lat":12.97,"lng":77.59}`,
		"long names":     `{"latitude":12.97,"longitude":77.59}`,
		"unknown fields": `{"lat":12.97,"lng":77.59,"ts":1,"rider_id":"someone else"}`,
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
		"text":             {`{"lat":"12.97","lng":77.59}`, []string{"lat"}},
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
	ln   net.Listener
	hang atomic.Bool
	mu   sync.Mutex
	open []net.Conn
}

func newRedisProxy(t *testing.T, server string) *redisProxy {
	p := &redisProxy{ln: newListener(t)}
	t.Cleanup(p.down)
	go func() {
		for {
			from, err := p.ln.Accept()
			if err != nil {
				return
			}
			to, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server)
			if err != nil {
				_ = from.Close()
				return
			}
			p.mu.Lock()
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
	return p
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }

func (p *redisProxy) down() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.open {
		_ = c.Close()
	}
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
				return proxy.ln.Addr().String()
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
