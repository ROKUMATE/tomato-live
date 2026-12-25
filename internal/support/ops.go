package support

import (
	"bytes"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/page"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

const (
	delayWindow = 24 * time.Hour
	// maxCandidates bounds the work of one request. 50,000 orders a day would have to
	// go very wrong to reach it.
	maxCandidates = 5000
)

type delayedOrder struct {
	OrderID      uuid.UUID  `json:"order_id"`
	RestaurantID uuid.UUID  `json:"restaurant_id"`
	RiderID      *uuid.UUID `json:"rider_id"`
	Status       string     `json:"status"`
	PlacedAt     time.Time  `json:"placed_at"`
	PromisedAt   *time.Time `json:"promised_at"`
	ETAAt        *time.Time `json:"eta_at"`
	Late         bool       `json:"late"`
	RunningLate  bool       `json:"running_late"`
	MinutesLate  int        `json:"minutes_late"` // after the promise, so far or by the ETA
	DelayReason  Reason     `json:"delay_reason"`
	Reasons      []Cause    `json:"reasons"`
}

type delaysResponse struct {
	Orders     []delayedOrder `json:"orders"`
	Counts     map[Reason]int `json:"counts"` // by delay_reason, over all pages
	Since      time.Time      `json:"since"`
	Complete   bool           `json:"complete"` // false when there were too many orders to look at
	NextCursor *string        `json:"next_cursor"`
}

// handleDelays lists the orders of the last day that are late or running late. An
// order that is running late can only be found by its ETA, so every page looks at
// all candidates. The number of queries doesn't grow with them. With ?recent=true the
// leftovers of old test runs are not among them, or they would be most of the counts.
func (s *Service) handleDelays(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	want, err := page.Parse(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	recent, err := orders.RecentOnly(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	var leftoverSeconds *float64
	if recent {
		seconds := orders.LeftoverAfter.Seconds()
		leftoverSeconds = &seconds
	}
	out := delaysResponse{Since: s.now().Add(-delayWindow), Complete: true, Counts: map[Reason]int{
		PaymentPending: 0, RestaurantSlow: 0, NoRiderAvailable: 0, RidersNotResponding: 0, RiderOffline: 0, RiderSlow: 0,
	}}
	caller, _ := auth.PrincipalFrom(ctx)
	all, err := s.classify(ctx, func(q *dbgen.Queries) ([]dbgen.Order, error) {
		list, err := q.ListDelayCandidates(ctx, dbgen.ListDelayCandidatesParams{
			Since: out.Since, OnlyEval: caller.Role == auth.Viewer, MaxRows: maxCandidates + 1,
			LeftoverSeconds: leftoverSeconds,
		})
		if len(list) > maxCandidates {
			list, out.Complete = list[:maxCandidates], false
		}
		return list, err
	})
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	rows := []delayedOrder{}
	for _, f := range all {
		if !f.report.Late && !f.report.RunningLate {
			continue
		}
		out.Counts[f.report.Main]++
		if o := f.order; len(rows) <= want.Limit && isBefore(o, want) {
			rows = append(rows, delayedOrder{
				OrderID: o.ID, RestaurantID: o.RestaurantID, RiderID: o.RiderID, Status: o.Status,
				PlacedAt: o.PlacedAt, PromisedAt: o.PromisedAt, ETAAt: f.live.ETAAt,
				Late: f.report.Late, RunningLate: f.report.RunningLate, MinutesLate: wholeMinutes(f.report.Behind),
				DelayReason: f.report.Main, Reasons: f.report.Causes,
			})
		}
	}
	out.Orders, out.NextCursor = page.Cut(want, rows, func(o delayedOrder) (time.Time, uuid.UUID) { return o.PlacedAt, o.OrderID })
	respond.JSON(ctx, w, http.StatusOK, out)
}

// isBefore reports whether an order comes after the page that the cursor ended.
func isBefore(o dbgen.Order, want page.Request) bool {
	if want.Before == nil {
		return true
	}
	if o.PlacedAt.Equal(*want.Before) {
		return bytes.Compare(o.ID[:], want.BeforeID[:]) < 0
	}
	return o.PlacedAt.Before(*want.Before)
}
