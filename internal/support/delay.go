package support

import (
	"fmt"
	"strings"
	"time"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// Reason is what cost an order time.
type Reason string

// The seven reasons.
const (
	PaymentPending      Reason = "PAYMENT_PENDING"
	RestaurantSlow      Reason = "RESTAURANT_SLOW"
	NoRiderAvailable    Reason = "NO_RIDER_AVAILABLE"
	RidersNotResponding Reason = "RIDERS_NOT_RESPONDING"
	RiderOffline        Reason = "RIDER_OFFLINE"
	RiderSlow           Reason = "RIDER_SLOW"
	OnTime              Reason = "ON_TIME"
)

// leastDelay is the shortest delay worth a mention. It rounds to one minute.
const leastDelay = 30 * time.Second

// Case is all that the delay rules look at.
type Case struct {
	Order        dbgen.Order
	Events       []dbgen.OrderEvent // of this order, oldest first
	Offers       []dbgen.Offer      // of this order, oldest first
	Prep         time.Duration      // how long the restaurant plans to cook
	Live         orders.Live
	OfflineAfter time.Duration
}

// Cause is one reason, with the time it cost.
type Cause struct {
	Reason   Reason `json:"reason"`
	Minutes  int    `json:"minutes"`
	Evidence string `json:"evidence"` // times are in UTC

	cost time.Duration
}

// Report says whether an order is late, and why.
type Report struct {
	Late        bool // it ended after the promise, or is still open after it
	RunningLate bool // not late yet, but the ETA is after the promise
	Behind      time.Duration
	// Main is the reason that cost the most time. It is "" for an order that was
	// cancelled before it could be late.
	Main   Reason
	Causes []Cause // in the order in which they happened
}

// Classify applies the delay rules of ARCHITECTURE section 10. It is a pure function.
//
// The rules follow the promise (orders.promised_at), which plans for the kitchen,
// for the handoff and for the ride. Whatever took longer than that is a cost, and
// no minute is counted twice. So the costs add up to the delay plus the five minutes
// of slack in the promise. Waiting for the payment comes before the promise and can't
// break it, so it counts only while the order has not been accepted.
func Classify(c Case, now time.Time) Report {
	o, status := c.Order, orders.Status(c.Order.Status)
	end := now
	switch status {
	case orders.Delivered:
		end = timeOr(o.DeliveredAt, now)
	case orders.Cancelled:
		end = timeOr(o.CancelledAt, now)
	}
	arrival := end
	if !status.Finished() {
		arrival = timeOr(c.Live.ETAAt, end)
	}

	var r Report
	if o.PromisedAt != nil {
		r.Late = end.After(*o.PromisedAt)
		r.RunningLate = !r.Late && arrival.After(*o.PromisedAt)
		r.Behind = max(0, arrival.Sub(*o.PromisedAt))
	}
	add := func(reason Reason, cost time.Duration, evidence string) {
		if cost >= leastDelay {
			r.Causes = append(r.Causes, newCause(reason, cost, evidence))
		}
	}

	if status == orders.Placed || status == orders.Cancelled && o.AcceptedAt == nil {
		c.beforeAcceptance(&r, end)
	} else {
		c.kitchen(end, add)
		if assigned := c.search(end, add); assigned != nil {
			c.ride(*assigned, arrival, now, add)
		}
	}

	delayed := r.Late || r.RunningLate
	switch {
	case status == orders.Placed || delayed:
		if len(r.Causes) == 0 {
			r.Causes = append(r.Causes, c.unexplained(r.Behind))
		}
		main := r.Causes[0]
		for _, cause := range r.Causes[1:] {
			if cause.cost > main.cost {
				main = cause
			}
		}
		r.Main = main.Reason
	case status != orders.Cancelled:
		r.Main = OnTime
	}
	return r
}

// beforeAcceptance always finds a cause: it says what the order is waiting for.
func (c Case) beforeAcceptance(r *Report, end time.Time) {
	o := c.Order
	paid := c.eventAt(orders.EventPayment)
	if paid == nil {
		if o.PaymentStatus == orders.PaymentPending {
			r.Causes = append(r.Causes, newCause(PaymentPending, end.Sub(o.PlacedAt),
				fmt.Sprintf("placed at %s, not paid yet", clockTime(o.PlacedAt))))
			return
		}
		paid = &o.PlacedAt
	}
	if wait := paid.Sub(o.PlacedAt); wait >= leastDelay {
		r.Causes = append(r.Causes, newCause(PaymentPending, wait,
			fmt.Sprintf("placed at %s, paid at %s", clockTime(o.PlacedAt), clockTime(*paid))))
	}
	r.Causes = append(r.Causes, newCause(RestaurantSlow, end.Sub(*paid),
		fmt.Sprintf("paid at %s, not accepted yet", clockTime(*paid))))
}

func (c Case) kitchen(end time.Time, add func(Reason, time.Duration, string)) {
	o := c.Order
	accepted := timeOr(o.AcceptedAt, o.PlacedAt)
	outcome := "not ready yet"
	switch {
	case o.ReadyAt != nil:
		end, outcome = *o.ReadyAt, "ready at "+clockTime(*o.ReadyAt)
	case orders.Status(o.Status) != orders.Accepted && orders.Status(o.Status) != orders.Cancelled:
		return // it was ready, but nobody wrote down when
	}
	add(RestaurantSlow, end.Sub(accepted)-c.Prep, fmt.Sprintf("accepted at %s, %s, %s planned",
		clockTime(accepted), outcome, minutes(c.Prep)))
}

// search returns when a rider took the order, or nil when none did.
func (c Case) search(end time.Time, add func(Reason, time.Duration, string)) (assigned *time.Time) {
	o := c.Order
	assigned = c.eventAt(orders.EventRiderAssigned)
	for _, f := range c.Offers {
		if assigned == nil && f.Status == "ACCEPTED" {
			assigned = f.RespondedAt
		}
	}
	if o.ReadyAt == nil {
		if assigned == nil && o.RiderID != nil {
			assigned = new(timeOr(o.PickedUpAt, end))
		}
		return assigned
	}
	if assigned == nil && o.RiderID != nil {
		assigned = o.ReadyAt
	}
	ready, found := *o.ReadyAt, end
	if assigned != nil {
		found = *assigned
	}

	var offered, refused time.Duration // no two offers for one order are open at once
	var ranOut, declined int
	for _, f := range c.Offers {
		from, to := later(f.CreatedAt, ready), earlier(timeOr(f.RespondedAt, f.ExpiresAt), found)
		open := max(0, to.Sub(from))
		offered += open
		switch f.Status {
		case "EXPIRED":
			ranOut++
			refused += open
		case "DECLINED":
			declined++
			refused += open
		}
	}

	parts := []string{"ready at " + clockTime(ready)}
	if len(c.Offers) > 0 {
		parts = append(parts, "first offer at "+clockTime(c.Offers[0].CreatedAt))
	} else {
		parts = append(parts, "no offer yet")
	}
	if assigned != nil {
		parts = append(parts, "accepted at "+clockTime(*assigned))
	}
	if c.eventAt(orders.EventNoRider) != nil {
		parts = append(parts, "no free rider nearby")
	}
	add(NoRiderAvailable, found.Sub(ready)-offered, strings.Join(parts, ", "))

	parts = parts[:1]
	if ranOut > 0 {
		parts = append(parts, plural(ranOut, "offer")+" ran out")
	}
	if declined > 0 {
		parts = append(parts, plural(declined, "offer")+" declined")
	}
	add(RidersNotResponding, refused, strings.Join(parts, ", "))
	return assigned
}

func (c Case) ride(assigned, arrival, now time.Time, add func(Reason, time.Duration, string)) {
	o, status := c.Order, orders.Status(c.Order.Status)
	var silent time.Duration
	switch r := c.Live.Rider; {
	case status.Finished() || r == nil:
	case r.UpdatedAt != nil && now.Sub(*r.UpdatedAt) > c.OfflineAfter:
		silent = max(0, now.Sub(later(*r.UpdatedAt, assigned)))
		add(RiderOffline, silent, fmt.Sprintf("assigned at %s, last seen at %s", clockTime(assigned), clockTime(*r.UpdatedAt)))
	case r.UnseenSince != nil && now.Sub(later(*r.UnseenSince, assigned)) > c.OfflineAfter:
		since := later(*r.UnseenSince, assigned)
		silent = now.Sub(since)
		add(RiderOffline, silent, fmt.Sprintf("assigned at %s, no position from the rider since %s", clockTime(assigned), clockTime(since)))
	}

	pickup, drop := geo.Point{Lat: o.PickupLat, Lng: o.PickupLng}, geo.Point{Lat: o.DropLat, Lng: o.DropLng}
	planned := max(0, eta.Approach()-c.Prep) + eta.Handoff + eta.Travel(pickup.DistanceTo(drop))
	parts := []string{"assigned at " + clockTime(assigned)}
	if o.PickedUpAt != nil {
		parts = append(parts, "picked up at "+clockTime(*o.PickedUpAt))
	}
	switch status {
	case orders.Delivered:
		parts = append(parts, "delivered at "+clockTime(arrival))
	case orders.Cancelled:
		parts = append(parts, "cancelled at "+clockTime(arrival))
	default:
		parts = append(parts, "expected at "+clockTime(arrival))
	}
	parts = append(parts, minutes(planned)+" planned")
	// While the rider is silent, the ETA moves away minute by minute.
	add(RiderSlow, arrival.Sub(assigned)-planned-silent, strings.Join(parts, ", "))
}

// unexplained is the cause of a delay that no step has caused so far. That happens
// when the food is ready, or almost, and nobody is on the way to it: the ETA then
// counts the way of a rider who has yet to be found.
func (c Case) unexplained(behind time.Duration) Cause {
	if c.Order.RiderID != nil {
		return newCause(RiderSlow, max(behind, leastDelay), "the ETA is after the promise")
	}
	food := "food not ready yet"
	if c.Order.ReadyAt != nil {
		food = "ready at " + clockTime(*c.Order.ReadyAt)
	}
	return newCause(NoRiderAvailable, max(behind, leastDelay), food+", no rider yet")
}

// eventAt returns when the first event of a kind happened, or nil.
func (c Case) eventAt(kind string) *time.Time {
	for _, e := range c.Events {
		if e.Type == kind {
			return &e.At
		}
	}
	return nil
}

func newCause(reason Reason, cost time.Duration, evidence string) Cause {
	cost = max(0, cost)
	return Cause{Reason: reason, Minutes: wholeMinutes(cost), Evidence: evidence, cost: cost}
}

func wholeMinutes(d time.Duration) int { return int(d.Round(time.Minute) / time.Minute) }

func minutes(d time.Duration) string { return plural(wholeMinutes(d), "minute") }

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func clockTime(t time.Time) string { return t.UTC().Format("15:04") }

func timeOr(t *time.Time, fallback time.Time) time.Time {
	if t == nil {
		return fallback
	}
	return *t
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
