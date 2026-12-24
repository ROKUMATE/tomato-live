package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

// check returns every rule of the brief that this history breaks, and then the
// answers that were wrong on their own, which are mostly a consequence.
func check(h *history) []violation {
	var out []violation
	winners := map[string][]*offer{} // accepted offers by order
	byRider := map[string][]*offer{} // the same by rider
	for _, f := range h.offers {
		if f.accepted == 0 {
			continue
		}
		winners[f.order] = append(winners[f.order], f)
		byRider[f.rider] = append(byRider[f.rider], f)
		if f.late {
			out = append(out, violation{
				rule: "late_accept_won", orders: []string{f.order}, riders: []string{f.rider},
				detail: fmt.Sprintf("offer %s was accepted %v after the rider first saw it", f.id, (f.accepted - f.seen).Round(time.Millisecond)),
			})
		}
	}
	for _, f := range h.offers {
		if f.batchedWith != "" && !slices.ContainsFunc(winners[f.batchedWith], func(w *offer) bool { return w.rider == f.rider && w.accepted <= f.seen }) {
			out = append(out, violation{
				rule: "wrong_batch", orders: []string{f.order, f.batchedWith}, riders: []string{f.rider},
				detail: fmt.Sprintf("offer %s goes with an order that this rider has not accepted", f.id),
			})
		}
	}
	for _, id := range sortedKeys(winners) { // orders that another run left behind too
		if wins := winners[id]; len(wins) > 1 {
			v := violation{
				rule: "double_assignment", orders: []string{id},
				detail: fmt.Sprintf("%d accepts of different offers were answered with 200", len(wins)),
			}
			for _, f := range wins {
				v.riders = append(v.riders, f.rider)
			}
			out = append(out, v)
		}
	}
	for _, o := range h.ours() {
		out = append(out, checkOrder(o, winners[o.id])...)
	}
	for _, rider := range sortedKeys(byRider) {
		if v, broken := checkCapacity(h, rider, byRider[rider]); broken {
			out = append(out, v)
		}
	}
	for _, t := range h.trips {
		out = append(out, checkStatuses(t, h.orders[t.order], winners[t.order])...)
		out = append(out, checkLocations(h, t, winners[t.order])...)
	}
	return append(out, h.mistakes...)
}

func checkOrder(o *order, wins []*offer) (out []violation) {
	for _, twin := range o.twins {
		if twin != o.id {
			out = append(out, violation{
				rule: "duplicate_create", orders: []string{o.id, twin},
				detail: "the same Idempotency-Key made two orders",
			})
		}
	}
	if o.closed == 0 {
		v := violation{rule: "lost_order", orders: []string{o.id}, detail: "created, but never delivered. The server says: " + cmp.Or(o.status, "nothing")}
		if o.rider != "" {
			v.riders = []string{o.rider}
		}
		return append(out, v)
	}
	if o.status != "" && o.status != "DELIVERED" && o.status != "CANCELLED" {
		out = append(out, violation{
			rule: "wrong_status", orders: []string{o.id},
			detail: "we were told that it is finished, but the server says " + o.status,
		})
	}
	if len(wins) == 1 && o.status == "DELIVERED" && o.rider != wins[0].rider {
		out = append(out, violation{
			rule: "wrong_rider", orders: []string{o.id}, riders: []string{wins[0].rider, o.rider},
			detail: "the first rider accepted and delivered it, but the server names the second",
		})
	}
	return out
}

// checkCapacity finds the moment when a rider held the most orders. They hold one
// from the answer to the accept until the request that ends it is sent. The server
// held it for longer than that on both sides, so this never blames it wrongly.
func checkCapacity(h *history, rider string, wins []*offer) (violation, bool) {
	capacity := h.capacity[rider]
	var most []string
	for _, f := range wins { // the most are held right after some accept
		var held []string
		for _, g := range wins {
			ended := h.orders[g.order].ended
			if g.accepted <= f.accepted && (ended == 0 || ended > f.accepted) {
				held = append(held, g.order)
			}
		}
		if len(held) > len(most) {
			most = held
		}
	}
	if len(most) <= capacity {
		return violation{}, false
	}
	return violation{
		rule: "over_capacity", orders: most, riders: []string{rider},
		detail: fmt.Sprintf("a rider held %d orders at once, with capacity %d", len(most), capacity),
	}, true
}

// path is what a customer sees of an order that goes well, in this order. The
// status does not change when a rider is assigned.
var path = []string{"PLACED", "ACCEPTED", "READY", riderAssigned, "PICKED_UP", "DELIVERED"}

const riderAssigned = "rider_assigned"

