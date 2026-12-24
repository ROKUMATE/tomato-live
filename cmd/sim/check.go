package main

import (
	"cmp"
	"fmt"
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
