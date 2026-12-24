package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	epTrack = "GET /api/orders/:id/track"
	// How long the last events may take. The server reads an order again every 5s,
	// in case Redis lost a message.
	lastEvents = 10 * time.Second
)

// sighting is one event of a stream.
type sighting struct {
	at           moment
	kind, status string
	rider        string
	place        point // of a location event
}

// trip is what one customer saw of their order.
type trip struct {
	order  string
	joined moment // the stream was open
	events []sighting
	// gaps are the indexes in events where the connection was new. A network that
	// fails is not the server's mistake, so nothing before a gap can be missed.
	gaps  []int
	ended moment // the server closed the stream
}

// ping is a position that a rider sent, and that the server took.
type ping struct {
	rider string
	sent  moment
	at    point
	moved bool // since the ping before
}

// follow opens the stream of an order, and waits for the first event. After that
// it goes on by itself until the server ends the stream, or ctx is cancelled.
func (s *sim) follow(ctx context.Context, order, token string) {
	t := &trip{order: order}
	s.h.update(func() { s.h.trips = append(s.h.trips, t) })
	first := make(chan struct{})
	s.following.Go(func() {
		seen := false
		saw := func() {
			if !seen {
				seen = true
				close(first)
			}
		}
		defer saw()
		for try := 1; ctx.Err() == nil; try++ {
			ended, fatal := s.watch(ctx, t, token, saw)
			if ended || fatal || (!seen && try == attempts) {
				return
			}
			time.Sleep(retryPause)
		}
	})
	select {
	case <-first:
	case <-time.After(timeout):
	}
}

// watch reads one connection. ended means that the server closed the stream, and
// fatal that there is no point in trying again.
func (s *sim) watch(ctx context.Context, t *trip, token string, saw func()) (ended, fatal bool) {
	r := request{endpoint: epTrack, ids: []string{t.order}, token: token}
	_, path, _ := strings.Cut(r.String(), " ")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.api.base+path, nil)
	if err != nil {
		return false, true
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := s.api.streams.Do(req)
	if err != nil {
		return false, false
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		if res.StatusCode >= 500 {
			s.api.failed(r, res.StatusCode, body, res.Header)
			return false, false // may pass
		}
		s.expect(r, t.order, "", []answer{{status: res.StatusCode, body: body, tries: 1}}, http.StatusOK)
		return false, true
	}
	s.h.update(func() {
		if t.joined == 0 {
			t.joined = s.now()
		} else {
			t.gaps = append(t.gaps, len(t.events))
		}
	})

	lines := bufio.NewReader(res.Body)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			// A stream that the server ended is complete. Anything else is the network.
			if errors.Is(err, io.EOF) && ctx.Err() == nil {
				s.h.update(func() { t.ended = s.now() })
				return true, false
			}
			return false, false
		}
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok {
			continue
		}
		at := s.now()
		var body struct {
			Type, Status string
			Rider        *struct {
				ID       string
				Lat, Lng *float64
			}
		}
		if err := json.Unmarshal(data, &body); err != nil {
			s.h.mistake(violation{rule: unexpectedAnswer, orders: []string{t.order}, detail: fmt.Sprintf("%s: %.300s", r, data)})
			continue
		}
		e := sighting{at: at, kind: body.Type, status: body.Status}
		if body.Rider != nil {
			e.rider = body.Rider.ID
			if body.Rider.Lat != nil && body.Rider.Lng != nil {
				e.place = point{*body.Rider.Lat, *body.Rider.Lng}
			}
		}
		s.h.update(func() { t.events = append(t.events, e) })
		saw()
	}
}
