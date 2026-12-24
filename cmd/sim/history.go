package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// moment is the time since the start of the run. 0 means that it has not
// happened.
type moment = time.Duration

// history is everything the server told us. The checker and the report use
// nothing else.
type history struct {
	mu       sync.Mutex
	capacity map[string]int    // by rider
	orders   map[string]*order // by id
	offers   []*offer
	trips    []*trip // of the orders whose customers follow them
	pings    []ping
	mistakes []violation // answers that can't be right on their own
}

// order is one order, as we know it.
type order struct {
	id     string
	number int      // counts from 1; 0 for an order that another run left behind
	twins  []string // ids that a repeated create returned
	ready  moment   // READY was sent
	ended  moment   // the request that delivers or cancels it was sent
	closed moment   // that request was answered with a 200
	stuck  bool     // a request failed for good, so nobody works on it any more

	// What GET says after the run. status is "" when we did not get to ask.
	status, rider string
}

// offer is one offer, as its rider saw it.
type offer struct {
	id, order, rider string
	before           moment // the last poll that did not have it was sent
	seen             moment // it was in the answer to a poll
	gone             moment // it was missing from the answer to a poll
	accepted         moment // an accept was answered with a 200
	late             bool   // accepted on purpose after its 30 seconds
	batchedWith      string // the other order that they can fetch on the same way, or ""
	surge            bool   // made while riders were scarce
}

func newHistory() *history {
	return &history{capacity: map[string]int{}, orders: map[string]*order{}}
}

// update runs f while nobody else reads or writes the history.
func (h *history) update(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}

// created records the answers to one create, which may have been sent twice.
func (h *history) created(number int, ids ...string) *order {
	o := &order{id: ids[0], number: number, twins: ids[1:]}
	h.update(func() {
		if other := h.orders[o.id]; other != nil {
			h.mistakes = append(h.mistakes, violation{
				rule: "one_order_for_two_creates", orders: []string{o.id},
				detail: fmt.Sprintf("orders number %d and %d have the same id", other.number, number),
			})
		}
		h.orders[o.id] = o
	})
	return o
}

// offered records an offer. An order we did not create comes from another run.
func (h *history) offered(f *offer) {
	h.update(func() {
		if h.orders[f.order] == nil {
			h.orders[f.order] = &order{id: f.order}
		}
		h.offers = append(h.offers, f)
	})
}

// mistake records an answer that the server should not have given.
func (h *history) mistake(v violation) {
	h.update(func() { h.mistakes = append(h.mistakes, v) })
}

// ours returns the orders of this run, in the order in which they were due.
func (h *history) ours() []*order {
	var out []*order
	for _, o := range h.orders {
		if o.number > 0 {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b *order) int { return a.number - b.number })
	return out
}

// unexpectedAnswer is the rule that a request gets a status it may get.
const unexpectedAnswer = "unexpected_answer"

// violation is something the server must never do.
type violation struct {
	rule           string
	detail         string
	orders, riders []string
}

func (v violation) String() string {
	s := v.rule + ": " + v.detail
	if len(v.orders) > 0 {
		s += "\n    orders: " + strings.Join(v.orders, " ")
	}
	if len(v.riders) > 0 {
		s += "\n    riders: " + strings.Join(v.riders, " ")
	}
	return s
}
