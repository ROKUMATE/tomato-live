package riders

import (
	"encoding/json"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

const offlineAfter = time.Minute

var centre = geo.Point{Lat: 12.9716, Lng: 77.5946}

// north returns the point that many metres north of the centre.
func north(metres float64) geo.Point {
	return geo.Point{Lat: centre.Lat + metres/111_320, Lng: centre.Lng}
}

// testStore is a store of its own, whose clock the test moves.
type testStore struct {
	*Store
	at time.Time
}

func newStore(t *testing.T) *testStore {
	s := &testStore{at: time.Now()}
	s.Store = NewStore(testkit.Redis(t), testkit.RedisPrefix(), func() time.Time { return s.at }, offlineAfter)
	return s
}

func (s *testStore) ping(t *testing.T, id uuid.UUID, at geo.Point) {
	t.Helper()
	if err := s.Ping(t.Context(), id, at); err != nil {
		t.Fatal(err)
	}
}

func (s *testStore) nearest(t *testing.T, radius float64, count int) (online []Nearby, all bool) {
	t.Helper()
	online, all, err := s.Nearest(t.Context(), centre, radius, count)
	if err != nil {
		t.Fatal(err)
	}
	return online, all
}

func ids(found []Nearby) []uuid.UUID {
	out := make([]uuid.UUID, len(found))
	for i, f := range found {
		out[i] = f.ID
	}
	return out
}

func assertIDs(t *testing.T, found []Nearby, want ...uuid.UUID) {
	t.Helper()
	got := ids(found)
	if len(got) != len(want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("found %v, want %v", got, want)
		}
	}
}

func TestNearestIsSortedAndLimited(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	far, near, beyond := uuid.New(), uuid.New(), uuid.New()
	s.ping(t, far, north(900))
	s.ping(t, near, north(100))
	s.ping(t, beyond, north(6000))

	found, all := s.nearest(t, 5000, 50)
	assertIDs(t, found, near, far)
	if !all {
		t.Error("2 riders of at most 50 are not all of them")
	}
	if d := found[1].Distance; math.Abs(d-900) > 5 {
		t.Errorf("distance is %.0f m, want about 900", d)
	}
	found, all = s.nearest(t, 5000, 1)
	assertIDs(t, found, near)
	if all {
		t.Error("a full page claims to be all riders")
	}
	found, _ = s.nearest(t, 8000, 50)
	assertIDs(t, found, near, far, beyond)
}

func TestNearestWhereRedisCannotSearch(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	found, all, err := s.Nearest(t.Context(), geo.Point{Lat: 89, Lng: 10}, 5000, 50)
	if err != nil || len(found) != 0 || !all {
		t.Errorf("got %v, %t, %v", found, all, err)
	}
}

// Nothing here sweeps, so this shows that the search decides who is offline.
func TestSilentRidersAreOfflineWithoutTheSweeper(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	silent, active := uuid.New(), uuid.New()
	s.ping(t, silent, north(100))
	s.ping(t, active, north(200))

	s.at = s.at.Add(offlineAfter - time.Millisecond)
	s.ping(t, active, north(200))
	found, _ := s.nearest(t, 5000, 50)
	assertIDs(t, found, silent, active)

	s.at = s.at.Add(time.Millisecond)
	found, _ = s.nearest(t, 5000, 50)
	assertIDs(t, found, active)

	s.ping(t, silent, north(100))
	found, _ = s.nearest(t, 5000, 50)
	assertIDs(t, found, silent, active)
}

func TestSweepRemovesOnlyOfflineRiders(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	silent, seeded, active := uuid.New(), uuid.New(), uuid.New()
	s.ping(t, silent, north(100))
	if err := s.Seed(t.Context(), map[uuid.UUID]geo.Point{seeded: north(150)}); err != nil {
		t.Fatal(err)
	}
	s.at = s.at.Add(offlineAfter)
	s.ping(t, active, north(200))

	if n, err := s.Sweep(t.Context()); err != nil || n != 2 {
		t.Errorf("swept %d, %v, want 2", n, err)
	}
	for _, key := range []string{s.geoKey(), s.seenKey()} {
		if left := s.rdb.ZRange(t.Context(), key, 0, -1).Val(); len(left) != 1 || left[0] != active.String() {
			t.Errorf("%s holds %v, want only %s", key, left, active)
		}
	}
	if n := s.rdb.SCard(t.Context(), s.seededKey()).Val(); n != 0 {
		t.Errorf("%d seeded marks are left", n)
	}
	if n, err := s.Sweep(t.Context()); err != nil || n != 0 {
		t.Errorf("a second sweep removed %d, %v", n, err)
	}
}

