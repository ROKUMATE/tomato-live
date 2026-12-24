// Package orders holds the order state machine, idempotent creation and the
// order endpoints.
package orders

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// Status is where an order is in its life.
type Status string

// The six statuses.
const (
	Placed    Status = "PLACED"
	Accepted  Status = "ACCEPTED"
	Ready     Status = "READY"
	PickedUp  Status = "PICKED_UP"
	Delivered Status = "DELIVERED"
	Cancelled Status = "CANCELLED"
)

// Valid reports whether s is one of the six statuses.
func (s Status) Valid() bool {
	switch s {
	case Placed, Accepted, Ready, PickedUp, Delivered, Cancelled:
		return true
	}
	return false
}

// The values of orders.payment_status.
const (
	PaymentPending = "PENDING"
	PaymentPaid    = "PAID"
	RefundDue      = "REFUND_DUE"
)

// The values of order_events.type.
const (
	EventStatus        = "status"
	EventPayment       = "payment"
	EventRiderAssigned = "rider_assigned"
	EventOfferDeclined = "offer_declined"
	EventOfferExpired  = "offer_expired"
	// EventNoRider is written by the query AddNoRiderEvent, once per waiting spell.
	EventNoRider = "no_rider_available"
)

// Roles for what no person does. No token carries them.
const (
	PaymentWebhook auth.Role = "payment"
	Dispatcher     auth.Role = "dispatch"
)

// Actor is who asks for a change.
type Actor struct {
	Role auth.Role
	ID   uuid.UUID // uuid.Nil for PaymentWebhook and Dispatcher
}

// Change is what a transition did.
type Change struct {
	Order   dbgen.Order
	Revoked *dbgen.Offer // the live offer that a cancellation closed, if any
}

type move struct{ from, to Status }

// allowed is the state machine: ARCHITECTURE section 5. What is not here is
// illegal for everyone.
var allowed = map[move][]auth.Role{
	{Placed, Accepted}:    {PaymentWebhook, auth.Restaurant},
	{Accepted, Accepted}:  {auth.Restaurant}, // a no-op, see Transition
	{Accepted, Ready}:     {auth.Restaurant},
	{Ready, PickedUp}:     {auth.Rider},
	{PickedUp, Delivered}: {auth.Rider},
	{Placed, Cancelled}:   {auth.Customer, auth.Restaurant, auth.Admin},
	{Accepted, Cancelled}: {auth.Customer, auth.Restaurant, auth.Admin},
	{Ready, Cancelled}:    {auth.Restaurant, auth.Admin},
}

// ErrNotFound is the 404 for an unknown order.
var ErrNotFound = respond.NewError(http.StatusNotFound, "ORDER_NOT_FOUND", "There is no order with this id")

// Lock loads an order and locks its row until tx ends. It must come before any
// other write that concerns the order: the lock order is order, offer, rider.
func Lock(ctx context.Context, tx pgx.Tx, id uuid.UUID) (dbgen.Order, error) {
	order, err := dbgen.New(tx).LockOrder(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbgen.Order{}, ErrNotFound
	}
	if err != nil {
		return dbgen.Order{}, fmt.Errorf("lock order: %w", err)
	}
	return order, nil
}

// Transition is the only way an order's status changes. In the caller's
// transaction it locks the order, checks that actor may make this move, writes
// the status, adds an event, and does what the move implies for the dispatch
// job, the live offer and the rider's load. It touches at most one rider row.
func Transition(ctx context.Context, tx pgx.Tx, id uuid.UUID, to Status, actor Actor) (Change, error) {
	order, err := Lock(ctx, tx, id)
	if err != nil {
		return Change{}, err
	}
	from := Status(order.Status)
	if err := check(order, to, actor); err != nil {
		return Change{}, err
	}
	if from == to {
		return Change{Order: order}, nil // the restaurant accepting what the payment already accepted
	}

	q := dbgen.New(tx)
	payment := order.PaymentStatus
	if to == Cancelled && payment == PaymentPaid {
		payment = RefundDue
	}
	var promise time.Duration
	if to == Accepted {
		if promise, err = promiseFor(ctx, q, order); err != nil {
			return Change{}, err
		}
	}
	order, err = q.SetOrderStatus(ctx, dbgen.SetOrderStatusParams{
		ID: id, Status: string(to), PaymentStatus: payment, PromiseSeconds: promise.Seconds(),
	})
	if err != nil {
		return Change{}, fmt.Errorf("set order status: %w", err)
	}
	if err := AddEvent(ctx, tx, id, EventStatus, from, to, actor, nil); err != nil {
		return Change{}, err
	}

	change := Change{Order: order}
	switch to {
	case Ready:
		err = q.CreateDispatchJob(ctx, id)
	case Cancelled:
		change.Revoked, err = revokeOffer(ctx, q, id)
	case Delivered:
		err = q.ReleaseRiderSlot(ctx, *order.RiderID) // only the assigned rider gets here
	}
	if err != nil {
		return Change{}, fmt.Errorf("after move to %s: %w", to, err)
	}
	return change, nil
}

