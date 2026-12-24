package dispatch

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// The three steps after a lease. Each owns one transaction, which locks the
// order first and touches at most one rider.

// needsRider reports whether dispatch still has work to do for a locked order.
func needsRider(o dbgen.Order) bool {
	return o.Status == string(orders.Ready) && o.RiderID == nil
}

// settle finds out what a leased order needs. If the order is finished with
// dispatch, its job goes. If an offer is still open, the job sleeps until that
// runs out. If an offer has run out, it is closed and the rider gets the slot
// back. Only an order that now has no live offer needs a rider.
func (d *Dispatcher) settle(ctx context.Context, id uuid.UUID) (order dbgen.Order, open bool, err error) {
	var expired *dbgen.Offer
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if order, err = orders.Lock(ctx, tx, id); err != nil {
			return err
		}
		if !needsRider(order) {
			return q.DeleteJob(ctx, id)
		}
		offer, err := q.ExpireOffer(ctx, id)
		switch {
		case err == nil:
			expired, open = &offer, true
			if err := q.ReleaseRiderSlot(ctx, offer.RiderID); err != nil {
				return err
			}
			return orders.AddOfferEvent(ctx, tx, orders.EventOfferExpired, offer, orders.Actor{Role: orders.Dispatcher})
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		waiting, err := q.WaitForOffer(ctx, id)
		open = waiting == 0
		return err
	})
	if err != nil {
		return dbgen.Order{}, false, fmt.Errorf("settle: %w", err)
	}
	if expired != nil {
		d.riders.OrderChanged(ctx, id)
		orders.LogOffer(ctx, d.log, order, *expired)
	}
	return order, open, nil
}

var errFull = errors.New("the rider is full")

// offer reserves one of the rider's slots and offers them the order. full means
// that another order took the last slot first, so the next rider should be tried.
// It is not an error when the order no longer needs an offer.
func (d *Dispatcher) offer(ctx context.Context, id uuid.UUID, to candidate) (full bool, err error) {
	var order dbgen.Order
	var made *dbgen.Offer
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if order, err = orders.Lock(ctx, tx, id); err != nil {
			return err
		}
		if !needsRider(order) { // cancelled or taken since the last step
			return q.DeleteJob(ctx, id)
		}
		reserved, err := q.ReserveSlot(ctx, to.ID)
		if err != nil {
			return err
		}
		if reserved == 0 {
			return errFull
		}
		offer, err := q.CreateOffer(ctx, dbgen.CreateOfferParams{
			OrderID: id, RiderID: to.ID, DistanceM: to.Distance, BatchedWith: to.batchedWith,
			SurgeRatio: to.surgeRatio, Surge: to.surge, TtlSeconds: d.cfg.OfferTTL.Seconds(),
		})
		if err != nil {
			return err
		}
		scheduled, err := q.ScheduleJob(ctx, dbgen.ScheduleJobParams{OrderID: id, RunAt: offer.ExpiresAt})
		if err != nil {
			return err
		}
		if scheduled != 1 {
			return errors.New("the order has no job, so nothing would expire its offer")
		}
		made = &offer
		return nil
	})
	switch {
	case errors.Is(err, errFull):
		return true, nil
	case pg.IsUniqueViolation(err, "one_live_offer"):
		return false, nil // another worker had the order as well, and was first
	case err != nil:
		return false, fmt.Errorf("offer to rider %s: %w", to.ID, err)
	}
	if made != nil {
		orders.LogOffer(ctx, d.log, order, *made)
	}
	return false, nil
}

// retry lets an order without a rider wait until the next second. nobodyFree is
// false when we could not look. It locks the order, and leaves it alone if a
// faster worker has made an offer in the meantime.
func (d *Dispatcher) retry(ctx context.Context, id uuid.UUID, nobodyFree bool) error {
	announced := false
	var order dbgen.Order
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		var err error
		if order, err = orders.Lock(ctx, tx, id); err != nil {
			return err
		}
		if !needsRider(order) {
			return q.DeleteJob(ctx, id)
		}
		if live, err := q.HasLiveOffer(ctx, id); err != nil || live {
			return err
		}
		if nobodyFree {
			added, err := q.AddNoRiderEvent(ctx, id)
			if err != nil {
				return err
			}
			announced = added > 0
		}
		return q.RetryJob(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("retry: %w", err)
	}
	if announced {
		d.log.InfoContext(ctx, "no rider available, the order waits", "order_id", id)
	}
	return nil
}
