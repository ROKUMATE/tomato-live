package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	maxCustomers  = 50
	dropRadius    = 2000.0 // metres from near
	startRadius   = 1000.0 // the same for the riders
	repeatRate    = 0.05   // creates, webhooks and accepts sent twice at once
	progressEvery = 10 * time.Second

	// With --clusters.
	burstSize     = 6
	burstLasts    = 2 * time.Second
	burstKitchens = 3
	burstRadius   = 400.0 // metres around the place that the burst is for
)

type point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

const metresPerDegree = 111_320

func (p point) add(north, east float64) point {
	return point{p.Lat + north/metresPerDegree, p.Lng + east/(metresPerDegree*math.Cos(p.Lat*math.Pi/180))}
}

// to returns how many metres q is north and east of p.
func (p point) to(q point) (north, east float64) {
	return (q.Lat - p.Lat) * metresPerDegree, (q.Lng - p.Lng) * metresPerDegree * math.Cos(p.Lat*math.Pi/180)
}

func (p point) randomWithin(radius float64, dice *rand.Rand) point {
	sin, cos := math.Sincos(2 * math.Pi * dice.Float64())
	r := radius * math.Sqrt(dice.Float64())
	return p.add(r*cos, r*sin)
}

type account struct {
	ID       string `json:"id"`
	Token    string `json:"token"`
	Capacity int    `json:"capacity"`
}

// sim is one run.
type sim struct {
	options
	run   string // makes keys and event ids unique, also between runs with the same seed
	start time.Time
	api   *api
	h     *history

	repeats struct {
		sync.Mutex
		creates, webhooks, accepts int
	}
	restaurants, customers []account
	// The customers who follow their orders, until stopFollowing.
	following     sync.WaitGroup
	followers     context.Context
	stopFollowing context.CancelFunc
}

func (s *sim) now() moment { return time.Since(s.start) }

// dice returns a source of its own for every order and every rider. So a seed
// gives the same choices, however the goroutines run.
func (s *sim) dice(stream uint64) *rand.Rand {
	return rand.New(rand.NewPCG(s.seed, stream)) //nolint:gosec // simulated people
}

// simulate runs the whole thing. It fails only when it could not start.
func (s *sim) simulate() error {
	s.followers, s.stopFollowing = context.WithCancel(context.Background())
	defer s.stopFollowing()
	riders, err := s.createActors()
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	var working, online sync.WaitGroup
	for _, r := range riders {
		online.Add(1)
		working.Go(func() { r.work(online.Done, stop) })
	}
	online.Wait() // the first order must find somebody

	log.Printf("%d riders are online, %d orders arrive over %v", len(riders), s.orders, s.duration)
	var arriving sync.WaitGroup
	began := time.Now()
	for i := range s.orders {
		dice := s.dice(uint64(i))
		due := s.due(i, dice)
		arriving.Go(func() {
			time.Sleep(time.Until(began.Add(due)))
			s.place(i+1, dice)
		})
	}
	ordered := make(chan struct{})
	go func() { arriving.Wait(); close(ordered) }()
	s.waitForTheEnd(ordered)
	close(stop)
	working.Wait()
	s.askForOrders()
	s.waitForFollowers()
	return nil
}

// due returns when an order is placed, counted from the first one. i starts at 0.
func (s *sim) due(i int, dice *rand.Rand) time.Duration {
	each := float64(s.duration) / float64(s.orders)
	if s.clusters {
		return time.Duration(float64(i-i%burstSize)*each + dice.Float64()*float64(burstLasts))
	}
	return time.Duration((float64(i) + dice.Float64()) * each)
}

// trip picks the restaurant and the customer's place. i starts at 0. All orders of a
// burst throw the same dice for what they have in common.
func (s *sim) trip(i int, dice *rand.Rand) (kitchen account, dropoff point) {
	if s.clusters {
		common := s.dice(2<<32 + uint64(i/burstSize)) //nolint:gosec // i is not negative
		kitchen = s.restaurants[common.IntN(min(burstKitchens, len(s.restaurants)))]
		return kitchen, s.near.randomWithin(dropRadius-burstRadius, common).randomWithin(burstRadius, dice)
	}
	return s.restaurants[dice.IntN(len(s.restaurants))], s.near.randomWithin(dropRadius, dice)
}

// waitForFollowers lets the streams of delivered orders end by themselves.
func (s *sim) waitForFollowers() {
	done := make(chan struct{})
	go func() { s.following.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(lastEvents):
	}
	s.stopFollowing()
	<-done
}

