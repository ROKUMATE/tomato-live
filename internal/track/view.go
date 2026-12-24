package track

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// staleAfter is how long a position stays fresh: four pings.
const staleAfter = 20 * time.Second

// facts is what the ETA needs besides the order, the position and the time.
type facts struct {
	prep  time.Duration
	ahead []eta.Order // what the rider delivers before this order
}

// Live returns what GET /api/orders/{id} adds to an order. Without Redis there is
// no position, and the ETA is that of a rider whose position nobody knows.
func (h *Hub) Live(ctx context.Context, order dbgen.Order) (orders.Live, error) {
	var known facts
	var err error
	if kitchenIsBusy(order) {
		if known.prep, err = h.prep(ctx, order); err != nil {
			return orders.Live{}, err
		}
	}
	var at *riders.Position
	if onTheWay(order) {
		if known.ahead, err = h.ahead(ctx, order); err != nil {
			return orders.Live{}, err
		}
		at = h.position(ctx, *order.RiderID)
	}
	return view(order, known, at, h.now()), nil
}

func kitchenIsBusy(o dbgen.Order) bool {
	return o.Status == string(orders.Placed) || o.Status == string(orders.Accepted)
}

// onTheWay reports whether there is a rider whose position matters.
func onTheWay(o dbgen.Order) bool {
	return o.RiderID != nil && !orders.Status(o.Status).Finished()
}

func (h *Hub) prep(ctx context.Context, o dbgen.Order) (time.Duration, error) {
	minutes, err := dbgen.New(h.pool).GetPrepMinutes(ctx, o.RestaurantID)
	if err != nil {
		return 0, fmt.Errorf("load prep time: %w", err)
	}
	return time.Duration(minutes) * time.Minute, nil
}

// ahead returns the orders that the rider of o finishes before it.
func (h *Hub) ahead(ctx context.Context, o dbgen.Order) ([]eta.Order, error) {
	stops, err := dbgen.New(h.pool).ListRiderStops(ctx, o.RiderID)
	if err != nil {
		return nil, fmt.Errorf("load the rider's orders: %w", err)
	}
	var ahead []eta.Order
	for _, s := range stops {
		if s.ID == o.ID {
			return ahead, nil
		}
		ahead = append(ahead, eta.Order{
			Pickup:   geo.Point{Lat: s.PickupLat, Lng: s.PickupLng},
			Drop:     geo.Point{Lat: s.DropLat, Lng: s.DropLng},
			PickedUp: s.Status == string(orders.PickedUp),
		})
	}
	return nil, nil // o was delivered or cancelled since it was read
}

// position returns nil when the rider's position is not known, for whatever reason.
func (h *Hub) position(ctx context.Context, rider uuid.UUID) *riders.Position {
	at, err := h.store.Position(ctx, rider)
	if err != nil {
		slog.WarnContext(ctx, "could not load where a rider is", "rider_id", rider, "error", err)
	}
	return at
}

// view puts together what a follower sees. at is nil when nobody knows where the
// rider is. The ETA counts from the last known position, so it stays what it was
// when a rider falls silent.
func view(o dbgen.Order, known facts, at *riders.Position, now time.Time) orders.Live {
	var live orders.Live
	status := orders.Status(o.Status)
	if o.RiderID != nil {
		live.Rider = &orders.RiderPosition{ID: *o.RiderID, Stale: true}
	}
	switch status {
	case orders.Cancelled:
		return live
	case orders.Delivered:
		live.ETASeconds, live.ETAAt = new(0), o.DeliveredAt
		return live
	}

	own := eta.Order{
		Pickup:   geo.Point{Lat: o.PickupLat, Lng: o.PickupLng},
		Drop:     geo.Point{Lat: o.DropLat, Lng: o.DropLng},
		PickedUp: status == orders.PickedUp,
	}
	switch {
	case status == orders.Accepted && o.AcceptedAt != nil:
		own.PrepLeft = max(0, o.AcceptedAt.Add(known.prep).Sub(now))
	case kitchenIsBusy(o):
		own.PrepLeft = known.prep
	}
	var rider *eta.Rider
	if live.Rider != nil && at != nil {
		live.Rider.Lat, live.Rider.Lng, live.Rider.UpdatedAt = &at.At.Lat, &at.At.Lng, &at.SeenAt
		live.Rider.Stale = at.Seeded || now.Sub(at.SeenAt) > staleAfter
		rider = &eta.Rider{At: at.At, Speed: at.Speed}
	}
	left := eta.Estimate(rider, known.ahead, own)
	live.ETASeconds = new(int(math.Round(left.Seconds())))
	live.ETAAt = new(now.Add(left).Round(time.Second))
	return live
}
