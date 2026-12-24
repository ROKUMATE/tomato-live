package track

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// leftAfter is how many metres from the restaurant a rider has surely left it.
const leftAfter = 200

// stop is an order that a rider still has to deliver.
type stop struct {
	id          uuid.UUID
	batchedWith *uuid.UUID
	acceptedAt  *time.Time
	pickedUpAt  *time.Time // nil until then
	order       eta.Order
}

// routes returns what the riders of these orders still have to deliver, by rider, in
// the order in which they would without batching. All orders must have a rider.
func (h *Hub) routes(ctx context.Context, list ...dbgen.Order) (map[uuid.UUID][]stop, error) {
	if len(list) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, o := range list {
		ids[i] = *o.RiderID
	}
	rows, err := dbgen.New(h.pool).ListRiderStops(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load the riders' orders: %w", err)
	}
	out := make(map[uuid.UUID][]stop, len(list))
	for _, r := range rows {
		s := stop{id: r.ID, batchedWith: r.BatchedWith, acceptedAt: r.AcceptedAt, order: eta.Order{
			Pickup:   geo.Point{Lat: r.PickupLat, Lng: r.PickupLng},
			Drop:     geo.Point{Lat: r.DropLat, Lng: r.DropLng},
			PickedUp: r.Status == string(orders.PickedUp),
		}}
		if s.order.PickedUp {
			s.pickedUpAt = r.PickedUpAt
		}
		out[*r.RiderID] = append(out[*r.RiderID], s)
	}
	return out, nil
}

// plan returns what the rider finishes before own, and whether own is picked up at
// the same stop as something else.
//
// Batched orders are one stop at the restaurant, and then their customers in the
// order in which the rider accepted them. That also holds between the two pickups,
// whichever of them comes first. Only a rider who has left without a part of the
// batch has to come back, once, for everything that is still there.
func plan(route []stop, own dbgen.Order, at *riders.Position) (ahead []eta.Order, sameStop bool) {
	batches := map[uuid.UUID][]stop{}
	for _, s := range route {
		if s.id == own.ID { // own may be newer, or a step on the way there
			s.pickedUpAt = nil
			if s.order.PickedUp = own.Status == string(orders.PickedUp); s.order.PickedUp {
				s.pickedUpAt = own.PickedUpAt
			}
		}
		key := batchOf(route, s)
		batches[key] = append(batches[key], s)
	}
	done := map[uuid.UUID]bool{}
	for _, s := range route {
		if done[s.id] {
			continue
		}
		together := batches[batchOf(route, s)]
		if apart(together, at) {
			if now := find(together, s.id); now.order.PickedUp {
				together = []stop{*now}
			} else {
				together = slices.DeleteFunc(slices.Clone(together), func(s stop) bool { return s.order.PickedUp })
			}
		}
		for _, next := range oneStop(together) {
			done[next.id] = true
			if next.id == own.ID {
				return ahead, next.order.SameStop
			}
			ahead = append(ahead, next.order)
		}
	}
	return nil, false // the order ended since its route was read
}

// batchOf names the batch of a stop: by the first order of it, which may be delivered
// already.
func batchOf(route []stop, s stop) uuid.UUID {
	for range route { // each step goes to an order that was accepted earlier
		if s.batchedWith == nil {
			break
		}
		before := find(route, *s.batchedWith)
		if before == nil {
			return *s.batchedWith
		}
		s = *before
	}
	return s.id
}

func find(route []stop, id uuid.UUID) *stop {
	if i := slices.IndexFunc(route, func(s stop) bool { return s.id == id }); i >= 0 {
		return &route[i]
	}
	return nil
}

// apart reports whether the rider has left the restaurant with only a part of a
// batch. A position from before the last pickup doesn't say so: they were at the
// restaurant after that.
func apart(batch []stop, at *riders.Position) bool {
	var last *time.Time
	missing := false
	for _, s := range batch {
		switch {
		case !s.order.PickedUp:
			missing = true
		case last == nil || s.pickedUpAt != nil && s.pickedUpAt.After(*last):
			last = s.pickedUpAt
		}
	}
	return missing && last != nil && at != nil && !at.Seeded && at.SeenAt.After(*last) &&
		at.At.DistanceTo(batch[0].order.Pickup) > leftAfter
}

// oneStop puts a batch into the order in which it is delivered. Only the first
// pickup costs a way and a handoff, and none does once the rider has begun.
func oneStop(batch []stop) []stop {
	batch = slices.Clone(batch)
	slices.SortStableFunc(batch, func(a, b stop) int {
		if a.acceptedAt == nil || b.acceptedAt == nil {
			return 0
		}
		return cmp.Compare(a.acceptedAt.UnixNano(), b.acceptedAt.UnixNano())
	})
	begun := slices.ContainsFunc(batch, func(s stop) bool { return s.order.PickedUp })
	for i := range batch {
		batch[i].order.SameStop = !batch[i].order.PickedUp && (begun || i > 0)
	}
	return batch
}
