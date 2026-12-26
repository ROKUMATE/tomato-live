package riders

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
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

// positionBatch is how many riders one round trip to Redis asks for.
const positionBatch = 500

// Positions returns where riders were last seen, without those of whom nobody
// knows. A rider who was only seeded has no rider:{id} hash, but is in the geo index
// until the sweeper takes them for offline. When Redis fails, it returns what it
// has so far with the error.
func (s *Store) Positions(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]*Position, error) {
	out := make(map[uuid.UUID]*Position, len(ids))
	for batch := range slices.Chunk(ids, positionBatch) {
		if err := s.positions(ctx, batch, out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Store) positions(ctx context.Context, ids []uuid.UUID, out map[uuid.UUID]*Position) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	members := make([]string, len(ids))
	last := make([]*goredis.SliceCmd, len(ids))
	var places *goredis.GeoPosCmd
	var seen *goredis.FloatSliceCmd
	_, err := s.rdb.Pipelined(ctx, func(p goredis.Pipeliner) error {
		for i, id := range ids {
			members[i] = id.String()
			last[i] = p.HMGet(ctx, s.riderKey(id), "lat", "lng", "ts", "v")
		}
		places = p.GeoPos(ctx, s.geoKey(), members...)
		seen = p.ZMScore(ctx, s.seenKey(), members...)
		return nil
	})
	if err != nil {
		return fmt.Errorf("load positions: %w", err)
	}
	for i, id := range ids {
		if fields := last[i].Val(); len(fields) == 4 && fields[0] != nil {
			var numbers [4]float64
			for j, field := range fields {
				text, _ := field.(string)
				if numbers[j], err = strconv.ParseFloat(text, 64); err != nil {
					return fmt.Errorf("position of rider %s: %w", id, err)
				}
			}
			out[id] = newPosition(numbers[0], numbers[1], numbers[2], numbers[3])
		} else if at := places.Val(); len(at) == len(ids) && at[i] != nil {
			out[id] = newPosition(at[i].Latitude, at[i].Longitude, seen.Val()[i], eta.DefaultSpeed)
			out[id].Seeded = true
		}
	}
	return nil
}

// UpSince returns when Redis started. It keeps nothing over a restart, so from before
// that it can't tell whether a rider was silent.
func (s *Store) UpSince(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	info := s.rdb.InfoMap(ctx, "server")
	if err := info.Err(); err != nil {
		return time.Time{}, fmt.Errorf("ask Redis when it started: %w", err)
	}
	now, err := strconv.ParseInt(info.Item("Server", "server_time_usec"), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("the time of Redis: %w", err)
	}
	up, err := strconv.ParseInt(info.Item("Server", "uptime_in_seconds"), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("the uptime of Redis: %w", err)
	}
	// The uptime is in whole seconds, so with the same precision the result is always the same.
	return time.Unix(now/1_000_000-up, 0).UTC(), nil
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
