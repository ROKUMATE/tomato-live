package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// story builds a history by hand. Times are in seconds.
type story struct{ *history }

func newStory(riders ...string) story {
	s := story{newHistory()}
	for _, r := range riders {
		s.capacity[r] = 2
	}
	return s
}

func sec(n float64) moment { return moment(n * float64(time.Second)) }

// placed adds an order that is READY at some time, and not delivered.
func (s story) placed(id string, ready float64) *order {
	o := s.created(len(s.orders)+1, id)
	o.ready, o.status = sec(ready), "READY"
	return o
}

// accept makes a rider see an offer half a second before they accept it.
func (s story) accept(rider, order string, at float64) *offer {
	f := &offer{id: rider + "/" + order, order: order, rider: rider, before: sec(at - 1.5), seen: sec(at - 0.5), accepted: sec(at)}
	s.offered(f)
	s.orders[order].rider = rider
	return f
}

func (s story) deliver(order string, at float64) {
	o := s.orders[order]
	o.ended, o.closed, o.status = sec(at), sec(at+0.1), "DELIVERED"
}

// carry is the whole life of an order that goes well.
func (s story) carry(rider, order string, accepted, delivered float64) {
	s.placed(order, accepted-1)
	s.accept(rider, order, accepted)
	s.deliver(order, delivered)
}

// watch makes the customer see an order's events, one a second from second 9 on. A
// step in capitals is a status, "@" is a location event, "|" a lost connection, and
// "." the end of the stream.
func (s story) watch(order, rider, steps string) {
	t := &trip{order: order, joined: sec(8)}
	s.trips = append(s.trips, t)
	status, at := "PLACED", 9.0
	for i, step := range strings.Fields(steps) {
		e := sighting{at: sec(at), kind: "status"}
		switch step {
		case ".":
			t.ended = e.at
			continue
		case "|":
			t.gaps = append(t.gaps, len(t.events))
			continue
		case "@":
			e.kind, e.rider = "location", rider
		case riderAssigned:
			e.kind, e.rider = riderAssigned, rider
		default:
			status = step
		}
		if i == 0 || len(t.gaps) > 0 && t.gaps[len(t.gaps)-1] == len(t.events) {
			e.kind = "snapshot"
		}
		e.status = status
		t.events = append(t.events, e)
		at++
	}
}

