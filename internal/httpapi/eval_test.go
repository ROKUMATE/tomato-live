package httpapi_test

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
)

func TestEvalActorsAreFastAndEveryTokenWorks(t *testing.T) {
	a := newAPI(t)
	start := time.Now()
	c := a.city(t, 300, 20, 100)
	took := time.Since(start)
	t.Logf("created 420 actors in %v", took)
	if took > 2*time.Second {
		t.Errorf("took %v, want under 2s", took)
	}
	if len(c.Riders) != 300 || len(c.Restaurants) != 20 || len(c.Customers) != 100 {
		t.Fatalf("got %d riders, %d restaurants, %d customers", len(c.Riders), len(c.Restaurants), len(c.Customers))
	}
	seen := map[uuid.UUID]bool{}
	for role, actors := range map[auth.Role][]actor{auth.Rider: c.Riders, auth.Restaurant: c.Restaurants, auth.Customer: c.Customers} {
		for _, x := range actors {
			seen[x.ID] = true
			if p, err := a.tokens.Verify(x.Token); err != nil || p.ID != x.ID || p.Role != role {
				t.Fatalf("a %s token is for %+v, %v", role, p, err)
			}
			if rec := a.do(t, "GET", "/api/orders", "", x.Token); rec.Code != http.StatusOK {
				t.Fatalf("a %s token got %d", role, rec.Code)
			}
		}
	}
	if len(seen) != 420 {
		t.Errorf("%d different ids, want 420", len(seen))
	}
	if n := scan[int](t, a, `SELECT count(*) FROM riders WHERE capacity = 2 AND load = 0`); n != 300 {
		t.Errorf("%d riders with capacity 2, want 300", n)
	}
	for table, radius := range map[string]float64{"restaurants": 1000, "customers": 3000} {
		rows, err := a.pool.Query(t.Context(), `SELECT lat, lng FROM `+table)
		if err != nil {
			t.Fatal(err)
		}
		farthest := 0.0
		for rows.Next() {
			var lat, lng float64
			if err := rows.Scan(&lat, &lng); err != nil {
				t.Fatal(err)
			}
			farthest = max(farthest, haversine(12.9716, 77.5946, lat, lng))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if farthest > radius*1.01 || farthest < radius/4 {
			t.Errorf("the farthest of %s is %.0f m away, want up to %.0f", table, farthest, radius)
		}
	}
}

func haversine(lat1, lng1, lat2, lng2 float64) float64 {
	rad := math.Pi / 180
	s1, s2 := math.Sin((lat2-lat1)*rad/2), math.Sin((lng2-lng1)*rad/2)
	return 2 * 6371000 * math.Asin(math.Sqrt(s1*s1+math.Cos(lat1*rad)*math.Cos(lat2*rad)*s2*s2))
}

// The brief fixes these shapes exactly.
func TestEvalActorsShape(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	keys := func(m map[string]json.RawMessage) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	rec := a.do(t, "POST", "/api/eval/actors", `{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.9,"lng":77.5},"rider_capacity":3}`, "")
	body := decode[map[string]json.RawMessage](t, rec, http.StatusCreated)
	if got := keys(body); !slices.Equal(got, []string{"customers", "restaurants", "riders"}) {
		t.Errorf("top-level keys are %v", got)
	}
	for list, want := range map[string][]string{
		"riders": {"capacity", "id", "token"}, "restaurants": {"id", "token"}, "customers": {"id", "token"},
	} {
		var entries []map[string]json.RawMessage
		if err := json.Unmarshal(body[list], &entries); err != nil || len(entries) != 1 || !slices.Equal(keys(entries[0]), want) {
			t.Errorf("%s is %s, want entries with %v", list, body[list], want)
		}
		if list == "riders" && string(entries[0]["capacity"]) != "3" {
			t.Errorf("capacity is %s", entries[0]["capacity"])
		}
	}

	text := a.do(t, "POST", "/api/eval/actors", `{"riders":"2","restaurants":"1","customers":"1","near":{"lat":"12.9","lng":"77.5"},"rider_capacity":"3"}`, "")
	if got := decode[city](t, text, http.StatusCreated); len(got.Riders) != 2 || len(got.Restaurants) != 1 || len(got.Customers) != 1 {
		t.Errorf("numbers as text: %s", text.Body)
	}

	empty := a.do(t, "POST", "/api/eval/actors", `{"near":{"lat":12.9,"lng":77.5}}`, "")
	if got := empty.Body.String(); got != `{"riders":[],"restaurants":[],"customers":[]}`+"\n" {
		t.Errorf("no actors: %s", got)
	}
}

// Dispatch keeps test runs apart by the batch, so every call needs its own, and a
// real account must have none.
func TestEveryCallIsABatch(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	first, second := a.city(t, 2, 2, 2), a.city(t, 1, 1, 1)
	decodeSession(t, a.do(t, "POST", "/api/auth/register", registerCustomer, ""), http.StatusCreated)
	batchOf := func(c city) uuid.UUID {
		t.Helper()
		var ids []uuid.UUID
		for _, x := range slices.Concat(c.Riders, c.Restaurants, c.Customers) {
			ids = append(ids, x.ID)
		}
		if n := scan[int](t, a, `SELECT count(DISTINCT eval_batch) FROM users WHERE id = ANY ($1)`, ids); n != 1 {
			t.Fatalf("one call made %d batches", n)
		}
		return scan[uuid.UUID](t, a, `SELECT DISTINCT eval_batch FROM users WHERE id = ANY ($1)`, ids)
	}
	if batchOf(first) == batchOf(second) {
		t.Error("two calls share a batch")
	}
	if n := scan[int](t, a, `SELECT count(*) FROM users WHERE eval_batch IS NULL`); n != 1 {
		t.Errorf("%d accounts have no batch, want only the registered one", n)
	}
}

func TestEvalActorsLimits(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for body, field := range map[string]string{
		`{"riders":1001,"near":{"lat":1,"lng":1}}`:  "riders",
		`{"customers":-1,"near":{"lat":1,"lng":1}}`: "customers",
		`{"riders":1}`:                                             "near",
		`{"riders":1,"near":{"lat":1}}`:                            "near.lng",
		`{"riders":1,"near":{"lat":89,"lng":1}}`:                   "near.lat",
		`{"riders":1,"near":{"lat":1,"lng":1},"rider_capacity":0}`: "rider_capacity",
		`{"riders":"many","near":{"lat":1,"lng":1}}`:               "riders",
		`{"riders":1.5,"near":{"lat":1,"lng":1}}`:                  "riders",
		`{"riders":"1001","near":{"lat":1,"lng":1}}`:               "riders",
	} {
		assertFields(t, assertError(t, a.do(t, "POST", "/api/eval/actors", body, ""), http.StatusBadRequest, "VALIDATION_FAILED"), field)
	}
	if n := scan[int](t, a, `SELECT count(*) FROM users`); n != 0 {
		t.Errorf("%d users were created", n)
	}
}

func TestEvalActorsDoNotExistOutsideEvalMode(t *testing.T) {
	t.Parallel()
	a := newAPIWith(t, options{evalOff: true})
	assertError(t, a.do(t, "POST", "/api/eval/actors", `{"riders":1,"near":{"lat":1,"lng":1}}`, ""), http.StatusNotFound, "NOT_FOUND")
}
