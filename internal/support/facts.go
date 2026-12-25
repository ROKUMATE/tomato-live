package support

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// facts is what we know of one order at one moment. The exported fields are the
// "facts" of the response. Only our code writes them, never the model.
type facts struct {
	OrderID    *uuid.UUID `json:"order_id"`
	Status     *string    `json:"status"`
	ETASeconds *int       `json:"eta_seconds"`
	PromisedAt *time.Time `json:"promised_at"`
	Late       bool       `json:"late"`
	// DelayReason is null when there is no order, and when it was cancelled before it
	// could be late.
	DelayReason *Reason `json:"delay_reason"`
	// DelayReasons is what every reason cost, also those that a promise made up for.
	DelayReasons []reasonCost `json:"delay_reasons"`

	order  dbgen.Order
	events []dbgen.OrderEvent
	live   orders.Live
	report Report
	at     time.Time
}

// reasonCost is a Cause as a customer sees it. The evidence is for ops: it tells how
// riders answered.
type reasonCost struct {
	Reason  Reason `json:"reason"`
	Minutes int    `json:"minutes"`
}

// load reads an order for a caller. Whoever may not see it gets the same 404 as for
// an order that doesn't exist. Every tool comes through here too, so no order
// reaches the model that its caller may not see.
func (s *Service) load(ctx context.Context, p auth.Principal, id uuid.UUID) (facts, error) {
	all, err := s.classify(ctx, func(q *dbgen.Queries) ([]dbgen.Order, error) {
		order, err := q.GetOrder(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !orders.MayView(order, p) {
			return nil, orders.ErrNotFound
		}
		return []dbgen.Order{order}, err
	})
	if err != nil {
		return facts{}, err
	}
	return all[0], nil
}

// classify reads orders with all that the delay rules need, and applies them. The
// reads are one snapshot of the database, or a status could contradict the offers.
func (s *Service) classify(ctx context.Context, read func(*dbgen.Queries) ([]dbgen.Order, error)) ([]facts, error) {
	var list []dbgen.Order
	events := map[uuid.UUID][]dbgen.OrderEvent{}
	offers := map[uuid.UUID][]dbgen.Offer{}
	prep := map[uuid.UUID]time.Duration{}
	snapshot := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		var err error
		if list, err = read(q); err != nil || len(list) == 0 {
			return err
		}
		ids, kitchens := make([]uuid.UUID, len(list)), make([]uuid.UUID, len(list))
		for i, o := range list {
			ids[i], kitchens[i] = o.ID, o.RestaurantID
		}
		eventRows, err := q.ListEventsOfOrders(ctx, ids)
		if err != nil {
			return err
		}
		for _, e := range eventRows {
			events[e.OrderID] = append(events[e.OrderID], e)
		}
		offerRows, err := q.ListOffersOfOrders(ctx, ids)
		if err != nil {
			return err
		}
		for _, f := range offerRows {
			offers[f.OrderID] = append(offers[f.OrderID], f)
		}
		prepRows, err := q.ListPrepMinutes(ctx, kitchens)
		for _, r := range prepRows {
			prep[r.ID] = time.Duration(r.PrepMinutes) * time.Minute
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("load the history of orders: %w", err)
	}
	live, err := s.cfg.Live(ctx, list)
	if err != nil {
		return nil, err
	}

	now := s.now()
	out := make([]facts, len(list))
	for i, o := range list {
		f := facts{
			OrderID: &o.ID, Status: &o.Status, ETASeconds: live[o.ID].ETASeconds, PromisedAt: o.PromisedAt,
			order: o, events: events[o.ID], live: live[o.ID], at: now,
		}
		f.report = Classify(Case{
			Order: o, Events: f.events, Offers: offers[o.ID], Prep: prep[o.RestaurantID],
			Live: f.live, OfflineAfter: s.cfg.OfflineAfter,
		}, now)
		f.Late = f.report.Late
		if f.report.Main != "" {
			f.DelayReason = &f.report.Main
		}
		f.DelayReasons = make([]reasonCost, len(f.report.Causes))
		for j, c := range f.report.Causes {
			f.DelayReasons[j] = reasonCost{c.Reason, c.Minutes}
		}
		out[i] = f
	}
	return out, nil
}

// newest returns the caller's most recent order. ok is false when they have none.
// Admins have no orders of their own.
func (s *Service) newest(ctx context.Context, p auth.Principal) (id uuid.UUID, ok bool, err error) {
	want := dbgen.ListOrdersParams{MaxRows: 1}
	switch p.Role {
	case auth.Customer:
		want.CustomerID = &p.ID
	case auth.Restaurant:
		want.RestaurantID = &p.ID
	case auth.Rider:
		want.RiderID = &p.ID
	default:
		return uuid.Nil, false, nil
	}
	rows, err := dbgen.New(s.pool).ListOrders(ctx, want)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("load the newest order: %w", err)
	}
	if len(rows) == 0 {
		return uuid.Nil, false, nil
	}
	return rows[0].ID, true, nil
}
