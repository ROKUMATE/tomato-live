package track

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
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
	RiderName   *string `json:"rider_name"`
	StopsBefore *int    `json:"stops_before"`
	orders.Steps
}

// stage is how far a client is. A snapshot must not be older than the client, so
// one who joins during a read waits for the next.
type stage int

const (
	joined   stage = iota
	waiting        // the read that is going on began after they joined
	welcomed       // they got their snapshot, and get every event
)

// feed is one order with everybody who follows it.
type feed struct {
	hub          *Hub
	id           uuid.UUID
	orderChannel string
	stop         context.CancelFunc
	signal       chan struct{} // something below is new

	// Guarded by hub.mu.
	clients      map[*client]stage
	riderChannel string           // "" until there is a rider
	changed      bool             // the order has to be read again
	moved        *riders.Position // a ping that nobody has looked at yet

	// Owned by run.
	loaded bool
	order  dbgen.Order
	name   string // of the order's rider, who never changes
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
		if changed {
			for c, at := range f.clients {
				if at == joined {
					f.clients[c] = waiting
				}
			}
		}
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

// see takes a position, unless it is older than the one we know, or the same one.
func (f *feed) see(at *riders.Position) {
	if at == nil || f.at != nil && (at.SeenAt.Before(f.at.SeenAt) || samePing(at, f.at)) {
		return
	}
	f.at = at
}

// samePing recognises a ping that comes twice, from the channel and from the hash.
// They are rounded differently. The time alone is not enough: two pings may share
// a millisecond.
func samePing(a, b *riders.Position) bool {
	const same = 1e-9 // degrees, a tenth of a millimetre
	return a.SeenAt.Equal(b.SeenAt) && math.Abs(a.At.Lat-b.At.Lat) < same && math.Abs(a.At.Lng-b.At.Lng) < same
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
		prep, err := f.hub.prep(ctx, order)
		if err != nil {
			return err
		}
		known.prep = prep[order.RestaurantID]
	}
	if onTheWay(order) {
		routes, err := f.hub.routes(ctx, order)
		if err != nil {
			return err
		}
		known.route = routes[*order.RiderID]
		// First follow, then look: a ping in between is not lost.
		f.hub.follow(f, *order.RiderID)
		at, _ := f.hub.positions(ctx, *order.RiderID)
		f.see(at[*order.RiderID])
	}
	if f.name == "" && order.RiderID != nil {
		names, err := dbgen.New(f.hub.pool).ListUserNames(ctx, []uuid.UUID{*order.RiderID})
		if err != nil {
			return fmt.Errorf("load the rider's name: %w", err)
		}
		for _, r := range names {
			f.name = r.Name
		}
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
	assign := func(status orders.Status) {
		if assigned || f.order.RiderID == nil {
			return
		}
		assigned = true
		f.send(eventRider, orders.AsOf(f.order, status, true))
	}
	last := orders.Status(before.Status)
	for _, step := range orders.StepsSince(last, f.order) {
		if step == orders.PickedUp || step == orders.Cancelled {
			assign(last) // it happened while the order was READY
		}
		f.send(eventStatus, orders.AsOf(f.order, step, assigned))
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
		f.each(welcomed, (*client).finish)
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
	f.each(waiting, func(c *client) {
		c.push(eventSnapshot, event)
		f.clients[c] = welcomed
		if finished {
			c.finish()
		}
	})
}

// send gives an event to every client who has had their snapshot.
func (f *feed) send(kind string, order dbgen.Order) {
	event := f.encode(kind, order)
	f.each(welcomed, func(c *client) { c.push(kind, event) })
}

// each calls do for the clients at a stage.
func (f *feed) each(at stage, do func(*client)) {
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	for c, now := range f.clients {
		if now == at {
			do(c)
		}
	}
}

func (f *feed) view(order dbgen.Order) orders.Live {
	return view(order, f.facts, f.at, f.hub.now())
}

// encode writes an event once for all clients.
func (f *feed) encode(kind string, order dbgen.Order) []byte {
	out := payload{
		Type: kind, OrderID: f.id, Status: orders.Status(order.Status), Live: f.view(order), Steps: orders.StepsOf(order),
	}
	out.StopsBefore = out.Live.StopsBefore
	if order.RiderID != nil {
		out.RiderName = &f.name
	}
	data, err := json.Marshal(out)
	if err != nil {
		// No value of ours can cause this. step recovers.
		panic(fmt.Errorf("encode %s event: %w", kind, err))
	}
	return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", kind, data)
}