// createActors makes everybody in one call, so that the server treats them as one
// test run.
func (s *sim) createActors() ([]*rider, error) {
	a := s.api.send(request{endpoint: epActors, body: map[string]any{
		"riders": s.riders, "restaurants": s.kitchens, "customers": min(s.orders, maxCustomers),
		"near": s.near, "rider_capacity": s.capacity,
	}})
	if a.status == http.StatusNotFound {
		return nil, errors.New("POST /api/eval/actors is a 404: is EVAL_MODE on?")
	}
	if a.status != http.StatusCreated {
		return nil, fmt.Errorf("POST /api/eval/actors: %s", a.problem())
	}
	var actors struct{ Riders, Restaurants, Customers []account }
	if err := json.Unmarshal(a.body, &actors); err != nil {
		return nil, fmt.Errorf("POST /api/eval/actors: %w", err)
	}
	if len(actors.Riders) != s.riders || len(actors.Restaurants) != s.kitchens || len(actors.Customers) == 0 {
		return nil, fmt.Errorf("POST /api/eval/actors made %d riders, %d restaurants and %d customers",
			len(actors.Riders), len(actors.Restaurants), len(actors.Customers))
	}
	s.restaurants, s.customers = actors.Restaurants, actors.Customers
	riders := make([]*rider, len(actors.Riders))
	for i, who := range actors.Riders {
		dice := s.dice(1<<32 + uint64(i))
		riders[i] = &rider{account: who, sim: s, dice: dice, at: s.near.randomWithin(startRadius, dice), open: map[string]*offer{}}
		s.h.capacity[who.ID] = who.Capacity
	}
	return riders, nil
}

// twice decides whether a request is sent twice at once, and counts that.
func (s *sim) twice(dice *rand.Rand, count *int) bool {
	if dice.Float64() >= repeatRate {
		return false
	}
	s.repeats.Lock()
	defer s.repeats.Unlock()
	*count++
	return true
}

// expect records every answer whose status is not the wanted one, and reports
// whether all were right.
func (s *sim) expect(r request, order, rider string, answers []answer, want ...int) bool {
	ok := true
	for _, a := range answers {
		if slices.Contains(want, a.status) {
			continue
		}
		ok = false
		v := violation{rule: unexpectedAnswer, detail: fmt.Sprintf("%s: %s", r, a.problem())}
		if order != "" {
			v.orders = []string{order}
		}
		if rider != "" {
			v.riders = []string{rider}
		}
		s.h.mistake(v)
	}
	return ok
}

// place takes one order from the customer to READY.
func (s *sim) place(number int, dice *rand.Rand) {
	customer := s.customers[number%len(s.customers)]
	kitchen, dropoff := s.trip(number-1, dice)
	create := request{
		endpoint: epCreate, token: customer.Token,
		header: map[string]string{"Idempotency-Key": fmt.Sprintf("sim-%s-%d", s.run, number)},
		body: map[string]any{
			"restaurant_id": kitchen.ID,
			"items":         []map[string]any{{"name": "Masala Dosa", "quantity": 1 + dice.IntN(3), "price": 120.5}},
			"dropoff":       dropoff,
		},
	}
	answers := s.api.both(create, s.twice(dice, &s.repeats.creates))
	s.expect(create, "", "", answers, http.StatusCreated)
	var ids []string
	var total json.Number
	for _, a := range answers {
		var body struct {
			ID    string
			Total json.Number
		}
		if a.status != http.StatusCreated {
			continue
		}
		if err := json.Unmarshal(a.body, &body); err != nil || body.ID == "" {
			s.h.mistake(violation{rule: unexpectedAnswer, detail: fmt.Sprintf("%s: not an order: %.300s", create, a.body)})
			continue
		}
		ids, total = append(ids, body.ID), body.Total
	}
	if len(ids) == 0 {
		return
	}
	o := s.h.created(number, ids...)
	if dice.Float64() < s.followRate {
		s.follow(s.followers, o.id, customer.Token) // before the payment, to see every status
	}

	pay := s.payment(o.id, number, total)
	paid := s.expect(pay, o.id, "", s.api.both(pay, s.twice(dice, &s.repeats.webhooks)), http.StatusOK)
	accept := statusRequest(o.id, "ACCEPTED", kitchen.Token)
	if !paid || !s.expect(accept, o.id, "", s.api.both(accept, s.twice(dice, &s.repeats.accepts)), http.StatusOK) {
		s.giveUp(o)
		return
	}
	s.h.update(func() { o.ready = s.now() })
	if !s.move(o.id, "READY", kitchen.Token, "") {
		s.giveUp(o)
	}
}

