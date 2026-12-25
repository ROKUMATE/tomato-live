//go:build contract

package contract

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type live struct {
	Status string `json:"status"`
	Rider  *struct {
		ID    string   `json:"id"`
		Lat   *float64 `json:"lat"`
		Lng   *float64 `json:"lng"`
		Stale bool     `json:"stale"`
	} `json:"rider"`
	ETASeconds *int       `json:"eta_seconds"`
	ETAAt      *time.Time `json:"eta_at"`
}

type trackEvent struct {
	name    string
	Type    string `json:"type"`
	OrderID string `json:"order_id"`

	RiderName   *string    `json:"rider_name"`
	StopsBefore *int       `json:"stops_before"`
	PlacedAt    *time.Time `json:"placed_at"`
	ReadyAt     *time.Time `json:"ready_at"`
	PickedUpAt  *time.Time `json:"picked_up_at"`
	live
}

// stream is what a customer sees of an order. events is closed when the server
// ends the stream.
type stream struct {
	t      *testing.T
	events chan trackEvent
	beats  atomic.Int32
}

// follow connects like a browser does, which can only put its token in the URL.
func follow(t *testing.T, order, token string) *stream {
	t.Helper()
	s, err := followWith(t, &http.Client{}, order, token)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// followWith is follow for any goroutine. client must not have a time limit.
func followWith(t *testing.T, client *http.Client, order, token string) (*stream, error) {
	req, err := http.NewRequestWithContext(t.Context(), "GET", baseURL+"/api/orders/"+order+"/track?access_token="+token, nil)
	if err != nil {
		return nil, errors.New("bad URL")
	}
	res, err := client.Do(req)
	if err != nil {
		if inner := errors.Unwrap(err); inner != nil {
			err = inner // the outer one has the URL in it, and so the token
		}
		return nil, fmt.Errorf("can't connect to the stream: %w", err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	if kind := res.Header.Get("Content-Type"); res.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "text/event-stream") {
		return nil, fmt.Errorf("got %d, %s", res.StatusCode, kind)
	}
	s := &stream{t: t, events: make(chan trackEvent, 1000)}
	go func() {
		defer close(s.events)
		var name string
		for lines := bufio.NewScanner(res.Body); lines.Scan(); {
			line := lines.Text()
			if strings.HasPrefix(line, ":") {
				s.beats.Add(1)
			}
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				name = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				e := trackEvent{name: name}
				if err := json.Unmarshal([]byte(v), &e); err != nil {
					t.Errorf("%v: %s", err, v)
				}
				s.events <- e
			}
		}
	}()
	return s, nil
}

// next returns the next event of a kind. It fails when another status comes first.
func (s *stream) next(kind, status string) trackEvent {
	s.t.Helper()
	timeout := time.After(soon)
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				s.t.Fatalf("the stream ended before %s %s", kind, status)
			}
			if e.name != e.Type || e.OrderID == "" || e.ETASeconds == nil || *e.ETASeconds < 0 || e.ETAAt == nil {
				s.t.Errorf("event %q is not the whole state: %+v", e.name, e)
			}
			if e.Type == kind && e.Status == status {
				return e
			}
			if e.Type != "location" && e.Type != "eta" {
				s.t.Fatalf("got %s %s, want %s %s", e.Type, e.Status, kind, status)
			}
		case <-timeout:
			s.t.Fatalf("no %s %s within %v", kind, status, soon)
		}
	}
}