// ride makes a rider ping every 5 seconds, from somewhere else each time.
func (s story) ride(rider string, from, to float64) {
	for at := from; at <= to; at += 5 {
		s.pings = append(s.pings, ping{rider: rider, sent: sec(at), at: point{at, at}, moved: true})
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name           string
		want           string // the rule, or "" when nothing is wrong
		orders, riders []string
		tell           func(s story)
	}{
		{"a full rider, whose slot is used again at once", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 10, 20)
			s.carry("anna", "o2", 11, 30)
			s.carry("anna", "o3", 20, 40) // the DELIVERED of o1 had been sent, and not answered yet
			s.carry("ben", "o4", 12, 25)
		}},
		{"two riders for one order", "double_assignment", []string{"o1"}, []string{"anna", "ben"}, func(s story) {
			s.placed("o1", 9)
			s.accept("ben", "o1", 10.2)
			s.accept("anna", "o1", 10)
			s.deliver("o1", 20)
			s.orders["o1"].rider = "anna"
		}},
		{"a rider at 3 of 2", "over_capacity", []string{"o1", "o2", "o3"}, []string{"anna"}, func(s story) {
			s.carry("anna", "o1", 10, 30)
			s.carry("anna", "o2", 11, 31)
			s.carry("anna", "o3", 12, 32)
			s.carry("anna", "o4", 40, 50)
			s.carry("ben", "o5", 12, 32)
		}},
		{"an order nobody was asked to take", "lost_order", []string{"o1"}, nil, func(s story) {
			s.placed("o1", 10)
			s.carry("anna", "o2", 10, 20)
		}},
		{"an order that was accepted and never delivered", "lost_order", []string{"o1"}, []string{"anna"}, func(s story) {
			s.placed("o1", 10)
			s.accept("anna", "o1", 11)
		}},
		{"an order whose delivery failed", "lost_order", []string{"o1"}, []string{"anna"}, func(s story) {
			s.placed("o1", 10)
			s.accept("anna", "o1", 11)
			s.orders["o1"].ended = sec(20)
		}},
		{"a cancelled order is not lost, and frees the slot", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 10, 40)
			s.carry("anna", "o2", 10, 20)
			s.orders["o2"].status = "CANCELLED"
			s.carry("anna", "o3", 21, 40)
		}},
		{"a repeated create with an id of its own", "duplicate_create", []string{"o1", "o1b"}, nil, func(s story) {
			s.carry("anna", "o1", 10, 20)
			s.orders["o1"].twins = []string{"o1b"}
		}},
		{"a repeated create with the same id", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 10, 20)
			s.orders["o1"].twins = []string{"o1"}
		}},
		{"one id for two creates", "one_order_for_two_creates", []string{"o1"}, nil, func(s story) {
			s.placed("o1", 9)
			s.carry("anna", "o1", 10, 20)
		}},
		{"an accept that came too late and won", "late_accept_won", []string{"o1"}, []string{"anna"}, func(s story) {
			s.placed("o1", 10)
			f := s.accept("anna", "o1", 45)
			f.seen, f.late = sec(12), true
			s.deliver("o1", 60)
		}},
		{"an offer that ran out is no assignment", "", nil, nil, func(s story) {
			s.placed("o1", 10)
			s.offered(&offer{id: "x", order: "o1", rider: "ben", seen: sec(11), gone: sec(42)})
			s.accept("anna", "o1", 43)
			s.deliver("o1", 60)
		}},
		{"delivered, but the server does not know", "wrong_status", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 10, 20)
			s.orders["o1"].status = "PICKED_UP"
		}},
		{"delivered, but the server names somebody else", "wrong_rider", []string{"o1"}, []string{"anna", "ben"}, func(s story) {
			s.carry("anna", "o1", 10, 20)
			s.orders["o1"].rider = "ben"
		}},
		{"an order that another run left behind", "", nil, nil, func(s story) {
			s.offered(&offer{id: "x", order: "old", rider: "anna", seen: sec(1), gone: sec(30)})
			s.carry("anna", "o1", 10, 20)
		}},
		{"two riders for an order that another run left behind", "double_assignment", []string{"old"}, []string{"anna", "ben"}, func(s story) {
			s.accept("anna", "old", 10)
			s.accept("ben", "old", 10.2)
		}},

		{"two orders on one trip", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 10, 30)
			s.carry("anna", "o2", 12, 40)
			s.offers[1].batchedWith = "o1"
		}},
		{"batched with somebody else's order", "wrong_batch", []string{"o2", "o1"}, []string{"ben"}, func(s story) {
			s.carry("anna", "o1", 10, 30)
			s.carry("ben", "o2", 12, 40)
			s.offers[1].batchedWith = "o1"
		}},
		{"batched with an order that the rider accepts later", "wrong_batch", []string{"o1", "o2"}, []string{"anna"}, func(s story) {
			s.carry("anna", "o1", 10, 30)
			s.carry("anna", "o2", 12, 40)
			s.offers[0].batchedWith = "o2"
		}},

		// What a customer sees who follows an order. The events come at 9, 10, 11...
		{"every status, and the rider moves", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.ride("anna", 1, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned @ PICKED_UP @ DELIVERED .")
		}},
		{"a status is missing", "missed_status", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED READY rider_assigned PICKED_UP DELIVERED .")
		}},
		{"nobody said that there is a rider", "missed_status", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED READY PICKED_UP DELIVERED .")
		}},
		{"a status comes twice", "status_out_of_order", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED ACCEPTED READY rider_assigned PICKED_UP DELIVERED .")
		}},
		{"a location with an old status", "status_out_of_order", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned PICKED_UP @ DELIVERED .")
			s.trips[0].events[5].status = "READY"
		}},
		{"the customer never hears of the delivery", "missed_status", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned PICKED_UP")
		}},
		{"the server hangs up too early", "stream_ended_early", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED READY .")
		}},
		{"the server never hangs up", "stream_not_ended", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned PICKED_UP DELIVERED")
		}},
		{"the network fails, and two statuses pass meanwhile", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.watch("o1", "anna", "PLACED ACCEPTED | PICKED_UP DELIVERED .")
		}},
		{"the stream can't be opened", "no_stream", []string{"o1"}, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.trips = append(s.trips, &trip{order: "o1"})
		}},
		{"the rider moves, and the customer sees nothing of it", "no_location", []string{"o1"}, []string{"anna"}, func(s story) {
			s.carry("anna", "o1", 12, 40)
			s.ride("anna", 13, 38)
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned @ PICKED_UP DELIVERED .")
		}},
		{"the rider stands still", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 12, 40)
			s.ride("anna", 13, 38)
			for i := range s.pings {
				s.pings[i].moved = false
			}
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned PICKED_UP DELIVERED .")
		}},
		{"the rider moves before and after the order", "", nil, nil, func(s story) {
			s.carry("anna", "o1", 12, 16)
			s.ride("anna", 1, 11)
			s.ride("anna", 17, 60)
			s.watch("o1", "anna", "PLACED ACCEPTED READY rider_assigned PICKED_UP DELIVERED .")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStory("anna", "ben")
			tt.tell(s)
			got := check(s.history)
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("got %v, want no violation", got)
				}
				return
			}
			if len(got) != 1 || got[0].rule != tt.want {
				t.Fatalf("got %v, want one %s", got, tt.want)
			}
			slices.Sort(got[0].riders)
			if !slices.Equal(got[0].orders, tt.orders) || !slices.Equal(got[0].riders, tt.riders) {
				t.Errorf("it names orders %v and riders %v, want %v and %v", got[0].orders, got[0].riders, tt.orders, tt.riders)
			}
			for _, id := range slices.Concat(tt.orders, tt.riders) {
				if !strings.Contains(got[0].String(), id) {
					t.Errorf("%q does not name %s", got[0], id)
				}
			}
		})
	}
}

