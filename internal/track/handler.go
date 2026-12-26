package track

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

const (
	heartbeat = 15 * time.Second
	// The server's time limits don't fit a stream, so every write has its own. A
	// client who stops reading would otherwise keep a goroutine for ever, and hold
	// up a shutdown.
	writeTimeout    = 10 * time.Second
	shutdownTimeout = time.Second
	// fullRetry is what we tell who finds no room, in seconds. Nobody knows when a
	// stream will close.
	fullRetry = "10"
)

var (
	errClosing = respond.NewError(http.StatusServiceUnavailable, "SHUTTING_DOWN",
		"The server is restarting, connect again in a few seconds")
	// errFull is about everybody's streams together. For those of one account there is
	// a 429, from package ratelimit.
	errFull = respond.NewError(http.StatusServiceUnavailable, "TOO_MANY_STREAMS_OPEN",
		"The server has no room for another live stream. Try again in "+fullRetry+" seconds")
)

// Track handles GET /api/orders/{id}/track. Everything that can be refused is
// refused before the stream starts, as an ordinary error.
func (h *Hub) Track(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := h.authorize(r)
	if err != nil {
		respond.Error(ctx, w, err)
		return
	}
	c, leave, err := h.join(id)
	if err != nil {
		if errors.Is(err, errFull) {
			w.Header().Set("Retry-After", fullRetry)
			slog.WarnContext(ctx, "a live stream was refused, MAX_STREAMS are open", "limit", h.most)
		}
		respond.Error(ctx, w, err)
		return
	}
	defer leave()
	// Both limits of the server count from the start of the request. When the one
	// for reading passes, it cancels the request as well.
	stream := http.NewResponseController(w)
	if err := errors.Join(stream.SetReadDeadline(time.Time{}), stream.SetWriteDeadline(time.Time{})); err != nil {
		respond.Error(ctx, w, fmt.Errorf("start a stream: %w", err))
		return
	}
	defer context.AfterFunc(h.closing, func() { _ = stream.SetWriteDeadline(time.Now().Add(shutdownTimeout)) })()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // or nginx keeps the events to itself
	w.WriteHeader(http.StatusOK)
	send := func(events ...[]byte) error {
		_ = stream.SetWriteDeadline(time.Now().Add(writeTimeout))
		if h.closing.Err() != nil { // looked at after setting the limit, so that the shorter one wins
			_ = stream.SetWriteDeadline(time.Now().Add(shutdownTimeout))
		}
		for _, event := range events {
			if _, err := w.Write(event); err != nil {
				return err
			}
		}
		return stream.Flush()
	}

	err = send() // the headers, so that the client knows it is connected
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for err == nil {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			err = send([]byte(": ping\n\n"))
		case <-c.ready:
			events, finished := c.take()
			if err = send(events...); finished {
				return
			}
		}
	}
	slog.DebugContext(ctx, "a stream was cut", "order_id", id, "error", err)
}

// authorize returns the order that the caller wants to follow, if they may.
func (h *Hub) authorize(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, orders.ErrNotFound // it can't exist
	}
	order, err := dbgen.New(h.pool).GetOrder(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, orders.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("load order: %w", err)
	}
	if p, _ := auth.PrincipalFrom(r.Context()); !orders.MayView(order, p) {
		return uuid.Nil, auth.ErrNotYours
	}
	return id, nil
}
