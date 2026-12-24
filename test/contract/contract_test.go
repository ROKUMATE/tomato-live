//go:build contract

// Package contract checks a running server against docs/BRIEF.md, over HTTP
// only. It imports nothing from internal/. Run it with `make contract`.
package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var (
	baseURL = strings.TrimRight(envOr("BASE_URL", "http://localhost:8080"), "/")
	client  = &http.Client{Timeout: 10 * time.Second}
)

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func TestMain(m *testing.M) {
	res, err := client.Get(baseURL + "/readyz") //nolint:noctx // the client has a timeout
	if err != nil {
		fmt.Fprintf(os.Stderr, "contract: no server at %s: %v\n", baseURL, err)
		os.Exit(1)
	}
	_ = res.Body.Close()
	os.Exit(m.Run())
}

// TestBrief has one subtest per requirement, in the order of docs/BRIEF.md. M3,
// M4 and Hook_rider_offers wait for the real 30 and 60 seconds, and M5 for a quiet
// stream, so they run in parallel with each other, after the rest, so also after
// the load of G2.
func TestBrief(t *testing.T) {
	t.Run("M1_auth_and_roles", authAndRoles)
	t.Run("M2_order_state_machine", orderStateMachine)
	t.Run("M3_rider_locations", riderLocations)
	t.Run("M4_dispatch", dispatching)
	t.Run("M5_live_tracking", liveTracking)
	t.Run("M6_payments", payments)
	t.Run("M7_ai_support", pending("POST /api/support/ask"))
	t.Run("Docs", docs)
	t.Run("Hook_eval_actors", evalActors)
	t.Run("Hook_rider_offers", riderOffers)
	t.Run("G2_simulator", simulator)
}

// pending fails, always. A requirement passes only when its entry in TestBrief
// is replaced by a test of its behaviour; a route that exists is not enough.
// With FINISHED_ONLY=1, which CI uses, it is skipped instead.
func pending(routes ...string) func(*testing.T) {
	return func(t *testing.T) {
		if os.Getenv("FINISHED_ONLY") == "1" {
			t.Skip("not finished yet")
		}
		for _, route := range routes {
			method, path, _ := strings.Cut(route, " ")
			if res := call(t, method, path, "", nil); res.status == http.StatusNotFound {
				t.Errorf("not implemented: %s", route)
			} else {
				t.Errorf("no behaviour test yet: %s exists (%d)", route, res.status)
			}
		}
	}
}

