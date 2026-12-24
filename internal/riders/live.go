package riders

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/track/eta"
)

// This file is the store as live tracking sees it: ARCHITECTURE section 8.

// Position is where a rider was last seen.
type Position struct {
	At     geo.Point
	SeenAt time.Time
	Speed  float64 // smoothed, in metres per second
	Seeded bool    // made up by Seed: the rider never pinged
}

// OrderChannel is where OrderChanged publishes.
func (s *Store) OrderChannel(id uuid.UUID) string { return s.prefix + "order:" + id.String() }

// LocationChannel is where ping.lua publishes. DecodePosition reads its messages.
func (s *Store) LocationChannel(rider uuid.UUID) string { return s.riderKey(rider) + ":loc" }

// PubSub returns a connection without subscriptions. The caller closes it.
func (s *Store) PubSub(ctx context.Context) *goredis.PubSub { return s.rdb.Subscribe(ctx) }

// OrderChanged tells everybody who follows an order that it changed. Call it after
// the commit. The message says nothing else: who gets it reads the order from
// Postgres, so a late message can't show an old status.
//
// The change is made already, so a failure is only logged. Followers also look for
// themselves every few seconds. A caller who hung up doesn't stop it.
func (s *Store) OrderChanged(ctx context.Context, id uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	if err := s.rdb.Publish(ctx, s.OrderChannel(id), "changed").Err(); err != nil {
		slog.WarnContext(ctx, "could not publish that an order changed", "order_id", id, "error", err)
	}
}

// Position returns where a rider was last seen, or nil when nobody knows. A rider
// who was only seeded has no rider:{id} hash, but is in the geo index until the
// sweeper takes them for offline.
func (s *Store) Position(ctx context.Context, id uuid.UUID) (*Position, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var last *goredis.SliceCmd
	var place *goredis.GeoPosCmd
	var seen *goredis.FloatSliceCmd
	_, err := s.rdb.Pipelined(ctx, func(p goredis.Pipeliner) error {
		last = p.HMGet(ctx, s.riderKey(id), "lat", "lng", "ts", "v")
		place = p.GeoPos(ctx, s.geoKey(), id.String())
		seen = p.ZMScore(ctx, s.seenKey(), id.String())
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load position: %w", err)
	}
	if fields := last.Val(); len(fields) == 4 && fields[0] != nil {
		var numbers [4]float64
		for i, field := range fields {
			text, _ := field.(string)
			if numbers[i], err = strconv.ParseFloat(text, 64); err != nil {
				return nil, fmt.Errorf("position of rider %s: %w", id, err)
			}
		}
		return newPosition(numbers[0], numbers[1], numbers[2], numbers[3]), nil
	}
	if at := place.Val(); len(at) == 1 && at[0] != nil {
		p := newPosition(at[0].Latitude, at[0].Longitude, seen.Val()[0], eta.DefaultSpeed)
		p.Seeded = true
		return p, nil
	}
	return nil, nil
}

// DecodePosition reads a message from a LocationChannel.
func DecodePosition(message string) (*Position, error) {
	var m struct{ Lat, Lng, TS, V float64 }
	if err := json.Unmarshal([]byte(message), &m); err != nil {
		return nil, fmt.Errorf("decode position: %w", err)
	}
	return newPosition(m.Lat, m.Lng, m.TS, m.V), nil
}

func newPosition(lat, lng, unixMilli, speed float64) *Position {
	return &Position{At: geo.Point{Lat: lat, Lng: lng}, SeenAt: time.UnixMilli(int64(unixMilli)).UTC(), Speed: speed}
}