func TestPingToEvent(t *testing.T) {
	s := newStory("anna")
	s.ride("anna", 5, 25)
	s.trips = []*trip{{events: []sighting{
		{at: sec(8), kind: riderAssigned, rider: "anna"},
		{at: sec(8.1), kind: "location", rider: "anna", place: point{5, 5}},             // from before the customer knew anna
		{at: sec(10.2), kind: "location", rider: "anna", place: point{10, 10.00000001}}, // rounded on the way
		{at: sec(15.4), kind: "location", rider: "anna", place: point{15, 15}},
		{at: sec(19), kind: "location", rider: "anna", place: point{15, 15}},
		{at: sec(20.1), kind: "eta", rider: "anna", place: point{20, 20}},
		{at: sec(20.2), kind: "location", rider: "ben", place: point{20, 20}},
		{at: sec(24), kind: "location", rider: "anna", place: point{24, 24}}, // nobody was there
	}}}
	if got, want := s.pingToEvent(), []time.Duration{200 * time.Millisecond, 400 * time.Millisecond}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestHadFreeRider(t *testing.T) {
	tests := []struct {
		name string
		want bool
		tell func(s story) // anna, with 2 slots, is the only rider; the order is READY at 100
	}{
		{"nobody has anything to do", true, func(story) {}},
		{"one slot is taken", true, func(s story) { s.carry("anna", "o1", 50, 200) }},
		{"both slots are taken", false, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.carry("anna", "o2", 50, 200)
		}},
		{"a slot came free long before", true, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.carry("anna", "o2", 50, 90)
		}},
		{"a slot came free only afterwards", false, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.carry("anna", "o2", 50, 100.5)
		}},
		{"an offer without an answer takes a slot too", false, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.placed("o2", 80)
			s.offered(&offer{id: "x", order: "o2", rider: "anna", before: sec(80), seen: sec(81), gone: sec(111)})
		}},
		{"until it runs out", true, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.placed("o2", 60)
			s.offered(&offer{id: "x", order: "o2", rider: "anna", before: sec(60), seen: sec(61), gone: sec(91)})
		}},
		// The offer was made at some time between the two polls, so the slot may have
		// been gone when our order became READY.
		{"another order may have taken the last slot just before", false, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.placed("o2", 99.9)
			s.offered(&offer{id: "x", order: "o2", rider: "anna", before: sec(99.5), seen: sec(100.5)})
		}},
		{"another order took the last slot much later", true, func(s story) {
			s.carry("anna", "o1", 50, 200)
			s.carry("anna", "o2", 150, 200)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStory("anna")
			tt.tell(s)
			o := s.placed("ours", 100)
			s.accept("anna", "ours", 101) // its own slot does not count
			if got := s.hadFreeRider(o); got != tt.want {
				t.Errorf("got %t", got)
			}
		})
	}
}

func TestPercentile(t *testing.T) {
	var hundred []time.Duration
	for i := range 100 {
		hundred = append(hundred, time.Duration(i+1))
	}
	for _, tt := range []struct {
		values []time.Duration
		p      int
		want   time.Duration
	}{
		{nil, 50, 0}, {hundred, 50, 50}, {hundred, 95, 95}, {hundred, 100, 100},
		{hundred[:1], 50, 1}, {hundred[:3], 50, 2}, {hundred[:3], 95, 3},
	} {
		if got := percentile(tt.values, tt.p); got != tt.want {
			t.Errorf("p%d of %d values is %d, want %d", tt.p, len(tt.values), got, tt.want)
		}
	}
}