func TestSweepInBatches(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	places := map[uuid.UUID]geo.Point{}
	for range 2*sweepBatch + 1 {
		places[uuid.New()] = centre
	}
	if err := s.Seed(t.Context(), places); err != nil {
		t.Fatal(err)
	}
	s.at = s.at.Add(offlineAfter)
	if n, err := s.Sweep(t.Context()); err != nil || n != len(places) {
		t.Errorf("swept %d, %v, want %d", n, err, len(places))
	}
}

func TestPingEndsSeeding(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	rider := uuid.New()
	if err := s.Seed(t.Context(), map[uuid.UUID]geo.Point{rider: north(100)}); err != nil {
		t.Fatal(err)
	}
	if found, _ := s.nearest(t, 5000, 50); len(found) != 1 || !found[0].Seeded {
		t.Fatalf("got %+v, want one seeded rider", found)
	}
	// A minute's walk from the made-up position must not count as speed.
	s.at = s.at.Add(20 * time.Second)
	s.ping(t, rider, north(500))
	if found, _ := s.nearest(t, 5000, 50); len(found) != 1 || found[0].Seeded || math.Abs(found[0].Distance-500) > 5 {
		t.Errorf("got %+v, want one real rider 500 m away", found)
	}
	if v := s.speed(t, rider); v != 5.5 {
		t.Errorf("speed is %v after the first ping, want the default 5.5", v)
	}
}

func (s *testStore) speed(t *testing.T, id uuid.UUID) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s.rdb.HGet(t.Context(), s.riderKey(id), "v").Val(), 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPingSmoothsSpeed(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	rider := uuid.New()
	s.ping(t, rider, north(0))

	want := 5.5
	step := func(name string, after time.Duration, to, inst float64) {
		t.Helper()
		s.at = s.at.Add(after)
		s.ping(t, rider, north(to))
		if inst >= 0 {
			want = 0.7*want + 0.3*inst
		}
		if got := s.speed(t, rider); math.Abs(got-want) > 0.01 {
			t.Fatalf("%s: speed is %v, want %v", name, got, want)
		}
	}
	step("50 m in 5 s", 5*time.Second, 50, 10)
	step("standing still", 5*time.Second, 50, 0)
	step("a jump of the GPS", 5*time.Second, 1000, -1)
	step("two pings at once", 100*time.Millisecond, 1001, -1)
	step("back after a minute", time.Minute, 1300, -1)
}

func TestOlderPingIsIgnored(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	rider := uuid.New()
	s.ping(t, rider, north(100))
	s.at = s.at.Add(-time.Second) // the other copy of the app has a slower clock
	s.ping(t, rider, north(700))
	if found, _ := s.nearest(t, 5000, 50); len(found) != 1 || math.Abs(found[0].Distance-100) > 5 {
		t.Errorf("got %+v, want the newer position", found)
	}
}

func TestPingIsPublished(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	rider := uuid.New()
	sub := s.rdb.Subscribe(t.Context(), s.prefix+"rider:"+rider.String()+":loc")
	defer func() { _ = sub.Close() }()
	if _, err := sub.Receive(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.ping(t, rider, north(100))
	msg, err := sub.ReceiveMessage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Lat, Lng, V float64
		TS          int64
	}
	if err := json.Unmarshal([]byte(msg.Payload), &got); err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.Lat-north(100).Lat) > 1e-9 || got.Lng != centre.Lng || got.V != 5.5 || got.TS != s.at.UnixMilli() {
		t.Errorf("published %s", msg.Payload)
	}
}

// A shared Redis must not mix the riders of two stores.
func TestPrefixSeparatesStores(t *testing.T) {
	t.Parallel()
	one, two := newStore(t), newStore(t)
	rider := uuid.New()
	one.ping(t, rider, north(100))
	if err := one.Seed(t.Context(), map[uuid.UUID]geo.Point{uuid.New(): north(100)}); err != nil {
		t.Fatal(err)
	}
	if found, _ := two.nearest(t, 5000, 50); len(found) != 0 {
		t.Errorf("the other store sees %v", found)
	}
	for _, key := range []string{"geo:riders", "riders:seen", "riders:seeded", "rider:" + rider.String()} {
		if n := one.rdb.Exists(t.Context(), key).Val(); n != 0 {
			t.Errorf("%s has no prefix", key)
		}
	}
}

// After a restart Redis has forgotten the script, and EVALSHA fails.
func TestPingAfterRedisForgetsTheScript(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	rider := uuid.New()
	s.ping(t, rider, north(100))
	if err := s.rdb.ScriptFlush(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	if err := s.rdb.EvalSha(t.Context(), pingScript.Hash(), nil).Err(); !goredis.HasErrorPrefix(err, "NOSCRIPT") {
		t.Logf("another test loaded the script again: %v", err)
	}
	s.ping(t, rider, north(200))
	if found, _ := s.nearest(t, 5000, 50); len(found) != 1 || math.Abs(found[0].Distance-200) > 5 {
		t.Errorf("got %+v", found)
	}
}
