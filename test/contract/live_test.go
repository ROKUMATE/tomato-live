//go:build contract && live

package contract

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLive checks what only a deployment can get wrong: a proxy that collects
// events, a limit on open connections, ports that are open to the internet.
// scripts/verify-live.sh runs it.
func TestLive(t *testing.T) {
	t.Run("events_arrive_one_at_a_time", eventsOneAtATime)
	t.Run("many_open_streams", manyOpenStreams)
	for _, port := range []string{"5432", "6379", "8080"} {
		t.Run("port_"+port+"_is_closed", func(t *testing.T) { portIsClosed(t, port) })
	}
}

// eventsOneAtATime moves a rider once per second. A proxy that buffers would
// deliver several events together, so each one has to be here before the next ping.
func eventsOneAtATime(t *testing.T) {
	c := newCity(t, 1, 1, 1)
	rider := c.Riders[0]
	ping(t, rider, c.near)
	o := c.ready(t)
	answer(t, rider, waitForOffer(t, rider, o.ID, soon), "accept").wantStatus(t, http.StatusOK)
	s := follow(t, o.ID, c.Customers[0].Token)
	s.next("snapshot", "READY")

	const every = time.Second
	var slowest time.Duration
	for i := 1; i <= 10; i++ {
		at := c.near.north(float64(10 * i))
		sent := time.Now()
		ping(t, rider, at)
		for arrived := false; !arrived; {
			select {
			case e, ok := <-s.events:
				if !ok {
					t.Fatal("the stream ended")
				}
				if e.Type == "location" && e.Rider != nil && e.Rider.Lat != nil {
					d := *e.Rider.Lat - at.Lat
					arrived = d > -1e-6 && d < 1e-6
				}
			case <-time.After(time.Until(sent.Add(every))):
				t.Fatalf("the event of ping %d was not here after %v, when the next ping was due", i, every)
			}
		}
		slowest = max(slowest, time.Since(sent))
		time.Sleep(time.Until(sent.Add(every)))
	}
	t.Logf("10 pings, 10 events, the slowest %v after its ping was sent", slowest.Round(time.Millisecond))
	for _, status := range []string{"PICKED_UP", "DELIVERED"} { // leave nothing behind
		setStatus(t, o.ID, status, rider.Token).wantStatus(t, http.StatusOK)
	}
}

// manyOpenStreams has 300 customers follow an order for a minute, each over a
// connection of their own, like 300 phones. Then every one of them must still hear
// that the order was cancelled.
func manyOpenStreams(t *testing.T) {
	const count, open, beats = 300, time.Minute, 3 // a heartbeat comes every 15s
	c := newCity(t, 0, 1, count)
	// An empty TLSNextProto turns HTTP/2 off, which would share connections.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	transport.ForceAttemptHTTP2 = false
	t.Cleanup(transport.CloseIdleConnections)
	streams := &http.Client{Transport: transport}

	var mu sync.Mutex
	problems := map[string]int{}
	problem := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		problems[fmt.Sprintf(format, args...)]++
	}
	// all runs work for every customer, 30 at a time.
	all := func(work func(i int)) {
		var wg sync.WaitGroup
		slots := make(chan struct{}, 30)
		for i := range count {
			slots <- struct{}{}
			wg.Go(func() { defer func() { <-slots }(); work(i) })
		}
		wg.Wait()
	}

	orders, followed := make([]string, count), make([]*stream, count)
	for i := range count {
		orders[i] = c.place(t, i).ID
	}
	all(func(i int) {
		var err error
		if followed[i], err = followWith(t, streams, orders[i], c.Customers[i].Token); err != nil {
			problem("%v", err)
		}
	})
	time.Sleep(open)
	var alive int
	for _, s := range followed {
		if s == nil {
			continue
		}
		select {
		case e, ok := <-s.events:
			if !ok || e.Type != "snapshot" {
				problem("no snapshot")
			}
		default:
			problem("no snapshot")
		}
		if n := s.beats.Load(); n < beats {
			problem("only %d heartbeats in %v", n, open)
		} else {
			alive++
		}
	}
	all(func(i int) {
		if followed[i] == nil {
			return
		}
		res, err := send(t.Context(), "POST", "/api/orders/"+orders[i]+"/status", c.Customers[i].Token, map[string]string{"status": "CANCELLED"})
		if err != nil || res.status != http.StatusOK {
			problem("could not cancel: %d, %v", res.status, err)
			return
		}
		timeout := time.After(soon)
		for {
			select {
			case e, ok := <-followed[i].events:
				if !ok {
					problem("the stream ended without the last status")
					return
				}
				if e.Status == "CANCELLED" {
					return
				}
			case <-timeout:
				problem("nothing about the cancellation within %v", soon)
				return
			}
		}
	})
	t.Logf("%d of %d streams were alive after %v", alive, count, open)
	for what, n := range problems {
		t.Errorf("%d times: %s", n, what)
	}
}

// portIsClosed first reaches the server on its own port. Otherwise a server that is
// down, or a name that doesn't exist, would look as if its ports were closed.
func portIsClosed(t *testing.T, port string) {
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	own := u.Port()
	if own == "" {
		own = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if own == port {
		t.Fatalf("BASE_URL itself uses port %s", port)
	}
	dial := func(port string) error {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(t.Context(), "tcp", net.JoinHostPort(strings.Trim(u.Hostname(), "[]"), port))
		if err == nil {
			_ = conn.Close()
		}
		return err
	}
	if err := dial(own); err != nil {
		t.Fatalf("can't reach the server at all: %v", err)
	}
	if err := dial(port); err == nil {
		t.Errorf("port %s is open", port)
	} else {
		t.Logf("port %s: %v", port, err)
	}
}