// checkStatuses checks that every status came once, in order, and that the stream
// ended with the last one.
func checkStatuses(t *trip, o *order, wins []*offer) (out []violation) {
	broken := func(rule, format string, args ...any) {
		out = append(out, violation{rule: rule, orders: []string{t.order}, detail: fmt.Sprintf(format, args...)})
	}
	if t.joined == 0 {
		broken("no_stream", "the customer could not follow the order")
		return out
	}
	last := -1
	for i, e := range t.events {
		switch e.kind {
		case "snapshot": // where the customer starts, also after the network failed
			if at := slices.Index(path, e.status); at >= last {
				last = at
			} else if path[last] != riderAssigned || e.status != "READY" {
				broken("status_out_of_order", "event %d is a snapshot with %s after %s", i+1, e.status, path[last])
			}
			if e.rider != "" && e.status == "READY" {
				last = slices.Index(path, riderAssigned)
			}
		case "status", riderAssigned:
			step := e.status
			if e.kind == riderAssigned {
				step = riderAssigned
				if len(wins) == 1 && e.rider != wins[0].rider {
					broken("wrong_rider", "the customer was told of rider %s, but rider %s accepted", e.rider, wins[0].rider)
				}
			}
			switch at := slices.Index(path, step); {
			case at <= last:
				broken("status_out_of_order", "event %d is %s after %s", i+1, step, path[last])
			case at > last+1:
				broken("missed_status", "%s was followed by %s, without %v", path[max(last, 0)], step, path[last+1:at])
				last = at
			default:
				last = at
			}
		default: // a location or an ETA carries the status as well
			if last >= 0 && slices.Index(path, e.status) != slices.Index(path, statusOf(path[last])) {
				broken("status_out_of_order", "event %d is a %s with %s after %s", i+1, e.kind, e.status, path[last])
			}
		}
	}
	delivered := last == len(path)-1
	switch {
	case t.ended > 0 && !delivered:
		broken("stream_ended_early", "the server closed the stream after %s", path[max(last, 0)])
	case o != nil && o.closed > 0 && !delivered:
		broken("missed_status", "the order was delivered, but the customer saw only %s", path[max(last, 0)])
	case delivered && t.ended == 0:
		broken("stream_not_ended", "the order was delivered, but the server left the stream open")
	}
	return out
}

func statusOf(step string) string {
	if step == riderAssigned {
		return "READY"
	}
	return step
}

// locationWithin is how long after a ping the customer must have seen the rider
// move: one ping interval.
const locationWithin = 5 * time.Second

// checkLocations finds pings of a moving rider that no location event followed. A
// server may skip an old position for a slow client, so any later one will do.
func checkLocations(h *history, t *trip, wins []*offer) []violation {
	if len(wins) != 1 || t.joined == 0 || len(t.gaps) > 0 {
		return nil
	}
	ended := h.orders[t.order].ended
	missed, total := 0, 0
	for _, p := range h.pings {
		if p.rider != wins[0].rider || !p.moved || p.sent < wins[0].accepted || ended == 0 || p.sent+locationWithin > ended {
			continue
		}
		total++
		if !slices.ContainsFunc(t.events, func(e sighting) bool {
			return e.kind == "location" && e.at >= p.sent && e.at <= p.sent+locationWithin
		}) {
			missed++
		}
	}
	if missed == 0 {
		return nil
	}
	return []violation{{
		rule: "no_location", orders: []string{t.order}, riders: []string{wins[0].rider},
		detail: fmt.Sprintf("after %d of %d pings of the moving rider, no location event came within %v", missed, total, locationWithin),
	}}
}

// pingToEvent returns how long it took from each ping until a customer saw that
// place, for every follower who did. When a rider is assigned, the customer sees
// where they were at their last ping. That one was sent before the customer could
// see it, so it says nothing about speed.
func (h *history) pingToEvent() (took []time.Duration) {
	const same = 1e-7 // degrees, a centimetre
	byRider := map[string][]ping{}
	for _, p := range h.pings {
		if p.moved {
			byRider[p.rider] = append(byRider[p.rider], p)
		}
	}
	for _, t := range h.trips {
		seen := map[moment]bool{} // a rider who stands still is seen there again
		known := slices.IndexFunc(t.events, func(e sighting) bool { return e.rider != "" })
		for _, e := range t.events {
			if e.kind != "location" {
				continue
			}
			for _, p := range byRider[e.rider] {
				if math.Abs(p.at.Lat-e.place.Lat) < same && math.Abs(p.at.Lng-e.place.Lng) < same && p.sent >= t.events[known].at && e.at >= p.sent {
					if !seen[p.sent] {
						seen[p.sent] = true
						took = append(took, e.at-p.sent)
					}
					break
				}
			}
		}
	}
	return took
}

// freeWindow is how long a rider must have had room for an order to count as one
// that did not have to wait.
const freeWindow = time.Second

// hadFreeRider tells whether some rider surely had room during the first second
// after the order became READY. We see offers up to a poll late, so every slot
// counts as taken for as long as it can have been.
func (h *history) hadFreeRider(o *order) bool {
	taken := map[string]int{}
	for _, f := range h.offers {
		if f.order == o.id {
			continue
		}
		other := h.orders[f.order]
		from, until := max(f.before, other.ready), f.gone
		if f.accepted > 0 {
			until = other.closed
		}
		if from <= o.ready+freeWindow && (until == 0 || until >= o.ready) {
			taken[f.rider]++
		}
	}
	for rider, capacity := range h.capacity {
		if taken[rider] < capacity {
			return true
		}
	}
	return false
}

// percentile returns the smallest value that p percent of the values don't exceed.
func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	rank := (len(sorted)*p + 99) / 100
	return sorted[max(rank, 1)-1]
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
