// Package riders holds the rider location store and the riders' endpoints:
// pings and offers.
package riders

import (
	"context"
	_ "embed" // the Lua scripts
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

const (
	// maxLatitude is where Redis GEO stops.
	maxLatitude = 85.05

	// How long to wait for a Redis that hangs. The next ping and the next dispatch
	// attempt are seconds away, so there is no point in waiting longer.
	callTimeout = time.Second
	bulkTimeout = 3 * time.Second // for seeding and sweeping

	sweepInterval = 5 * time.Second
	sweepBatch    = 1000 // Lua's unpack has a limit
)

var (
	//go:embed ping.lua
	pingLua string
	//go:embed sweep.lua
	sweepLua string

	// Run sends a script by its SHA, and in full when Redis does not know it, as
	// after a restart.
	pingScript  = goredis.NewScript(pingLua)
	sweepScript = goredis.NewScript(sweepLua)
)

// Store keeps where the riders are. It lives in Redis only: everything in it is
// back within one ping interval of a loss.
type Store struct {
	rdb          *goredis.Client
	prefix       string
	now          clock.Clock
	offlineAfter time.Duration
}

// NewStore returns a Store. Every key and channel starts with prefix, so that
// tests can share a Redis. A rider is offline once offlineAfter has passed since
// their last ping.
func NewStore(rdb *goredis.Client, prefix string, now clock.Clock, offlineAfter time.Duration) *Store {
	return &Store{rdb: rdb, prefix: prefix, now: now, offlineAfter: offlineAfter}
}

func (s *Store) geoKey() string    { return s.prefix + "geo:riders" }
func (s *Store) seenKey() string   { return s.prefix + "riders:seen" }
func (s *Store) seededKey() string { return s.prefix + "riders:seeded" }

func (s *Store) riderKey(id uuid.UUID) string { return s.prefix + "rider:" + id.String() }

// Ping records where a rider is now, by our clock.
func (s *Store) Ping(ctx context.Context, id uuid.UUID, at geo.Point) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	keys := []string{s.geoKey(), s.seenKey(), s.riderKey(id), s.seededKey()}
	err := pingScript.Run(ctx, s.rdb, keys, id.String(), at.Lat, at.Lng, s.now().UnixMilli()).Err()
	if err != nil {
		return fmt.Errorf("record ping: %w", err)
	}
	return nil
}

// Seed places riders who have not pinged. They count as seen now, but rank after
// every rider who really pinged. They get no rider:{id} hash, so that a made-up
// position never counts towards their speed.
func (s *Store) Seed(ctx context.Context, places map[uuid.UUID]geo.Point) error {
	if len(places) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, bulkTimeout)
	defer cancel()
	now := float64(s.now().UnixMilli())
	ids := make([]any, 0, len(places))
	positions := make([]*goredis.GeoLocation, 0, len(places))
	seen := make([]goredis.Z, 0, len(places))
	for id, at := range places {
		ids = append(ids, id.String())
		positions = append(positions, &goredis.GeoLocation{Name: id.String(), Latitude: at.Lat, Longitude: at.Lng})
		seen = append(seen, goredis.Z{Score: now, Member: id.String()})
	}
	// MULTI, so that dispatch never sees a seeded rider without the mark.
	_, err := s.rdb.TxPipelined(ctx, func(p goredis.Pipeliner) error {
		p.SAdd(ctx, s.seededKey(), ids...)
		p.GeoAdd(ctx, s.geoKey(), positions...)
		p.ZAdd(ctx, s.seenKey(), seen...)
		return nil
	})
	if err != nil {
		return fmt.Errorf("seed riders: %w", err)
	}
	return nil
}

// Nearby is a rider who is online near some point.
type Nearby struct {
	ID       uuid.UUID
	Distance float64 // metres
	Seeded   bool    // placed by Seed, and never pinged
}

