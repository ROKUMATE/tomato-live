package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
)

// errBlind means that Redis did not say where the riders are. That is not the
// same as there being none.
var errBlind = errors.New("can't see the riders")

// candidate is a rider who had room a moment ago.
type candidate struct {
	riders.Nearby
	refused bool // declined this order, or let it time out
}

// rank puts riders who refused this order last, and riders who never pinged
// after those who did.
func (c candidate) rank() int {
	rank := 0
	if c.refused {
		rank += 2
	}
	if c.Seeded {
		rank++
	}
	return rank
}

// candidates returns riders who are online and have room, best first: by rank,
// and by distance within a rank. It is empty when nobody can take the order now.
//
// The nearest 50 are not always enough. They can all be full, or all be seeded
// while a rider who really pinged is just behind them. So it doubles the count
// until it sees a rider of the best rank or has seen the whole circle, and uses
// the larger circle only when nobody in the first can take the order.
func (d *Dispatcher) candidates(ctx context.Context, orderID uuid.UUID, pickup geo.Point) ([]candidate, error) {
	radius, count := d.cfg.Radius, firstCount
	for round := 1; ; round++ {
		nearby, all, err := d.riders.Nearest(ctx, pickup, radius, count)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errBlind, err)
		}
		found, err := d.withRoom(ctx, orderID, nearby)
		if err != nil {
			return nil, err
		}
		fresh := len(found) > 0 && !found[0].refused // sorted, so the first tells
		widest := radius >= d.cfg.MaxRadius
		switch {
		case len(found) > 0 && found[0].rank() == 0:
			return found, nil
		case all && (fresh || widest):
			return found, nil
		case !fresh && !widest && (all || round >= roundsBeforeWidening):
			radius = d.cfg.MaxRadius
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
	refused := make(map[uuid.UUID]bool, len(rows))
	for _, row := range rows {
		refused[row.ID] = row.Refused
	}
	var out []candidate
	for _, r := range nearby {
		if refusedBefore, free := refused[r.ID]; free {
			out = append(out, candidate{Nearby: r, refused: refusedBefore})
		}
	}
	slices.SortStableFunc(out, func(a, b candidate) int { return cmp.Compare(a.rank(), b.rank()) })
	return out, nil
}
