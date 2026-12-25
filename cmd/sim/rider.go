package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"time"
)

const (
	pingEvery = 5 * time.Second
	pollEvery = time.Second
	stepEvery = 100 * time.Millisecond
	// A late accept comes this long after the rider first saw the offer. They saw it
	// after it was made, so its 30 seconds are over, whatever the clocks say.
	lateAfter = 31 * time.Second
)

// rider is one simulated rider. One goroutine owns it.
type rider struct {
	account
	sim  *sim
	dice *rand.Rand

	at    point
	stops []stop            // where they still have to go
	open  map[string]*offer // the offers in the last poll, by id
	tardy []tardy
	last  *point // where the ping before was sent from
	poll  moment // when the last poll that was answered was sent
}

type stop struct {
	order   string
	at      point
	dropoff *point // nil when this is the dropoff
}

type offerBody struct {
	OfferID string `json:"offer_id"`
	OrderID string `json:"order_id"`
	Pickup  point  `json:"pickup"`
	Dropoff point  `json:"dropoff"`

	BatchedWith string `json:"batched_with"` // null reads as ""
	Surge       bool   `json:"surge"`
}

// tardy is an offer that will be accepted too late.
type tardy struct {
	offerBody
	*offer
	due time.Time
}

// work goes on until stop is closed. It calls online after the first ping.
func (r *rider) work(online func(), stop <-chan struct{}) {
	r.ping()
	online()
	last := time.Now()
	// Not everybody at the same moment.
	ping := last.Add(time.Duration(r.dice.Float64() * float64(pingEvery)))
	poll := last.Add(time.Duration(r.dice.Float64() * float64(pollEvery)))
	tick := time.NewTicker(stepEvery)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		now := time.Now()
		r.ride(now.Sub(last))
		last = now
		if !now.Before(ping) {
			ping = now.Add(pingEvery)
			r.ping()
		}
		if !now.Before(poll) {
			poll = now.Add(pollEvery)
			r.look()
		}
		for len(r.tardy) > 0 && !now.Before(r.tardy[0].due) {
			r.accept(r.tardy[0].offerBody, r.tardy[0].offer)
			r.tardy = r.tardy[1:]
		}
	}
}

func (r *rider) ping() {
	h, at := r.sim.h, r.at
	req := request{endpoint: epLocation, ids: []string{r.ID}, token: r.Token, body: at}
	p := ping{rider: r.ID, sent: r.sim.now(), at: at, moved: r.last == nil || *r.last != at}
	a := r.sim.api.send(req)
	if r.sim.expect(req, "", r.ID, []answer{a}, http.StatusOK) {
		r.last = &at
		if a.tries == 1 { // of a repeated one we can't tell when it arrived
			h.update(func() { h.pings = append(h.pings, p) })
		}
	}
}

// look polls the offers, and decides about the new ones.
func (r *rider) look() {
	s := r.sim
	sent := s.now()
	req := request{endpoint: epOffers, ids: []string{r.ID}, token: r.Token}
	a := s.api.send(req)
	if !s.expect(req, "", r.ID, []answer{a}, http.StatusOK) {
		return
	}
	var body struct{ Offers []offerBody }
	if err := json.Unmarshal(a.body, &body); err != nil {
		s.h.mistake(violation{rule: unexpectedAnswer, riders: []string{r.ID}, detail: fmt.Sprintf("%s: %.300s", req, a.body)})
		return
	}
	now := s.now()
	open := map[string]*offer{}
	var fresh []offerBody
	for _, b := range body.Offers {
		f := r.open[b.OfferID]
		if f == nil {
			f = &offer{id: b.OfferID, order: b.OrderID, rider: r.ID, before: r.poll, seen: now, batchedWith: b.BatchedWith, surge: b.Surge}
			s.h.offered(f)
			fresh = append(fresh, b)
		}
		open[b.OfferID] = f
	}
	s.h.update(func() {
		for id, f := range r.open {
			if open[id] == nil && f.accepted == 0 {
				f.gone = now
			}
		}
	})
	r.open, r.poll = open, sent

	for _, b := range fresh {
		f := open[b.OfferID]
		switch dice := r.dice.Float64(); {
		case dice < s.ignoreRate:
		case dice < s.ignoreRate+s.lateRate:
			s.h.update(func() { f.late = true })
			r.tardy = append(r.tardy, tardy{b, f, time.Now().Add(lateAfter)})
		default:
			r.accept(b, f)
		}
	}
}

// accept takes the order, unless the offer has run out.
func (r *rider) accept(b offerBody, f *offer) {
	s := r.sim
	req := request{endpoint: epAccept, ids: []string{r.ID, b.OfferID}, token: r.Token}
	answers := s.api.both(req, s.twice(r.dice, &s.repeats.accepts))
	if !s.expect(req, b.OrderID, r.ID, answers, http.StatusOK, http.StatusConflict) {
		return
	}
	if first, last := answers[0].status, answers[len(answers)-1].status; first != last {
		s.h.mistake(violation{
			rule: unexpectedAnswer, orders: []string{b.OrderID}, riders: []string{r.ID},
			detail: fmt.Sprintf("%s: two accepts of one offer got %d and %d", req, first, last),
		})
	}
	if !slices.ContainsFunc(answers, func(a answer) bool { return a.status == http.StatusOK }) {
		return
	}
	s.h.update(func() { f.accepted = s.now() })
	r.stops = append(r.stops, stop{order: b.OrderID, at: b.Pickup, dropoff: &b.Dropoff})
}

// ride moves towards the nearest stop for as long as time went by.
func (r *rider) ride(elapsed time.Duration) {
	if len(r.stops) == 0 {
		return
	}
	next, distance := 0, math.Inf(1)
	for i, to := range r.stops {
		if d := math.Hypot(r.at.to(to.at)); d < distance {
			next, distance = i, d
		}
	}
	to := r.stops[next]
	if step := r.sim.speed * elapsed.Seconds(); step < distance {
		north, east := r.at.to(to.at)
		r.at = r.at.add(north*step/distance, east*step/distance)
		return
	}
	r.at = to.at
	r.stops = slices.Delete(r.stops, next, next+1)
	if to.dropoff != nil {
		r.pickUp(to)
	} else {
		r.deliver(to.order)
	}
}

func (r *rider) pickUp(at stop) {
	if r.sim.move(at.order, "PICKED_UP", r.Token, r.ID) {
		r.stops = append(r.stops, stop{order: at.order, at: *at.dropoff})
		return
	}
	r.sim.h.update(func() { r.sim.h.orders[at.order].stuck = true })
}

func (r *rider) deliver(id string) {
	h := r.sim.h
	var o *order
	h.update(func() { o = h.orders[id]; o.ended = r.sim.now() })
	delivered := r.sim.move(id, "DELIVERED", r.Token, r.ID)
	h.update(func() {
		if delivered {
			o.closed = r.sim.now()
		} else {
			o.stuck = true
		}
	})
}
