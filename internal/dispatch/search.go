package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
)

const (
	firstCount = 50 // riders to look at in the first round
	// After this many rounds without a free rider, look further away.
	roundsBeforeWidening = 2

	// Two orders make a pair when their customers are at most batchDrop metres apart.
	batchDrop = 1500
	// In a surge riders are scarce, so a longer trip is better than none.
	surgeBatchDrop = 3000
	// The rider who already has the first one may be this much further from the
	// restaurant than the nearest rider, and no more.
	batchDetour = 500
)

// errBlind means that Redis did not say where the riders are. That is not the
// same as there being none.
var errBlind = errors.New("can't see the riders")

// candidate is a rider who had room a moment ago.
type candidate struct {
	riders.Nearby
	refused  bool // declined this order, or let it time out
	stranger bool // from another test run than the restaurant
	// batchedWith is the order that they can deliver on the same trip.
	batchedWith *uuid.UUID
	// What the surge meter said when they were found.
	surge      bool
	surgeRatio *float64 // nil when it said nothing
}

// rank puts the riders of other test runs last. Within a run, those who refused
// this order come last, and riders who never pinged after those who did.
func (c candidate) rank() int {
	rank := 0
	if c.stranger {
		rank += 4
	}
	if c.refused {
		rank += 2
	}
	if c.Seeded {
		rank++
	}
	return rank
}

// candidates returns riders who are online and have room, best first: by rank,
// and by distance within a rank, but for those who can deliver two orders on one
// trip. It is empty when nobody can take the order now.
func (d *Dispatcher) candidates(ctx context.Context, orderID uuid.UUID, pickup geo.Point) ([]candidate, error) {
	reading, measured := d.cfg.Surge.At(pickup)
	radii, drop := []float64{d.cfg.Radius, d.cfg.MaxRadius}, float64(batchDrop)
	if reading.Surging {
		radii, drop = append(radii, d.cfg.SurgeRadius), surgeBatchDrop
	}
	found, err := d.nearest(ctx, orderID, pickup, radii)
	if err == nil && len(found) > 0 && d.cfg.Batching {
		found, err = d.preferPairs(ctx, orderID, pickup, drop, radii[len(radii)-1], found)
	}
	if err != nil {
		return nil, err
	}
	if measured {
		for i := range found {
			found[i].surge, found[i].surgeRatio = reading.Surging, &reading.Ratio
		}
	}
	return found, nil
}

// preferPairs moves the riders who can deliver this order together with one that
// they have accepted already to the front of their rank. Its customer lives at most
// drop metres from ours, and they are at most radius metres from the restaurant, like
// everybody the search finds. That decides only who is asked first: a slot is reserved
// for them like for everybody else.
func (d *Dispatcher) preferPairs(ctx context.Context, orderID uuid.UUID, pickup geo.Point, drop, radius float64, found []candidate) ([]candidate, error) {
	rows, err := dbgen.New(d.pool).ListMates(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("find orders to batch with: %w", err)
	}
	type mate struct {
		order uuid.UUID
		apart float64
	}
	mates := map[uuid.UUID]mate{} // by rider, with the closest dropoff
	for _, row := range rows {
		apart := geo.Point{Lat: row.OwnDropLat, Lng: row.OwnDropLng}.DistanceTo(geo.Point{Lat: row.DropLat, Lng: row.DropLng})
		if best, ok := mates[row.RiderID]; apart <= drop && (!ok || apart < best.apart) {
			mates[row.RiderID] = mate{row.ID, apart}
		}
	}
	if len(mates) == 0 {
		return found, nil
	}

	// The search stops as soon as it has seen a good rider, so it may have missed one
	// of these behind a crowd.
	missed := maps.Clone(mates)
	for _, c := range found {
		delete(missed, c.ID)
	}
	online, err := d.riders.Locate(ctx, pickup, slices.Collect(maps.Keys(missed))...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBlind, err)
	}
	more, err := d.withRoom(ctx, orderID, online)
	if err != nil {
		return nil, err
	}
	for _, c := range more {
		if c.rank() == found[0].rank() && c.Distance <= min(found[0].Distance+batchDetour, radius) {
			found = append(found, c)
		}
	}

	nearest := map[int]float64{} // by rank
	for _, c := range found {
		if d, ok := nearest[c.rank()]; !ok || c.Distance < d {
			nearest[c.rank()] = c.Distance
		}
	}
	for i, c := range found {
		if m, ok := mates[c.ID]; ok && c.Distance <= nearest[c.rank()]+batchDetour {
			found[i].batchedWith = &m.order
		}
	}
	slices.SortStableFunc(found, func(a, b candidate) int {
		alone := func(c candidate) int {
			if c.batchedWith == nil {
				return 1
			}
			return 0
		}
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(alone(a), alone(b)), cmp.Compare(a.Distance, b.Distance))
	})
	return found, nil
}

// nearest is the search without batching.
//
// The nearest 50 are not always enough. They can all be full, or all be seeded
// while a rider who really pinged is just behind them. So it doubles the count
// until it sees a rider of the best rank or has seen the whole circle. It goes on to
// the next larger circle of radii only when this one has nobody but riders who
// refused the order or belong to another test run.
func (d *Dispatcher) nearest(ctx context.Context, orderID uuid.UUID, pickup geo.Point, radii []float64) ([]candidate, error) {
	count := firstCount
	for round := 1; ; round++ {
		nearby, all, err := d.riders.Nearest(ctx, pickup, radii[0], count)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errBlind, err)
		}
		found, err := d.withRoom(ctx, orderID, nearby)
		if err != nil {
			return nil, err
		}
		fresh := len(found) > 0 && !found[0].refused && !found[0].stranger // sorted, so the first tells
		widest := len(radii) == 1
		switch {
		case len(found) > 0 && found[0].rank() == 0:
			return found, nil
		case all && (fresh || widest):
			return found, nil
		case !fresh && !widest && (all || round >= roundsBeforeWidening):
			radii = radii[1:]
		}
		if !all {
			count *= 2
		}
	}
}

// withRoom keeps the riders who can take this order now, and sorts them.
func (d *Dispatcher) withRoom(ctx context.Context, orderID uuid.UUID, nearby []riders.Nearby) ([]candidate, error) {
	if len(nearby) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(nearby))
	for i, r := range nearby {
		ids[i] = r.ID
	}
	rows, err := dbgen.New(d.pool).FreeRiders(ctx, dbgen.FreeRidersParams{
		OrderID: orderID, RiderIds: ids, ReofferSeconds: d.cfg.ReofferAfter.Seconds(),
	})
	if err != nil {
		return nil, fmt.Errorf("find free riders: %w", err)
	}
	free := make(map[uuid.UUID]dbgen.FreeRidersRow, len(rows))
	for _, row := range rows {
		free[row.ID] = row
	}
	var out []candidate
	for _, r := range nearby {
		if row, ok := free[r.ID]; ok {
			out = append(out, candidate{Nearby: r, refused: row.Refused, stranger: row.Stranger})
		}
	}
	slices.SortStableFunc(out, func(a, b candidate) int { return cmp.Compare(a.rank(), b.rank()) })
	return out, nil
}
