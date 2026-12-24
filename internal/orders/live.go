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
}

// RiderPosition is an order's rider. The position is null when nobody knows it,
// and once the order is finished.
type RiderPosition struct {
	ID        uuid.UUID  `json:"id"`
	Lat       *float64   `json:"lat"`
	Lng       *float64   `json:"lng"`
	UpdatedAt *time.Time `json:"updated_at"`
	Stale     bool       `json:"stale"` // not a fresh position from the rider's phone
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