func liveTracking(t *testing.T) {
	t.Parallel()
	t.Run("from_placed_to_delivered", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 1, 1, 1)
		customer, kitchen, rider := c.Customers[0], c.Restaurants[0], c.Riders[0]
		o := c.place(t, 0)
		s := follow(t, o.ID, customer.Token)
		if first := s.next("snapshot", "PLACED"); first.OrderID != o.ID || first.Rider != nil {
			t.Errorf("the snapshot is %+v", first)
		}
		sendEvent(t, unique("evt"), o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
		s.next("status", "ACCEPTED")
		ping(t, rider, c.near)
		setStatus(t, o.ID, "READY", kitchen.Token).wantStatus(t, http.StatusOK)
		s.next("status", "READY")
		answer(t, rider, waitForOffer(t, rider, o.ID, soon), "accept").wantStatus(t, http.StatusOK)
		if e := s.next("rider_assigned", "READY"); e.Rider == nil || e.Rider.ID != rider.ID {
			t.Errorf("the event does not name the rider: %+v", e.Rider)
		}
		setStatus(t, o.ID, "PICKED_UP", rider.Token).wantStatus(t, http.StatusOK)
		s.next("status", "PICKED_UP")

		// The customer lives 1500 m north of near.
		var etas []int
		for metres := 0.0; metres <= 1500; metres += 500 {
			at := c.near.north(metres)
			ping(t, rider, at)
			for {
				e := s.next("location", "PICKED_UP")
				if e.Rider == nil || e.Rider.Lat == nil || e.Rider.Lng == nil || e.Rider.Stale {
					t.Fatalf("a location event without a fresh location: %+v", e.Rider)
				}
				if d := *e.Rider.Lat - at.Lat; d > -1e-6 && d < 1e-6 {
					etas = append(etas, *e.ETASeconds)
					break
				}
			}
			if metres > 0 { // the first ping is from where they were, so nothing changed
				s.next("eta", "PICKED_UP")
			}
		}
		for i := 1; i < len(etas); i++ {
			if etas[i] >= etas[i-1] {
				t.Errorf("the rider comes nearer, but the ETA goes %v", etas)
				break
			}
		}
		// GET shows the same.
		got := parse[live](t, call(t, "GET", "/api/orders/"+o.ID, customer.Token, nil), http.StatusOK)
		if got.Rider == nil || got.Rider.ID != rider.ID || got.Rider.Lat == nil || got.ETASeconds == nil {
			t.Errorf("GET shows %+v", got)
		}

		setStatus(t, o.ID, "DELIVERED", rider.Token).wantStatus(t, http.StatusOK)
		if last := s.next("status", "DELIVERED"); *last.ETASeconds != 0 {
			t.Errorf("the ETA of a delivered order is %d", *last.ETASeconds)
		}
		select {
		case e, ok := <-s.events:
			if ok {
				t.Errorf("after DELIVERED came %+v", e)
			}
		case <-time.After(soon):
			t.Error("the stream goes on after DELIVERED")
		}
	})
	t.Run("who_may_follow", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 1, 2, 2)
		id := c.place(t, 0).ID
		path := "/api/orders/" + id + "/track"
		call(t, "GET", path, "", nil).wantError(t, http.StatusUnauthorized)
		call(t, "GET", path+"?access_token=nonsense", "", nil).wantError(t, http.StatusUnauthorized)
		for _, other := range []account{c.Customers[1], c.Restaurants[1], c.Riders[0]} {
			call(t, "GET", path, other.Token, nil).wantError(t, http.StatusForbidden)
			call(t, "GET", path+"?access_token="+other.Token, "", nil).wantError(t, http.StatusForbidden)
		}
		call(t, "GET", "/api/orders/00000000-0000-4000-8000-000000000000/track", c.Customers[0].Token, nil).
			wantError(t, http.StatusNotFound)
		// The token in the URL is for the stream alone.
		call(t, "GET", "/api/orders/"+id+"?access_token="+c.Customers[0].Token, "", nil).wantError(t, http.StatusUnauthorized)
		follow(t, id, c.Restaurants[0].Token).next("snapshot", "PLACED")
	})
	t.Run("a_quiet_stream_stays_open", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 0, 1, 1)
		o := c.place(t, 0)
		s := follow(t, o.ID, c.Customers[0].Token)
		s.next("snapshot", "PLACED")
		time.Sleep(40 * time.Second)
		if s.beats.Load() < 2 {
			t.Errorf("%d heartbeats in 40s", s.beats.Load())
		}
		sendEvent(t, unique("evt"), o.ID, o.Total.String()).wantStatus(t, http.StatusOK)
		s.next("status", "ACCEPTED")
	})
	t.Run("ends_with_a_cancellation", func(t *testing.T) {
		t.Parallel()
		c := newCity(t, 0, 1, 1)
		o := c.place(t, 0)
		s := follow(t, o.ID, c.Customers[0].Token)
		s.next("snapshot", "PLACED")
		setStatus(t, o.ID, "CANCELLED", c.Customers[0].Token).wantStatus(t, http.StatusOK)
		ctx, cancel := context.WithTimeout(t.Context(), soon)
		defer cancel()
		for last := ""; ; {
			select {
			case e, ok := <-s.events:
				if !ok {
					if last != "CANCELLED" {
						t.Errorf("the last status is %q", last)
					}
					return
				}
				last = e.Status
			case <-ctx.Done():
				t.Fatal("the stream goes on after CANCELLED")
			}
		}
	})
}
