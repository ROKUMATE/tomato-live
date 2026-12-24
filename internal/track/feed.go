package track

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
	"github.com/ROKUMATE/tomato-live/internal/riders"
)

const (
	reread     = 5 * time.Second // Redis can lose a message
	retryAfter = time.Second     // when the order can't be read
)

// The names of the events.
const (
	eventSnapshot = "snapshot"
	eventStatus   = "status"
	eventRider    = "rider_assigned"
	eventLocation = "location"
	eventETA      = "eta"
)

// payload is the data of every event: always the whole state.
type payload struct {
	Type    string        `json:"type"`
	OrderID uuid.UUID     `json:"order_id"`
	Status  orders.Status `json:"status"`
	orders.Live
}

// feed is one order with everybody who follows it.
type feed struct {
	hub          *Hub
	id           uuid.UUID
	orderChannel string
	stop         context.CancelFunc
	signal       chan struct{} // something below is new

	// Guarded by hub.mu.
	clients      map[*client]bool // true once they got their snapshot
	riderChannel string           // "" until there is a rider
	changed      bool             // the order has to be read again
	moved        *riders.Position // a ping that nobody has looked at yet

	// Owned by run.
	loaded bool
	order  dbgen.Order
	facts  facts
	at     *riders.Position // the last one we know, also when Redis is down
	shown  orders.Live      // what the clients saw last
}

func (f *feed) wake() {
	select {
	case f.signal <- struct{}{}:
	default:
	}
}

func (f *feed) run(ctx context.Context) {
	tick := time.NewTicker(reread)
	defer tick.Stop()
	for {
		due := false
		select {
		case <-ctx.Done():
			return
		case <-f.signal:
		case <-tick.C:
			due = true
		}
		f.hub.mu.Lock()
		changed, moved := f.changed || due, f.moved
		f.changed, f.moved = false, nil
		f.hub.mu.Unlock()

		if changed {
			tick.Reset(reread)
		}
		if err := f.step(ctx, moved, changed); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "could not follow an order, trying again", "order_id", f.id, "error", err)
			tick.Reset(retryAfter)
		}
	}
}

// step does what one signal asks for. A panic stays inside, or one bad order would
// take the whole API down.
func (f *feed) step(ctx context.Context, moved *riders.Position, changed bool) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	f.see(moved)
	if changed {
		return f.read(ctx)
	}
	f.update()
	return nil
}

// see takes a position that is newer than the one we know. The same ping comes
// twice, from the channel and from the hash, and rounded differently.
func (f *feed) see(at *riders.Position) {
	if at != nil && (f.at == nil || at.SeenAt.After(f.at.SeenAt)) {
		f.at = at
	}
}

// read loads the order, tells the clients what happened since the last time, and
// gives the new ones their snapshot.
func (f *feed) read(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, reread)
	defer cancel()
	order, err := dbgen.New(f.hub.pool).GetOrder(ctx, f.id)
	if err != nil {
		return fmt.Errorf("load order: %w", err)
	}
	known := facts{prep: f.facts.prep}
	if !f.loaded {
		if known.prep, err = f.hub.prep(ctx, order); err != nil {
			return err
		}
	}
	if onTheWay(order) {
		if known.ahead, err = f.hub.ahead(ctx, order); err != nil {
			return err
		}
		// First follow, then look: a ping in between is not lost.
		f.hub.follow(f, *order.RiderID)
		f.see(f.hub.position(ctx, *order.RiderID))
	}
	before, first := f.order, !f.loaded
	f.order, f.facts, f.loaded = order, known, true
	if !first {
		f.announce(before)
	}
	f.update()
	f.welcome()
	return nil
}

// announce sends every step the order made since before. One read can find
// several: a payment, the restaurant's ACCEPTED and its READY may be milliseconds
// apart. Each is sent, in order, as the order was then.
func (f *feed) announce(before dbgen.Order) {
	assigned := before.RiderID != nil
	then := f.order
	assign := func(status orders.Status) {
		if assigned || f.order.RiderID == nil {
			return
		}
		assigned = true
		then.Status, then.RiderID = string(status), f.order.RiderID
		f.send(eventRider, then)
	}
	last := orders.Status(before.Status)
	for _, step := range orders.StepsSince(last, f.order) {
		if step == orders.PickedUp || step == orders.Cancelled {
			assign(last) // it happened while the order was READY
		}
		then.Status, then.RiderID = string(step), nil
		if assigned {
			then.RiderID = f.order.RiderID
		}
		f.send(eventStatus, then)
		last = step
	}
	assign(last)
}

// update sends the position and the ETA if they are new, and closes the streams
// of an order that is finished.
func (f *feed) update() {
	if !f.loaded {
		return
	}
	if orders.Status(f.order.Status).Finished() {
		f.each(true, (*client).finish)
		return
	}
	now := f.view(f.order)
	if now.Rider != nil && now.Rider.Lat != nil && !samePlace(now.Rider, f.shown.Rider) {
		f.send(eventLocation, f.order)
	}
	if *now.ETASeconds != deref(f.shown.ETASeconds) || !now.ETAAt.Equal(deref(f.shown.ETAAt)) {
		f.send(eventETA, f.order)
	}
	f.shown = now
}

func samePlace(a, b *orders.RiderPosition) bool {
	return b != nil && b.Lat != nil && *a.Lat == *b.Lat && *a.Lng == *b.Lng &&
		a.UpdatedAt.Equal(*b.UpdatedAt) && a.Stale == b.Stale
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// welcome gives the snapshot to the clients who don't have one yet.
func (f *feed) welcome() {
	event := f.encode(eventSnapshot, f.order)
	finished := orders.Status(f.order.Status).Finished()
	f.each(false, func(c *client) {
		c.push(eventSnapshot, event)
		f.clients[c] = true
		if finished {
			c.finish()
		}
	})
}

// send gives an event to every client who has had their snapshot.
func (f *feed) send(kind string, order dbgen.Order) {
	event := f.encode(kind, order)
	f.each(true, func(c *client) { c.push(kind, event) })
}

// each calls do for the clients with, or without, a snapshot.
func (f *feed) each(welcomed bool, do func(*client)) {
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	for c, has := range f.clients {
		if has == welcomed {
			do(c)
		}
	}
}

func (f *feed) view(order dbgen.Order) orders.Live {
	return view(order, f.facts, f.at, f.hub.now())
}

// encode writes an event once for all clients.
func (f *feed) encode(kind string, order dbgen.Order) []byte {
	data, err := json.Marshal(payload{Type: kind, OrderID: f.id, Status: orders.Status(order.Status), Live: f.view(order)})
	if err != nil {
		// No value of ours can cause this. step recovers.
		panic(fmt.Errorf("encode %s event: %w", kind, err))
	}
	return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", kind, data)
}