// giveUp marks an order that can't be finished, so that nobody waits for it.
func (s *sim) giveUp(o *order) { s.h.update(func() { o.stuck = true }) }

// payment is the event that the payment provider sends, with its signature.
func (s *sim) payment(order string, number int, total json.Number) request {
	body := fmt.Sprintf(`{"id":"evt-sim-%s-%d","type":"payment.succeeded","data":{"order_id":%q,"amount":%s}}`, s.run, number, order, total)
	at := time.Now().Unix()
	mac := hmac.New(sha256.New, []byte(s.secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", at, body)
	return request{endpoint: epWebhook, body: body, header: map[string]string{
		"X-Signature": fmt.Sprintf("t=%d,v1=%s", at, hex.EncodeToString(mac.Sum(nil))),
	}}
}

func statusRequest(order, status, token string) request {
	return request{endpoint: epStatus, ids: []string{order}, token: token, body: map[string]string{"status": status}}
}

// moves are the statuses that move sets, in the order in which they come.
var moves = []string{"READY", "PICKED_UP", "DELIVERED"}

// move changes an order's status. When the answer to the first try is lost, the
// second one can find the change made already, which is a 409. By then a rider may
// even have taken a READY order further.
func (s *sim) move(order, status, token, rider string) bool {
	r := statusRequest(order, status, token)
	a := s.api.send(r)
	if a.status == http.StatusConflict && a.tries > 1 {
		if now, _, ok := s.look(order, token); ok && slices.Index(moves, now) >= slices.Index(moves, status) {
			return true
		}
	}
	return s.expect(r, order, rider, []answer{a}, http.StatusOK)
}

// look asks for an order.
func (s *sim) look(order, token string) (status, rider string, ok bool) {
	r := request{endpoint: epGet, ids: []string{order}, token: token}
	a := s.api.send(r)
	if !s.expect(r, order, "", []answer{a}, http.StatusOK) {
		return "", "", false
	}
	var body struct {
		Status  string
		RiderID string `json:"rider_id"`
	}
	if err := json.Unmarshal(a.body, &body); err != nil {
		return "", "", false
	}
	return body.Status, body.RiderID, true
}

// waitForTheEnd returns when every order is finished, or when the time is up.
func (s *sim) waitForTheEnd(ordered <-chan struct{}) {
	tick, progress := time.NewTicker(200*time.Millisecond), time.NewTicker(progressEvery)
	defer tick.Stop()
	defer progress.Stop()
	var deadline <-chan time.Time
	for {
		select {
		case <-ordered:
			ordered = nil
			deadline = time.After(s.wait)
		case <-deadline:
			log.Printf("the orders are not all finished %v after the last one", s.wait)
			return
		case <-progress.C:
			c := s.h.count()
			log.Printf("%3.0fs: %d orders created, %d without a rider, %d with a rider, %d delivered",
				s.now().Seconds(), c.created, c.waiting, c.assigned, c.delivered)
		case <-tick.C:
			if c := s.h.count(); ordered == nil && c.waiting+c.assigned == 0 {
				return
			}
		}
	}
}

// askForOrders reads every order once more, to compare the server's view with
// ours.
func (s *sim) askForOrders() {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 10)
	for _, o := range s.h.ours() {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			status, rider, ok := s.look(o.id, s.customers[o.number%len(s.customers)].Token)
			if ok {
				s.h.update(func() { o.status, o.rider = status, rider })
			}
		})
	}
	wg.Wait()
}

type counts struct{ created, waiting, assigned, delivered, stuck int }

// count tells how far the orders of this run are.
func (h *history) count() (c counts) {
	h.mu.Lock()
	defer h.mu.Unlock()
	assigned := map[string]bool{}
	for _, f := range h.offers {
		assigned[f.order] = assigned[f.order] || f.accepted > 0
	}
	for _, o := range h.ours() {
		c.created++
		switch {
		case o.closed > 0:
			c.delivered++
		case o.stuck:
			c.stuck++
		case assigned[o.id]:
			c.assigned++
		default:
			c.waiting++
		}
	}
	return c
}
