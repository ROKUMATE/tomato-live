package orders

import (
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// Live is what a follower sees of an order besides its status. Package track fills
// it in, for its stream and for GET /api/orders/{id}.
type Live struct {
	Rider      *RiderPosition `json:"rider"` // null while there is no rider
	ETASeconds *int           `json:"eta_seconds"`
	ETAAt      *time.Time     `json:"eta_at"`
	// StopsBefore is how many deliveries the rider makes before this one. It is nil
	// without a rider and once the order is finished. Every response has it next to
	// the rider's name, so it is not encoded here.
	StopsBefore *int `json:"-"`
}

// Steps is when an order reached each step, and when it was promised.
type Steps struct {
	PlacedAt        time.Time  `json:"placed_at"`
	AcceptedAt      *time.Time `json:"accepted_at"`
	ReadyAt         *time.Time `json:"ready_at"`
	RiderAssignedAt *time.Time `json:"rider_assigned_at"`
	PickedUpAt      *time.Time `json:"picked_up_at"`
	DeliveredAt     *time.Time `json:"delivered_at"`
	CancelledAt     *time.Time `json:"cancelled_at"`
	PromisedAt      *time.Time `json:"promised_at"`
}

// StepsOf returns the steps of an order.
func StepsOf(o dbgen.Order) Steps {
	return Steps{
		PlacedAt: o.PlacedAt, AcceptedAt: o.AcceptedAt, ReadyAt: o.ReadyAt, RiderAssignedAt: o.RiderAssignedAt,
		PickedUpAt: o.PickedUpAt, DeliveredAt: o.DeliveredAt, CancelledAt: o.CancelledAt, PromisedAt: o.PromisedAt,
	}
}

// AsOf returns the order as it was at an earlier step: without what came later.
// rider says whether it had its rider by then.
func AsOf(o dbgen.Order, step Status, rider bool) dbgen.Order {
	o.Status = string(step)
	if !rider {
		o.RiderID, o.RiderAssignedAt = nil, nil
	}
	if step.Finished() {
		return o
	}
	o.DeliveredAt, o.CancelledAt = nil, nil
	if step != PickedUp {
		o.PickedUpAt = nil
	}
	if step == Placed || step == Accepted {
		o.ReadyAt = nil
	}
	if step == Placed {
		o.AcceptedAt, o.PromisedAt, o.PrepMinutes = nil, nil, nil
	}
	return o
}

// RiderPosition is an order's rider. The position is null when nobody knows it,
// and once the order is finished.
type RiderPosition struct {
	ID        uuid.UUID  `json:"id"`
	Lat       *float64   `json:"lat"`
	Lng       *float64   `json:"lng"`
	UpdatedAt *time.Time `json:"updated_at"`
	Stale     bool       `json:"stale"` // not a fresh position from the rider's phone
	// UnseenSince is set when the location store answered and knows no position. It
	// would know one from any later time, as it forgets everything when it restarts.
	UnseenSince *time.Time `json:"-"`
}

// MayView reports whether p may see an order: its customer, its restaurant, its
// rider, and admins.
func MayView(order dbgen.Order, p auth.Principal) bool {
	return owns(order, Actor{Role: p.Role, ID: p.ID})
}

// Finished reports whether s is a status that nothing follows.
func (s Status) Finished() bool { return s == Delivered || s == Cancelled }

// StepsSince returns the statuses that order went through after from, oldest
// first, up to the one it has now. It is empty when order isn't further than from.
func StepsSince(from Status, order dbgen.Order) []Status {
	path := []Status{Placed, Accepted, Ready, PickedUp, Delivered}
	last := Status(order.Status)
	if last == Cancelled {
		// The timestamps tell how far it had come.
		switch {
		case order.ReadyAt != nil:
			path = append(path[:3], Cancelled)
		case order.AcceptedAt != nil:
			path = append(path[:2], Cancelled)
		default:
			path = append(path[:1], Cancelled)
		}
	}
	start, end := slices.Index(path, from), slices.Index(path, last)
	if start < 0 && from != Cancelled {
		return path[end:] // ahead of the timestamps: only the last step is sure
	}
	if start < 0 || end <= start {
		return nil
	}
	return path[start+1 : end+1]
}