// Nearest returns the online riders among the count riders nearest to a point,
// nearest first. all means the circle holds no other rider, so that a larger
// count can't find more.
//
// Who is offline is decided here, by the time of the last ping. The sweeper only
// tidies up.
func (s *Store) Nearest(ctx context.Context, from geo.Point, radius float64, count int) (online []Nearby, all bool, err error) {
	if math.Abs(from.Lat) > maxLatitude {
		return nil, true, nil // Redis can't search here, and no rider can be here
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	found, err := s.rdb.GeoSearchLocation(ctx, s.geoKey(), &goredis.GeoSearchLocationQuery{
		GeoSearchQuery: goredis.GeoSearchQuery{
			Latitude: from.Lat, Longitude: from.Lng,
			Radius: radius, RadiusUnit: "m", Sort: "ASC", Count: count,
		},
		WithDist: true,
	}).Result()
	if err != nil {
		return nil, false, fmt.Errorf("search riders: %w", err)
	}
	all = len(found) < count
	if len(found) == 0 {
		return nil, all, nil
	}

	names := make([]string, len(found))
	members := make([]any, len(found))
	for i, f := range found {
		names[i], members[i] = f.Name, f.Name
	}
	var seen *goredis.FloatSliceCmd
	var seeded *goredis.BoolSliceCmd
	_, err = s.rdb.Pipelined(ctx, func(p goredis.Pipeliner) error {
		seen = p.ZMScore(ctx, s.seenKey(), names...)
		seeded = p.SMIsMember(ctx, s.seededKey(), members...)
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("load when riders were seen: %w", err)
	}
	cutoff := s.cutoff()
	for i, f := range found {
		id, err := uuid.Parse(f.Name)
		// A rider swept since the search has no score, which reads as 0.
		if err != nil || seen.Val()[i] <= cutoff {
			continue
		}
		online = append(online, Nearby{ID: id, Distance: f.Dist, Seeded: seeded.Val()[i]})
	}
	return online, all, nil
}

// Locate is Nearest for certain riders: those of ids who are online, in no
// particular order.
func (s *Store) Locate(ctx context.Context, from geo.Point, ids ...uuid.UUID) ([]Nearby, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	names := make([]string, len(ids))
	members := make([]any, len(ids))
	for i, id := range ids {
		names[i], members[i] = id.String(), id.String()
	}
	var places *goredis.GeoPosCmd
	var seen *goredis.FloatSliceCmd
	var seeded *goredis.BoolSliceCmd
	_, err := s.rdb.Pipelined(ctx, func(p goredis.Pipeliner) error {
		places = p.GeoPos(ctx, s.geoKey(), names...)
		seen = p.ZMScore(ctx, s.seenKey(), names...)
		seeded = p.SMIsMember(ctx, s.seededKey(), members...)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("locate riders: %w", err)
	}
	var online []Nearby
	cutoff := s.cutoff()
	for i, id := range ids {
		if at := places.Val()[i]; at != nil && seen.Val()[i] > cutoff {
			distance := from.DistanceTo(geo.Point{Lat: at.Latitude, Lng: at.Longitude})
			online = append(online, Nearby{ID: id, Distance: distance, Seeded: seeded.Val()[i]})
		}
	}
	return online, nil
}

// Online returns where every rider is who is online.
func (s *Store) Online(ctx context.Context) (map[uuid.UUID]geo.Point, error) {
	ctx, cancel := context.WithTimeout(ctx, bulkTimeout)
	defer cancel()
	names, err := s.rdb.ZRangeArgs(ctx, goredis.ZRangeArgs{
		Key: s.seenKey(), ByScore: true, Start: "(" + strconv.FormatFloat(s.cutoff(), 'f', 0, 64), Stop: "+inf",
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("list online riders: %w", err)
	}
	out := make(map[uuid.UUID]geo.Point, len(names))
	for batch := range slices.Chunk(names, positionBatch) {
		places, err := s.rdb.GeoPos(ctx, s.geoKey(), batch...).Result()
		if err != nil {
			return nil, fmt.Errorf("locate online riders: %w", err)
		}
		for i, at := range places {
			if id, err := uuid.Parse(batch[i]); err == nil && at != nil {
				out[id] = geo.Point{Lat: at.Latitude, Lng: at.Longitude}
			}
		}
	}
	return out, nil
}

// cutoff is the last moment, in Unix milliseconds, that counts as offline.
func (s *Store) cutoff() float64 {
	return float64(s.now().Add(-s.offlineAfter).UnixMilli())
}

// Sweep removes the offline riders, and returns how many there were.
func (s *Store) Sweep(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, bulkTimeout)
	defer cancel()
	keys := []string{s.geoKey(), s.seenKey(), s.seededKey()}
	cutoff := strconv.FormatFloat(s.cutoff(), 'f', 0, 64)
	for total := 0; ; {
		n, err := sweepScript.Run(ctx, s.rdb, keys, cutoff, sweepBatch).Int()
		total += n
		if err != nil {
			return total, fmt.Errorf("sweep riders: %w", err)
		}
		if n < sweepBatch {
			return total, nil
		}
	}
}

// RunSweeper sweeps every few seconds until ctx is cancelled. Two copies of the
// app may both do it.
func (s *Store) RunSweeper(ctx context.Context) {
	tick := time.NewTicker(sweepInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n, err := s.Sweep(ctx)
		switch {
		case errors.Is(err, context.Canceled):
		case err != nil:
			slog.WarnContext(ctx, "could not sweep offline riders", "error", err)
		case n > 0:
			slog.InfoContext(ctx, "riders went offline", "riders", n)
		}
	}
}