// promiseSlack is what we add to the first ETA, before we call an order late.
const promiseSlack = 5 * time.Minute

// promiseFor returns how long after ACCEPTED we promise an order: its ETA at that
// moment, when the kitchen starts and there is no rider yet, and some slack.
func promiseFor(ctx context.Context, q *dbgen.Queries, o dbgen.Order) (time.Duration, error) {
	prep, err := q.GetPrepMinutes(ctx, o.RestaurantID)
	if err != nil {
		return 0, fmt.Errorf("load prep time: %w", err)
	}
	return promiseSlack + eta.Estimate(nil, nil, eta.Order{
		Pickup:   geo.Point{Lat: o.PickupLat, Lng: o.PickupLng},
		Drop:     geo.Point{Lat: o.DropLat, Lng: o.DropLng},
		PrepLeft: time.Duration(prep) * time.Minute,
	}), nil
}

// check decides whether actor may move order to a status. An owner asking for
// an impossible move gets 409, whatever their role; 403 is for a move that
// someone else could make.
func check(order dbgen.Order, to Status, actor Actor) error {
	if !owns(order, actor) {
		return auth.ErrNotYours
	}
	from := Status(order.Status)
	roles, legal := allowed[move{from, to}]
	if !legal {
		return respond.NewError(http.StatusConflict, "ILLEGAL_TRANSITION",
			fmt.Sprintf("Order is %s and cannot move to %s", from, to))
	}
	if !slices.Contains(roles, actor.Role) {
		return respond.NewError(http.StatusForbidden, "FORBIDDEN",
			fmt.Sprintf("Your role (%s) cannot move an order from %s to %s", actor.Role, from, to))
	}
	if to == Accepted && order.PaymentStatus != PaymentPaid {
		return respond.NewError(http.StatusConflict, "PAYMENT_REQUIRED", "The order has not been paid yet")
	}
	return nil
}

func owns(order dbgen.Order, actor Actor) bool {
	switch actor.Role {
	case auth.Customer:
		return order.CustomerID == actor.ID
	case auth.Restaurant:
		return order.RestaurantID == actor.ID
	case auth.Rider:
		return order.RiderID != nil && *order.RiderID == actor.ID
	case auth.Admin, PaymentWebhook:
		return true
	}
	return false
}

// revokeOffer closes the order's pending or accepted offer, if there is one, and
// gives the rider their slot back.
func revokeOffer(ctx context.Context, q *dbgen.Queries, orderID uuid.UUID) (*dbgen.Offer, error) {
	offer, err := q.RevokeLiveOffer(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &offer, q.ReleaseRiderSlot(ctx, offer.RiderID)
}

// AddEvent appends to the order's timeline. from and to are empty for an event
// that is not a status change. data is a JSON object, or nil.
func AddEvent(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, kind string, from, to Status, actor Actor, data []byte) error {
	event := dbgen.AddOrderEventParams{OrderID: orderID, Type: kind, ActorRole: new(string(actor.Role)), Data: data}
	if from != "" {
		event.FromStatus = new(string(from))
	}
	if to != "" {
		event.ToStatus = new(string(to))
	}
	if actor.ID != uuid.Nil {
		event.ActorID = &actor.ID
	}
	if data == nil {
		event.Data = []byte("{}")
	}
	if err := dbgen.New(tx).AddOrderEvent(ctx, event); err != nil {
		return fmt.Errorf("add order event: %w", err)
	}
	return nil
}
