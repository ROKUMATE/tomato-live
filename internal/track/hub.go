// Package track streams orders to the people who follow them, with the rider's
// position and the ETA: ARCHITECTURE section 8.
//
// There is one feed per followed order, however many clients follow it. A feed
// reads its order from Postgres when Redis says that it changed, and every few
// seconds in case Redis did not say so. The hub owns the one Redis connection that
// all feeds share.
package track

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/riders"
)

// subscribeTimeout bounds one call to Redis, and is how long we wait after one that
// failed. Its client subscribes again by itself when it reconnects.
const subscribeTimeout = time.Second

// Hub knows who follows what.
type Hub struct {
	pool  *pgxpool.Pool
	store *riders.Store
	now   clock.Clock
	most  int // streams that may be open at once

	// closing ends when the hub closes its streams.
	closing context.Context
	close   context.CancelFunc
	running sync.WaitGroup // feeds

	mu       sync.Mutex // held for moments only, never during I/O
	closed   bool
	streams  int                           // open ones, in all feeds
	feeds    map[uuid.UUID]*feed           // by order
	channels map[string]map[*feed]struct{} // who needs which Redis channel
	resync   chan struct{}                 // channels gained or lost a key
}

// NewHub returns a Hub that has at most maxStreams open at once. Until Run it gets
// nothing from Redis.
func NewHub(pool *pgxpool.Pool, store *riders.Store, now clock.Clock, maxStreams int) *Hub {
	closing, stop := context.WithCancel(context.Background())
	return &Hub{
		pool: pool, store: store, now: now, most: maxStreams, closing: closing, close: stop,
		feeds: map[uuid.UUID]*feed{}, channels: map[string]map[*feed]struct{}{}, resync: make(chan struct{}, 1),
	}
}

// Run passes on what Redis says until ctx is cancelled. Then it closes every
// stream, because http.Server.Shutdown would wait for them, and returns once the
// feeds have stopped.
func (h *Hub) Run(ctx context.Context) {
	ps := h.store.PubSub(ctx)
	var subscriber sync.WaitGroup
	subscriber.Go(func() { h.subscribe(ctx, ps) })
	messages := ps.ChannelWithSubscriptions(
		goredis.WithChannelPingTimeout(subscribeTimeout), goredis.WithChannelReconnectTimeout(subscribeTimeout))
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case m := <-messages:
			h.route(ctx, m)
		}
	}
	h.closeAll()
	subscriber.Wait()
	_ = ps.Close()
	h.running.Wait()
}

func (h *Hub) closeAll() {
	h.close()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, f := range h.feeds {
		for c := range f.clients {
			c.finish()
		}
	}
}

// subscribe keeps the Redis subscriptions equal to the keys of h.channels. It is
// the only one that subscribes, so that a Redis that hangs holds up nobody else.
func (h *Hub) subscribe(ctx context.Context, ps *goredis.PubSub) {
	have := map[string]bool{} // false when it failed
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.resync:
		}
		var add, remove []string
		h.mu.Lock()
		for name := range h.channels {
			if !have[name] {
				add = append(add, name)
				have[name] = true
			}
		}
		for name := range have {
			if _, ok := h.channels[name]; !ok {
				remove = append(remove, name)
				delete(have, name)
			}
		}
		h.mu.Unlock()
		// When a call fails, ps may connect again before it has noted the new channels,
		// and then nothing would ever subscribe to them.
		if !h.call(ctx, add, ps.Subscribe) {
			for _, name := range add {
				have[name] = false
			}
			time.AfterFunc(subscribeTimeout, h.wakeSubscriber)
		}
		h.call(ctx, remove, ps.Unsubscribe) // one that fails is made good by the new connection
	}
}

func (h *Hub) call(ctx context.Context, channels []string, do func(context.Context, ...string) error) (ok bool) {
	if len(channels) == 0 {
		return true // to go-redis, unsubscribing from nothing means from everything
	}
	ctx, cancel := context.WithTimeout(ctx, subscribeTimeout)
	defer cancel()
	err := do(ctx, channels...)
	if err != nil && h.closing.Err() == nil {
		slog.WarnContext(ctx, "live tracking can't reach Redis, orders are only read every few seconds", "error", err)
	}
	return err == nil
}

// route hands a message to the feeds that need it.
//
// A subscription that has just begun, also after an outage, counts as a change:
// nobody told us what happened before it.
func (h *Hub) route(ctx context.Context, message any) {
	var channel string
	var moved *riders.Position
	switch m := message.(type) {
	case *goredis.Subscription:
		if m.Kind != "subscribe" {
			return
		}
		channel = m.Channel
	case *goredis.Message:
		channel = m.Channel
	default:
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for f := range h.channels[channel] {
		if m, ok := message.(*goredis.Message); ok && channel != f.orderChannel {
			if moved == nil {
				var err error
				if moved, err = riders.DecodePosition(m.Payload); err != nil {
					slog.ErrorContext(ctx, "bad message from Redis", "channel", channel, "error", err)
					return
				}
			}
			f.moved = moved
		} else {
			f.changed = true
		}
		f.wake()
	}
}

// join adds a client to an order. leave must be called once the client is gone. It
// fails when the hub is closing or full.
func (h *Hub) join(order uuid.UUID) (c *client, leave func(), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, nil, errClosing
	}
	if h.streams >= h.most {
		return nil, nil, errFull
	}
	h.streams++
	f := h.feeds[order]
	if f == nil {
		ctx, stop := context.WithCancel(context.Background())
		f = &feed{
			hub: h, id: order, orderChannel: h.store.OrderChannel(order), stop: stop,
			signal: make(chan struct{}, 1), clients: map[*client]stage{},
		}
		h.feeds[order] = f
		h.need(f, f.orderChannel)
		h.running.Go(func() { f.run(ctx) })
	}
	c = newClient()
	f.clients[c] = joined
	f.changed = true // so that the snapshot is a fresh one
	f.wake()
	return c, func() { h.leave(f, c) }, nil
}

func (h *Hub) leave(f *feed, c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.streams--
	delete(f.clients, c)
	if len(f.clients) > 0 || h.feeds[f.id] != f {
		return
	}
	delete(h.feeds, f.id)
	f.stop()
	h.drop(f, f.orderChannel)
	if f.riderChannel != "" {
		h.drop(f, f.riderChannel)
	}
}

// follow makes f get the pings of a rider.
func (h *Hub) follow(f *feed, rider uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.feeds[f.id] != f || f.riderChannel != "" { // everybody left, or it does already
		return
	}
	f.riderChannel = h.store.LocationChannel(rider)
	h.need(f, f.riderChannel)
}

// need and drop count who uses a channel. h.mu must be held.
func (h *Hub) need(f *feed, channel string) {
	if h.channels[channel] == nil {
		h.channels[channel] = map[*feed]struct{}{}
		h.wakeSubscriber()
	}
	h.channels[channel][f] = struct{}{}
}

func (h *Hub) drop(f *feed, channel string) {
	delete(h.channels[channel], f)
	if len(h.channels[channel]) == 0 {
		delete(h.channels, channel)
		h.wakeSubscriber()
	}
}

func (h *Hub) wakeSubscriber() {
	select {
	case h.resync <- struct{}{}:
	default:
	}
}
