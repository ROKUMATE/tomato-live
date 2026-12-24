package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/logging"
)

// Not parallel: it takes over the logger of the process.
func TestHangUpIsNotAServerError(t *testing.T) {
	var logs lockedBuffer
	before := slog.Default()
	slog.SetDefault(logging.New(&logs, slog.LevelDebug))
	defer slog.SetDefault(before)

	a := newAPI(t)
	// The client is still there, but something of ours was cancelled.
	a.router.Get("/test/our-own-fault", func(w http.ResponseWriter, r *http.Request) {
		respond.Error(r.Context(), w, fmt.Errorf("our own: %w", context.Canceled))
	})
	// The client hangs up, and something else broke at the same time.
	a.router.Get("/test/both", func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		respond.Error(r.Context(), w, errors.New("a real failure"))
	})
	// What the read limit of the server does to a slow request.
	a.router.Get("/test/cancelled-by-us", func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
		<-r.Context().Done()
		respond.Error(r.Context(), w, r.Context().Err())
	})
	base, stop := a.serve(t)
	c := a.city(t, 1, 1, 1)
	order := a.newOrder(t, c.Customers[0], c.Restaurants[0].ID)

	// Go's client repeats a GET when a connection that it used before is cut.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	send := func(ctx context.Context, id, path, token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Request-ID", id)
		res, err := client.Do(req) //nolint:bodyclose // both callers do
		return res, err
	}
	hangUp := func(id, path, token string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		if res, err := send(ctx, id, path, token); err == nil {
			_ = res.Body.Close()
			t.Errorf("%s was answered with %d before the client could hang up", path, res.StatusCode)
		}
	}

	// The query waits for the lock until its client has gone.
	tx, err := a.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `LOCK TABLE orders IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	hangUp("gone", "/api/orders/"+order.ID.String(), c.Customers[0].Token)
	_ = tx.Rollback(t.Context())
	hangUp("gone-and-broken", "/test/both", "")

	res, err := send(t.Context(), "still-here", "/test/our-own-fault", "")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusInternalServerError {
		t.Errorf("a cancellation of our own is a %d for a client who is still there", res.StatusCode)
	}
	if res, err := send(t.Context(), "cut", "/test/cancelled-by-us", ""); err == nil {
		_ = res.Body.Close()
		t.Errorf("a client who is still there got an empty %d instead of a cut connection", res.StatusCode)
	}
	stop()

	type line struct {
		Level, Msg string
		RequestID  string `json:"request_id"`
		Status     int
	}
	got := map[string][]line{}
	for _, raw := range bytes.Split([]byte(logs.String()), []byte("\n")) {
		var l line
		if json.Unmarshal(raw, &l) == nil && l.RequestID != "" {
			got[l.RequestID] = append(got[l.RequestID], l)
		}
	}
	for id, want := range map[string]struct {
		status int
		level  string // the worst one
	}{"gone": {499, "INFO"}, "cut": {499, "INFO"}, "still-here": {500, "ERROR"}, "gone-and-broken": {500, "ERROR"}} {
		requests, worst := 0, "INFO"
		for _, l := range got[id] {
			if l.Msg == "request" {
				requests++
				if l.Status != want.status || l.Level != "INFO" {
					t.Errorf("%s: logged as %d at %s, want %d at INFO", id, l.Status, l.Level, want.status)
				}
			}
			if l.Level != "INFO" {
				worst = l.Level
			}
		}
		if requests != 1 || worst != want.level {
			t.Errorf("%s: %d request lines, worst level %s, want 1 and %s: %+v", id, requests, worst, want.level, got[id])
		}
	}
	if strings.Contains(logs.String(), `"panic"`) {
		t.Error("the cut connection was logged as a panic")
	}
}
