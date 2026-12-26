package track

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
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
	route []stop // everything the rider still has to deliver, this order too
}

// Live returns what GET /api/orders/{id} adds to an order. Without Redis there is
// no position, and the ETA is that of a rider whose position nobody knows.
func (h *Hub) Live(ctx context.Context, order dbgen.Order) (orders.Live, error) {
	all, err := h.LiveMany(ctx, []dbgen.Order{order})
	return all[order.ID], err
}

// LiveMany is Live for many orders at once, by order id. The number of queries does
// not depend on how many there are.
func (h *Hub) LiveMany(ctx context.Context, list []dbgen.Order) (map[uuid.UUID]orders.Live, error) {
	var cooking, moving []dbgen.Order
	var couriers []uuid.UUID
	for _, o := range list {
		if kitchenIsBusy(o) {
			cooking = append(cooking, o)
		}
		if onTheWay(o) {
			moving = append(moving, o)
			couriers = append(couriers, *o.RiderID)
		}
	}
	prep, err := h.prep(ctx, cooking...)
	if err != nil {
		return nil, err
	}
	routes, err := h.routes(ctx, moving...)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(couriers, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	couriers = slices.Compact(couriers)
	at, answered := h.positions(ctx, couriers...)
	var upSince *time.Time
	if answered && len(at) < len(couriers) {
		if t, err := h.store.UpSince(ctx); err != nil {
			slog.WarnContext(ctx, "could not tell how long riders have been silent", "error", err)
		} else {
			upSince = &t
		}
	}

	now := h.now()
	out := make(map[uuid.UUID]orders.Live, len(list))
	for _, o := range list {
		known := facts{prep: prep[o.RestaurantID]}
		var position *riders.Position
		if onTheWay(o) {
			position, known.route = at[*o.RiderID], routes[*o.RiderID]
		}
		live := view(o, known, position, now)
		if onTheWay(o) && position == nil {
			live.Rider.UnseenSince = upSince
		}
		out[o.ID] = live
	}
	return out, nil
}

// StopsBefore returns how many deliveries the riders make before each of these orders,
// by order id. It leaves out orders without a rider and finished ones. It costs one
// query, and one question to Redis, however many orders there are.
func (h *Hub) StopsBefore(ctx context.Context, list []dbgen.Order) (map[uuid.UUID]int, error) {
	var moving []dbgen.Order
	var couriers []uuid.UUID
	for _, o := range list {
		if onTheWay(o) {
			moving = append(moving, o)
			couriers = append(couriers, *o.RiderID)
		}
	}
	routes, err := h.routes(ctx, moving...)
	if err != nil {
		return nil, err
	}
	at, _ := h.positions(ctx, couriers...)
	out := make(map[uuid.UUID]int, len(moving))
	for _, o := range moving {
		ahead, _ := plan(routes[*o.RiderID], o, at[*o.RiderID])
		out[o.ID] = len(ahead)
	}
	return out, nil
}

func kitchenIsBusy(o dbgen.Order) bool {
	return o.Status == string(orders.Placed) || o.Status == string(orders.Accepted)
}

// onTheWay reports whether there is a rider whose position matters.
func onTheWay(o dbgen.Order) bool {
	return o.RiderID != nil && !orders.Status(o.Status).Finished()
}

// prep returns how long the restaurants of these orders cook, by restaurant.
func (h *Hub) prep(ctx context.Context, list ...dbgen.Order) (map[uuid.UUID]time.Duration, error) {
	if len(list) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, o := range list {
		ids[i] = o.RestaurantID
	}
	rows, err := dbgen.New(h.pool).ListPrepMinutes(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load prep times: %w", err)
	}
	out := make(map[uuid.UUID]time.Duration, len(rows))
	for _, r := range rows {
		out[r.ID] = time.Duration(r.PrepMinutes) * time.Minute
	}
	return out, nil
}

// positions leaves out the riders whose position is not known. When the store didn't
// answer, nobody can say why, and answered is false.
func (h *Hub) positions(ctx context.Context, couriers ...uuid.UUID) (at map[uuid.UUID]*riders.Position, answered bool) {
	if len(couriers) == 0 {
		return nil, true
	}
	at, err := h.store.Positions(ctx, couriers...)
	if err != nil {
		slog.WarnContext(ctx, "could not load where riders are", "riders", len(couriers), "error", err)
	}
	return at, err == nil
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
	ahead, sameStop := plan(known.route, o, at)
	own.SameStop = sameStop
	left := eta.Estimate(rider, ahead, own)
	live.ETASeconds = new(int(math.Round(left.Seconds())))
	live.ETAAt = new(now.Add(left).Round(time.Second))
	if live.Rider != nil {
		live.StopsBefore = new(len(ahead))
	}
	return live
}