func authAndRoles(t *testing.T) {
	email := func(role string) string {
		return fmt.Sprintf("%s-%d@contract.example.com", role, time.Now().UnixNano())
	}
	for _, role := range []string{"customer", "restaurant", "rider"} {
		t.Run("register_and_login_"+role, func(t *testing.T) {
			address := email(role)
			account := map[string]any{"role": role, "name": "Contract", "email": address, "password": "correct-horse"}
			if role == "restaurant" {
				account["location"] = map[string]float64{"lat": 12.9716, "lng": 77.5946}
			}
			created := call(t, "POST", "/api/auth/register", "", account)
			created.wantStatus(t, http.StatusCreated)
			created.wantToken(t)

			login := call(t, "POST", "/api/auth/login", "", map[string]any{"email": address, "password": "correct-horse"})
			login.wantStatus(t, http.StatusOK)
			login.wantToken(t)

			call(t, "POST", "/api/auth/register", "", account).wantError(t, http.StatusConflict)
			wrong := map[string]any{"email": address, "password": "wrong-password"}
			call(t, "POST", "/api/auth/login", "", wrong).wantError(t, http.StatusUnauthorized)
		})
	}
	t.Run("admin_signup_is_refused", func(t *testing.T) {
		admin := map[string]any{"role": "admin", "name": "Eve", "email": email("admin"), "password": "correct-horse"}
		call(t, "POST", "/api/auth/register", "", admin).wantError(t, http.StatusForbidden)
	})
	t.Run("invalid_input_names_the_fields", func(t *testing.T) {
		res := call(t, "POST", "/api/auth/register", "", map[string]any{"role": "customer", "email": "nope"})
		details := res.wantError(t, http.StatusBadRequest)
		fields, _ := details["fields"].(map[string]any)
		for _, name := range []string{"name", "email", "password"} {
			if fields[name] == nil {
				t.Errorf("nothing about %s in %v", name, details)
			}
		}
	})
	t.Run("one_error_format", func(t *testing.T) {
		call(t, "GET", "/api/no-such-path", "", nil).wantError(t, http.StatusNotFound)
		call(t, "GET", "/api/auth/login", "", nil).wantError(t, http.StatusMethodNotAllowed)
	})
	t.Run("protected_routes_check_token_and_role", func(t *testing.T) {
		c := newCity(t, 1, 1, 2)
		id := c.place(t, 0).ID
		order := "/api/orders/" + id
		call(t, "GET", order, "", nil).wantError(t, http.StatusUnauthorized)
		call(t, "GET", order, c.Customers[0].Token+"x", nil).wantError(t, http.StatusUnauthorized)
		call(t, "GET", order, c.Customers[0].Token, nil).wantStatus(t, http.StatusOK)
		call(t, "GET", order, c.Customers[1].Token, nil).wantError(t, http.StatusForbidden)
		// The right token, but a role that can't place orders.
		call(t, "POST", "/api/orders", c.Riders[0].Token, c.orderBody(1), "Idempotency-Key", unique("key")).
			wantError(t, http.StatusForbidden)
	})
}

func docs(t *testing.T) {
	page := call(t, "GET", "/docs", "", nil)
	page.wantStatus(t, http.StatusOK)
	if !bytes.Contains(page.body, []byte("swagger-ui")) {
		t.Error("/docs is not the API documentation")
	}
	spec := call(t, "GET", "/docs/openapi.yaml", "", nil)
	spec.wantStatus(t, http.StatusOK)
	if !bytes.HasPrefix(spec.body, []byte("openapi: 3")) {
		t.Error("/docs/openapi.yaml is not an OpenAPI 3 document")
	}
}

type response struct {
	status int
	body   []byte
	header http.Header
}

// call is send for the test's own goroutine: it ends the test when the server
// does not answer.
func call(t *testing.T, method, path, token string, body any, headers ...string) response {
	t.Helper()
	res, err := send(t.Context(), method, path, token, body, headers...)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// send sends body as JSON, or as it is when it is a string. headers alternate
// names and values.
func send(ctx context.Context, method, path, token string, body any, headers ...string) (response, error) {
	var reader io.Reader
	if raw, ok := body.(string); ok {
		reader = strings.NewReader(raw)
	} else if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return response{}, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	return response{res.StatusCode, b, res.Header}, err
}

func (r response) wantStatus(t *testing.T, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("got %d, want %d: %s", r.status, status, r.body)
	}
}

func (r response) wantToken(t *testing.T) {
	t.Helper()
	var body struct{ Token string }
	if err := json.Unmarshal(r.body, &body); err != nil || strings.Count(body.Token, ".") != 2 {
		t.Errorf("no JWT in the response (%v)", err)
	}
}

// wantError checks the status and the error envelope, and returns its details.
func (r response) wantError(t *testing.T, status int) map[string]any {
	t.Helper()
	r.wantStatus(t, status)
	var body struct {
		Error struct {
			Code      string         `json:"code"`
			Message   string         `json:"message"`
			Details   map[string]any `json:"details"`
			RequestID string         `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(r.body, &body); err != nil {
		t.Fatalf("not the error envelope: %s", r.body)
	}
	if e := body.Error; e.Code == "" || e.Message == "" || e.RequestID == "" || e.Details == nil {
		t.Errorf("the error envelope is incomplete: %s", r.body)
	}
	return body.Error.Details
}
