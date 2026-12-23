package race

import (
	"context"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

// crowd is a group of simulated riders. They ping, poll their offers, and
// accept, ignore or nearly miss them. What they accept they deliver.
type crowd struct {
	w         *world
	skew      time.Duration // how far the database clock is ahead of ours
	pingEvery time.Duration
	ignore    float64       // share of offers that get no answer
	lastGasp  float64       // share accepted right around the deadline
	ridesFor  time.Duration // from accept to delivery, or up to twice that
	// departure is when the first delivery may start: when it is closed. Until then
	// the riders fill up, however slow the machine is. nil means at once.
	departure chan struct{}

	mu      sync.Mutex
	winners map[uuid.UUID]uuid.UUID // order to the rider whose accept got a 200
	torn    map[uuid.UUID]bool      // parallel accepts of one offer got different answers

	ignored, late, inTimeAtLast, delivered atomic.Int64

	stopRiding func()
}

func (w *world) newCrowd() *crowd {
	before := time.Now()
	db := scan[time.Time](w, `SELECT clock_timestamp()`)
	return &crowd{
		w: w, skew: db.Sub(before.Add(time.Since(before) / 2)), pingEvery: 500 * time.Millisecond, ridesFor: 50 * time.Millisecond,
		winners: map[uuid.UUID]uuid.UUID{}, torn: map[uuid.UUID]bool{},
	}
}

func jitter(d time.Duration) time.Duration { return rand.N(d) } //nolint:gosec // simulated people

// ride lets riders work until stop, which waits for their last deliveries.
func (c *crowd) ride(at map[actor]geo.Point) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for rider, place := range at {
		wg.Go(func() { c.work(ctx, &wg, rider, place) })
	}
	c.stopRiding = sync.OnceFunc(func() { cancel(); wg.Wait() })
	c.w.t.Cleanup(c.stopRiding)
}

func (c *crowd) work(ctx context.Context, wg *sync.WaitGroup, rider actor, place geo.Point) {
	seen := map[uuid.UUID]bool{}
	pinged := time.Now().Add(-jitter(c.pingEvery)) // not all at once
	for ctx.Err() == nil {
		if time.Since(pinged) >= c.pingEvery {
			pinged = time.Now()
			c.w.ping(rider, place)
		}
		for _, o := range c.w.offers(rider) {
			if !seen[o.OfferID] {
				seen[o.OfferID] = true
				wg.Go(func() { c.handle(rider, o) })
			}
		}
		// Polling faster only adds load. A hundred riders at 20ms kept a small CI
		// machine so busy that the workers ran out of time.
		time.Sleep(100*time.Millisecond + jitter(100*time.Millisecond))
	}
}

func (c *crowd) handle(rider actor, o offer) {
	dice := rand.Float64() //nolint:gosec // as above
	lastGasp := false
	switch {
	case dice < c.ignore:
		c.ignored.Add(1)
		return
	case dice < c.ignore+c.lastGasp:
		lastGasp = true
		deadline := o.ExpiresAt.Add(-c.skew)
		time.Sleep(time.Until(deadline) + jitter(80*time.Millisecond) - 60*time.Millisecond)
	default:
		time.Sleep(jitter(80 * time.Millisecond))
	}

	const taps = 3
	var statuses [taps]int
	var codes [taps]string
	inParallel(taps, func(i int) { statuses[i], codes[i] = c.w.accept(rider, o.OfferID) })
	won, lost := 0, 0
	for i, status := range statuses {
		switch {
		case status == http.StatusOK:
			won++
		case status == http.StatusConflict && (codes[i] == "OFFER_EXPIRED" || codes[i] == "OFFER_NOT_AVAILABLE"):
			lost++
			if codes[i] == "OFFER_EXPIRED" {
				c.late.Add(1)
			}
		default:
			c.w.t.Errorf("accept: got %d %s", status, codes[i])
		}
	}
	if won == 0 {
		return
	}
	if lastGasp {
		c.inTimeAtLast.Add(1)
	}
	c.mu.Lock()
	if other, taken := c.winners[o.OrderID]; taken {
		c.w.t.Errorf("order %s was accepted by both %s and %s", o.OrderID, other, rider.ID)
	}
	c.winners[o.OrderID] = rider.ID
	c.torn[o.OrderID] = c.torn[o.OrderID] || lost > 0
	c.mu.Unlock()
	c.deliver(rider, o.OrderID)
}

// deliver takes the order to the customer, unless it was cancelled.
func (c *crowd) deliver(rider actor, order uuid.UUID) {
	if c.departure != nil {
		<-c.departure
	}
	time.Sleep(c.ridesFor/2 + jitter(c.ridesFor/2))
	switch code := c.w.setStatus(order, "PICKED_UP", rider.Token); code {
	case http.StatusOK:
	case http.StatusConflict:
		return // cancelled
	default:
		c.w.t.Errorf("PICKED_UP: got %d", code)
		return
	}
	time.Sleep(c.ridesFor/2 + jitter(c.ridesFor/2))
	if code := c.w.setStatus(order, "DELIVERED", rider.Token); code != http.StatusOK {
		c.w.t.Errorf("DELIVERED: got %d", code)
		return
	}
	c.delivered.Add(1)
}
