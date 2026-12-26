package support

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// at returns a time on the day of these tests. It takes "14:02" or "14:02:30".
func at(clock string) time.Time {
	if len(clock) == 5 {
		clock += ":00"
	}
	t, err := time.Parse(time.DateTime, "2026-03-01 "+clock)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr(clock string) *time.Time {
	if clock == "" {
		return nil
	}
	return new(at(clock))
}

// history describes an order in a few words. It is accepted at 14:00 with 15
// minutes to cook, and the customer lives next door. So the promise is
// 14:00 + 15 + 2 for the handoff + 5 of slack = 14:22, and a rider has 2 minutes.
type history struct {
	status                          string
	unpaid                          bool
	paid                            string
	unaccepted                      bool
	ready, assigned, pickedUp, done string
	offers                          []string // "from to STATUS"
	nobodyFree                      bool
	eta                             string
	lastSeen                        string
	unseenSince                     string // the store knows no position, and has been up since then
	now                             string
}

func (h history) build() (Case, time.Time) {
	o := dbgen.Order{
		ID: uuid.New(), Status: h.status, PaymentStatus: orders.PaymentPaid, PlacedAt: at("13:55"),
		ReadyAt: ptr(h.ready), PickedUpAt: ptr(h.pickedUp),
		PickupLat: 12.97, PickupLng: 77.59, DropLat: 12.97, DropLng: 77.59,
	}
	if h.unpaid {
		o.PaymentStatus = orders.PaymentPending
	}
	if !h.unaccepted {
		o.AcceptedAt, o.PromisedAt = ptr("14:00"), ptr("14:22")
	}
	switch h.status {
	case "DELIVERED":
		o.DeliveredAt = ptr(h.done)
	case "CANCELLED":
		o.CancelledAt = ptr(h.done)
	}
	c := Case{Order: o, Prep: 15 * time.Minute, OfflineAfter: time.Minute, Live: orders.Live{ETAAt: ptr(h.eta)}}
	if h.paid != "" {
		c.Events = append(c.Events, dbgen.OrderEvent{Type: orders.EventPayment, At: at(h.paid)})
	}
	if h.nobodyFree {
		c.Events = append(c.Events, dbgen.OrderEvent{Type: orders.EventNoRider, At: at(h.ready)})
	}
	if h.assigned != "" {
		rider := uuid.New()
		c.Order.RiderID = &rider
		c.Events = append(c.Events, dbgen.OrderEvent{Type: orders.EventRiderAssigned, At: at(h.assigned)})
		c.Live.Rider = &orders.RiderPosition{ID: rider, UpdatedAt: ptr(h.lastSeen), UnseenSince: ptr(h.unseenSince)}
	}
	for _, line := range h.offers {
		f := strings.Fields(line)
		offer := dbgen.Offer{CreatedAt: at(f[0]), ExpiresAt: at(f[1]), Status: f[2]}
		if f[2] != "EXPIRED" && f[2] != "PENDING" {
			offer.RespondedAt = ptr(f[1])
		}
		c.Offers = append(c.Offers, offer)
	}
	if h.now == "" {
		h.now = h.done
	}
	return c, at(h.now)
}

func TestDelayRules(t *testing.T) {
	tests := []struct {
		name          string
		history       history
		late, running bool
		main          Reason
		causes        []string // "REASON minutes"
		evidence      string   // of the main reason
	}{
		{"just placed", history{status: "PLACED", unpaid: true, unaccepted: true, now: "13:55"},
			false, false, PaymentPending, []string{"PAYMENT_PENDING 0"}, "placed at 13:55, not paid yet"},
		{"unpaid for a while", history{status: "PLACED", unpaid: true, unaccepted: true, now: "14:07"},
			false, false, PaymentPending, []string{"PAYMENT_PENDING 12"}, "placed at 13:55, not paid yet"},
		{"paid, but the restaurant does not accept", history{status: "PLACED", paid: "13:57", unaccepted: true, now: "14:07"},
			false, false, RestaurantSlow, []string{"PAYMENT_PENDING 2", "RESTAURANT_SLOW 10"}, "paid at 13:57, not accepted yet"},
		{"a slow payment is over once the order is accepted",
			history{status: "ACCEPTED", paid: "14:00", now: "14:01", eta: "14:18"}, false, false, OnTime, nil, ""},

		{"cooking", history{status: "ACCEPTED", now: "14:10", eta: "14:20"}, false, false, OnTime, nil, ""},
		{"cooking for too long, still in time", history{status: "ACCEPTED", now: "14:17", eta: "14:22"},
			false, false, OnTime, []string{"RESTAURANT_SLOW 2"}, ""},
		{"cooking for too long, running late", history{status: "ACCEPTED", now: "14:18", eta: "14:28"},
			false, true, RestaurantSlow, []string{"RESTAURANT_SLOW 3"}, "accepted at 14:00, not ready yet, 15 minutes planned"},
		{"cooking for ever", history{status: "ACCEPTED", now: "15:00", eta: "15:10"},
			true, false, RestaurantSlow, []string{"RESTAURANT_SLOW 45"}, "accepted at 14:00, not ready yet, 15 minutes planned"},
		{"cooked slowly, then delivered", history{status: "DELIVERED", ready: "14:32", assigned: "14:32", pickedUp: "14:33", done: "14:34"},
			true, false, RestaurantSlow, []string{"RESTAURANT_SLOW 17"}, "accepted at 14:00, ready at 14:32, 15 minutes planned"},

		{"nobody free, no offer yet", history{status: "READY", ready: "14:15", nobodyFree: true, now: "14:25", eta: "14:35"},
			true, false, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 10"}, "ready at 14:15, no offer yet, no free rider nearby"},
		{"nobody free for a while", history{status: "READY", ready: "14:15", nobodyFree: true, offers: []string{"14:22 14:22:30 PENDING"}, now: "14:22:20", eta: "14:32"},
			true, false, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 7"}, "ready at 14:15, first offer at 14:22, no free rider nearby"},
		{"no offer, but nobody looked either", history{status: "READY", ready: "14:15", now: "14:25", eta: "14:35"},
			true, false, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 10"}, "ready at 14:15, no offer yet"},
		{"found late, then delivered", history{status: "DELIVERED", ready: "14:15", nobodyFree: true, offers: []string{"14:24 14:24:10 ACCEPTED"}, assigned: "14:24:10", done: "14:26"},
			true, false, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 9"}, "ready at 14:15, first offer at 14:24, accepted at 14:24, no free rider nearby"},
		{"ready in time, but the ETA counts a rider who has yet to be found", history{status: "READY", ready: "14:15", now: "14:15:05", eta: "14:25"},
			false, true, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 3"}, "ready at 14:15, no rider yet"},
		{"almost ready, the same", history{status: "ACCEPTED", now: "14:14", eta: "14:24"},
			false, true, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 2"}, "food not ready yet, no rider yet"},

		{"riders who don't answer", history{status: "READY", ready: "14:15",
			offers: []string{"14:15 14:18 EXPIRED", "14:18 14:21 EXPIRED", "14:21 14:23 DECLINED", "14:23 14:23:30 PENDING"}, now: "14:23:10", eta: "14:33"},
			true, false, RidersNotResponding, []string{"RIDERS_NOT_RESPONDING 8"}, "ready at 14:15, 2 offers ran out, 1 offer declined"},
		{"riders who don't answer, and pauses", history{status: "READY", ready: "14:15",
			offers: []string{"14:16 14:19 EXPIRED", "14:21 14:23 DECLINED"}, now: "14:23", eta: "14:33"},
			true, false, RidersNotResponding, []string{"NO_RIDER_AVAILABLE 3", "RIDERS_NOT_RESPONDING 5"}, "ready at 14:15, 1 offer ran out, 1 offer declined"},
		{"the offer that was accepted costs nothing", history{status: "READY", ready: "14:15", offers: []string{"14:15 14:16 ACCEPTED"}, assigned: "14:16", lastSeen: "14:16", now: "14:16", eta: "14:18"},
			false, false, OnTime, nil, ""},

		{"rider on time", history{status: "PICKED_UP", ready: "14:15", assigned: "14:15", pickedUp: "14:17", lastSeen: "14:18", now: "14:18", eta: "14:19"},
			false, false, OnTime, []string{"RIDER_SLOW 2"}, ""},
		{"rider slow", history{status: "PICKED_UP", ready: "14:15", assigned: "14:15", pickedUp: "14:20", lastSeen: "14:24", now: "14:24", eta: "14:30"},
			true, false, RiderSlow, []string{"RIDER_SLOW 13"}, "assigned at 14:15, picked up at 14:20, expected at 14:30, 2 minutes planned"},
		{"rider was slow", history{status: "DELIVERED", ready: "14:15", assigned: "14:15", pickedUp: "14:20", done: "14:40"},
			true, false, RiderSlow, []string{"RIDER_SLOW 23"}, "assigned at 14:15, picked up at 14:20, delivered at 14:40, 2 minutes planned"},
		{"rider silent", history{status: "PICKED_UP", ready: "14:15", assigned: "14:15", pickedUp: "14:16", lastSeen: "14:17", now: "14:30", eta: "14:31"},
			true, false, RiderOffline, []string{"RIDER_OFFLINE 13", "RIDER_SLOW 1"}, "assigned at 14:15, last seen at 14:17"},
		{"silent for exactly a minute is not offline", history{status: "PICKED_UP", ready: "14:15", assigned: "14:15", lastSeen: "14:23", now: "14:24", eta: "14:25"},
			true, false, RiderSlow, []string{"RIDER_SLOW 8"}, "assigned at 14:15, expected at 14:25, 2 minutes planned"},
		{"nobody knows where the rider is", history{status: "PICKED_UP", ready: "14:15", assigned: "14:15", now: "14:24", eta: "14:25"},
			true, false, RiderSlow, []string{"RIDER_SLOW 8"}, "assigned at 14:15, expected at 14:25, 2 minutes planned"},
		{"the rider never sent a position", history{status: "READY", ready: "14:15", assigned: "14:15", unseenSince: "10:00", now: "14:24", eta: "14:34"},
			true, false, RiderOffline, []string{"RIDER_OFFLINE 9", "RIDER_SLOW 8"}, "assigned at 14:15, no position from the rider since 14:15"},
		{"Redis lost all positions some minutes ago", history{status: "READY", ready: "14:15", assigned: "14:15", unseenSince: "14:18", now: "14:30", eta: "14:34"},
			true, false, RiderOffline, []string{"RIDER_OFFLINE 12", "RIDER_SLOW 5"}, "assigned at 14:15, no position from the rider since 14:18"},
		{"Redis has only just started again", history{status: "READY", ready: "14:15", assigned: "14:15", unseenSince: "14:23:55", now: "14:24", eta: "14:34"},
			true, false, RiderSlow, []string{"RIDER_SLOW 17"}, "assigned at 14:15, expected at 14:34, 2 minutes planned"},
		{"no position yet, a moment after the assignment", history{status: "READY", ready: "14:23", assigned: "14:23", unseenSince: "10:00", now: "14:24", eta: "14:30"},
			true, false, RestaurantSlow, []string{"RESTAURANT_SLOW 8", "RIDER_SLOW 5"}, "accepted at 14:00, ready at 14:23, 15 minutes planned"},

		{"a bit of everything", history{status: "DELIVERED", ready: "14:20", nobodyFree: true,
			offers: []string{"14:29 14:33 EXPIRED", "14:33 14:33:10 ACCEPTED"}, assigned: "14:33:10", pickedUp: "14:36", done: "14:42:10"},
			true, false, NoRiderAvailable, []string{"RESTAURANT_SLOW 5", "NO_RIDER_AVAILABLE 9", "RIDERS_NOT_RESPONDING 4", "RIDER_SLOW 7"},
			"ready at 14:20, first offer at 14:29, accepted at 14:33, no free rider nearby"},
		{"a tie goes to what came first", history{status: "DELIVERED", ready: "14:20", assigned: "14:25", done: "14:32"},
			true, false, RestaurantSlow, []string{"RESTAURANT_SLOW 5", "NO_RIDER_AVAILABLE 5", "RIDER_SLOW 5"}, "accepted at 14:00, ready at 14:20, 15 minutes planned"},
		{"delivered at the last moment", history{status: "DELIVERED", ready: "14:15", assigned: "14:15", done: "14:22"},
			false, false, OnTime, []string{"RIDER_SLOW 5"}, ""},
		{"29 seconds are no reason", history{status: "ACCEPTED", now: "14:15:29", eta: "14:20"}, false, false, OnTime, nil, ""},
		{"30 seconds are", history{status: "ACCEPTED", now: "14:15:30", eta: "14:20"}, false, false, OnTime, []string{"RESTAURANT_SLOW 1"}, ""},

		{"cancelled in time", history{status: "CANCELLED", ready: "14:15", done: "14:16", now: "18:00"}, false, false, "", []string{"NO_RIDER_AVAILABLE 1"}, ""},
		{"cancelled before it was paid", history{status: "CANCELLED", unpaid: true, unaccepted: true, done: "14:16", now: "18:00"},
			false, false, "", []string{"PAYMENT_PENDING 21"}, ""},
		{"cancelled because nobody came", history{status: "CANCELLED", ready: "14:15", nobodyFree: true, done: "14:45", now: "18:00"},
			true, false, NoRiderAvailable, []string{"NO_RIDER_AVAILABLE 30"}, "ready at 14:15, no offer yet, no free rider nearby"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Classify(tt.history.build())
			var got []string
			var evidence string
			for _, c := range r.Causes {
				got = append(got, fmt.Sprintf("%s %d", c.Reason, c.Minutes))
				if c.Reason == r.Main {
					evidence = c.Evidence
				}
			}
			if r.Late != tt.late || r.RunningLate != tt.running || r.Main != tt.main {
				t.Errorf("got late %v, running late %v, %s; want %v, %v, %s", r.Late, r.RunningLate, r.Main, tt.late, tt.running, tt.main)
			}
			if !slices.Equal(got, tt.causes) {
				t.Errorf("got  %q\nwant %q", got, tt.causes)
			}
			if evidence != tt.evidence {
				t.Errorf("got evidence  %q\nwant          %q", evidence, tt.evidence)
			}
		})
	}
}

// Orders from before step 5, or written by hand, lack some of their times.
func TestDelayRulesWithMissingTimes(t *testing.T) {
	rider := uuid.New()
	for _, status := range []string{"PLACED", "ACCEPTED", "READY", "PICKED_UP", "DELIVERED", "CANCELLED"} {
		for _, promised := range []*time.Time{nil, ptr("14:00")} {
			for _, rider := range []*uuid.UUID{nil, &rider} {
				r := Classify(Case{Order: dbgen.Order{Status: status, PlacedAt: at("13:00"), PromisedAt: promised, RiderID: rider}}, at("15:00"))
				if delayed := r.Late || r.RunningLate; delayed && (r.Main == "" || r.Main == OnTime || len(r.Causes) == 0) {
					t.Errorf("%s: late without a reason: %+v", status, r)
				}
			}
		}
	}
}

// Every delay has a reason, and the costs add up to it: the delay is what they sum
// to, less the slack of the promise and the few seconds until a rider accepted.
func TestCostsAddUpToTheDelay(t *testing.T) {
	const far = 0.03 // degrees north, about 3.3 km
	for _, prep := range []int{0, 5, 15} {
		for _, cook := range []int{0, 10, 40} {
			for _, wait := range []int{0, 1, 20} {
				for _, ride := range []int{0, 15, 60} {
					h := history{status: "DELIVERED", done: "15:00"}
					c, _ := h.build()
					c.Prep = time.Duration(prep) * time.Minute
					c.Order.DropLat += far
					start := *c.Order.AcceptedAt
					promise := eta.Estimate(nil, nil, eta.Order{
						Pickup: geo.Point{Lat: c.Order.PickupLat, Lng: c.Order.PickupLng},
						Drop:   geo.Point{Lat: c.Order.DropLat, Lng: c.Order.DropLng}, PrepLeft: c.Prep,
					}) + 5*time.Minute
					c.Order.PromisedAt = new(start.Add(promise))
					ready := start.Add(time.Duration(cook) * time.Minute)
					assigned := ready.Add(time.Duration(wait) * time.Minute)
					done := assigned.Add(time.Duration(ride) * time.Minute)
					c.Order.ReadyAt, c.Order.RiderID, c.Order.DeliveredAt = &ready, new(uuid.New()), &done
					c.Events = []dbgen.OrderEvent{{Type: orders.EventRiderAssigned, At: assigned}}
					r := Classify(c, done)
					var sum time.Duration
					for _, cause := range r.Causes {
						sum += cause.cost
					}
					if r.Late && (r.Main == OnTime || sum < r.Behind+5*time.Minute-3*leastDelay) {
						t.Errorf("prep %d, cook %d, wait %d, ride %d: %v late, but the reasons explain %v: %+v",
							prep, cook, wait, ride, r.Behind, sum, r.Causes)
					}
				}
			}
		}
	}
}
