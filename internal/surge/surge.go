// Package surge measures where orders wait for more riders than there are:
// ARCHITECTURE section 11. Dispatch reads the latest result from memory, and looks
// further away in such a place.
package surge

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
)

const (
	defaultInterval = 2 * time.Second
	// maxAge is when a result says nothing any more, because measuring keeps failing.
	maxAge = 10 * time.Second

	// A place surges with at least minDemand waiting orders, and more than minRatio of
	// them for each free slot. Without the first rule a single order without a rider
	// would be a surge.
	minDemand = 5
	minRatio  = 1.5
)

// Reading is how things are in the 3x3 cells around a place.
type Reading struct {
	Demand  int     `json:"demand"` // orders that are READY and have no rider
	Supply  int     `json:"supply"` // orders that the online riders could still take
	Ratio   float64 `json:"ratio"`  // demand per slot, or the demand when there is no slot
	Surging bool    `json:"surging"`
}

type counts map[cell]Reading // only Demand and Supply, and only of the cell itself

type measurement struct {
	at    time.Time
	cells counts
}

// around adds up the cells around c.
func (m counts) around(c cell) (r Reading) {
	for _, next := range c.around() {
		r.Demand += m[next].Demand
		r.Supply += m[next].Supply
	}
	r.Ratio = float64(r.Demand) / float64(max(r.Supply, 1))
	r.Surging = r.Demand >= minDemand && float64(r.Demand) > minRatio*float64(r.Supply)
	return r
}

// Meter measures in the background. A nil Meter never sees a surge.
type Meter struct {
	pool   *pgxpool.Pool
	riders *riders.Store
	now    clock.Clock
	every  time.Duration
	last   atomic.Pointer[measurement]
}

// New returns a Meter that measures every so often, or every 2s when every is 0.
func New(pool *pgxpool.Pool, locations *riders.Store, now clock.Clock, every time.Duration) *Meter {
	return &Meter{pool: pool, riders: locations, now: now, every: cmp.Or(every, defaultInterval)}
}

// Run measures until ctx is cancelled.
func (m *Meter) Run(ctx context.Context) {
	tick := time.NewTicker(m.every)
	defer tick.Stop()
	for {
		if err := m.Measure(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "could not measure surge", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Measure counts once.
func (m *Meter) Measure(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, maxAge)
	defer cancel()
	at, cells := m.now(), counts{}
	q := dbgen.New(m.pool)
	waiting, err := q.CountWaitingOrders(ctx)
	if err != nil {
		return fmt.Errorf("count waiting orders: %w", err)
	}
	for _, w := range waiting {
		c := cellAt(geo.Point{Lat: w.PickupLat, Lng: w.PickupLng})
		r := cells[c]
		r.Demand += int(w.Orders)
		cells[c] = r
	}
	online, err := m.riders.Online(ctx)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(online))
	for id := range online {
		ids = append(ids, id)
	}
	free, err := q.CountFreeSlots(ctx, ids)
	if err != nil {
		return fmt.Errorf("count free slots: %w", err)
	}
	for _, f := range free {
		c := cellAt(online[f.ID])
		r := cells[c]
		r.Supply += int(f.Slots)
		cells[c] = r
	}
	m.last.Store(&measurement{at, cells})
	return nil
}

// current is the latest measurement, or nil when there is none that still counts.
func (m *Meter) current() *measurement {
	if m == nil {
		return nil
	}
	if last := m.last.Load(); last != nil && m.now().Sub(last.at) <= maxAge {
		return last
	}
	return nil
}

// At returns the latest reading around a place. ok is false when there is none.
func (m *Meter) At(p geo.Point) (r Reading, ok bool) {
	last := m.current()
	if last == nil {
		return r, false
	}
	return last.cells.around(cellAt(p)), true
}

type cellResponse struct {
	geo.Point // the centre
	Reading
}

type response struct {
	Enabled    bool           `json:"enabled"`
	MeasuredAt *time.Time     `json:"measured_at"`
	Cells      []cellResponse `json:"cells"`
}

// Handle answers GET /api/ops/surge with every cell that has an order or a rider,
// the worst first.
func (m *Meter) Handle(w http.ResponseWriter, r *http.Request) {
	out := response{Enabled: m != nil, Cells: []cellResponse{}}
	if last := m.current(); last != nil {
		out.MeasuredAt = &last.at
		for c, own := range last.cells {
			if own.Demand > 0 || own.Supply > 0 {
				out.Cells = append(out.Cells, cellResponse{c.centre(), last.cells.around(c)})
			}
		}
	}
	slices.SortFunc(out.Cells, func(a, b cellResponse) int {
		return cmp.Or(cmp.Compare(b.Ratio, a.Ratio), cmp.Compare(b.Demand, a.Demand), cmp.Compare(a.Lat, b.Lat), cmp.Compare(a.Lng, b.Lng))
	})
	respond.JSON(r.Context(), w, http.StatusOK, out)
}
