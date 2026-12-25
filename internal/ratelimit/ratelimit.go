// Package ratelimit keeps one caller from taking the server away from the others:
// ARCHITECTURE section 11. The counts are in Redis, so all copies of the app share
// them. Without Redis nobody is held up.
package ratelimit

import (
	"context"
	_ "embed" // the Lua script
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
)

// Group is a set of routes that share a bucket.
type Group struct {
	name      string
	perMinute int
}

// The groups. The first four count per account, the others per IP address.
var (
	CreateOrders = Group{"orders", 600}
	Pings        = Group{"pings", 600}
	Reads        = Group{"reads", 30_000} // enough to ask for 300 orders every second
	Writes       = Group{"writes", 3000}
	Logins       = Group{"logins", 60}
	EvalActors   = Group{"actors", 120}
	EvalViewers  = Group{"viewers", 120}
)

const (
	// redisTimeout is how long a request waits for a Redis that hangs, and pause how
	// long nobody asks it again after that. Without the pause every request would
	// wait.
	redisTimeout = 500 * time.Millisecond
	pause        = time.Second

	// maxStreams is how many streams an account may have open at once.
	maxStreams = 1000
	// streamRetry is what we tell who has more. Nobody knows when one will close.
	streamRetry = 10 * time.Second
)

var (
	//go:embed bucket.lua
	bucketLua    string
	bucketScript = goredis.NewScript(bucketLua)
)

// Config is how the limits behave.
type Config struct {
	// TrustedProxy says that a proxy of ours is in front, which adds the client's
	// address to X-Forwarded-For.
	TrustedProxy bool
	KeyPrefix    string // of every key, so that tests can share a Redis
}

// Limiter has a middleware for each kind of limit. A nil Limiter limits nothing.
type Limiter struct {
	rdb         *goredis.Client
	cfg         Config
	pausedUntil atomic.Int64 // Unix nanoseconds

	mu      sync.Mutex
	streams map[uuid.UUID]int // open ones, by account
}

// New returns a Limiter.
func New(rdb *goredis.Client, cfg Config) *Limiter {
	return &Limiter{rdb: rdb, cfg: cfg, streams: map[uuid.UUID]int{}}
}

// ByAccount limits the requests of each account. group picks the bucket, or
// returns false for a request that has no limit here. Use it behind Authenticate.
func (l *Limiter) ByAccount(group func(*http.Request) (Group, bool)) func(http.Handler) http.Handler {
	return l.by(group, func(r *http.Request) string {
		p, _ := auth.PrincipalFrom(r.Context())
		return p.ID.String()
	})
}

// ByIP limits the requests from each address, for routes without a token.
func (l *Limiter) ByIP(g Group) func(http.Handler) http.Handler {
	return l.by(func(*http.Request) (Group, bool) { return g, true },
		func(r *http.Request) string { return clientIP(r, l.cfg.TrustedProxy) })
}

func (l *Limiter) by(group func(*http.Request) (Group, bool), subject func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			g, limited := group(r)
			if !limited {
				next.ServeHTTP(w, r)
				return
			}
			b, ok := l.take(ctx, g, subject(r))
			if ok {
				SetHeaders(w, g.perMinute, b.left, b.full)
				if !b.allowed {
					Refuse(ctx, w, b.next, fmt.Sprintf("More than %d requests per minute. Please slow down", g.perMinute))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

type bucket struct {
	allowed    bool
	left       int
	next, full time.Duration // until there is one more, and until it is full
}

// take counts one request. ok is false when nobody could count it.
func (l *Limiter) take(ctx context.Context, g Group, subject string) (b bucket, ok bool) {
	if time.Now().UnixNano() < l.pausedUntil.Load() {
		return b, false
	}
	redis, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	key := l.cfg.KeyPrefix + "rl:" + g.name + ":" + subject
	n, err := bucketScript.Run(redis, l.rdb, []string{key}, g.perMinute).Int64Slice()
	if err == nil && len(n) != 4 {
		err = fmt.Errorf("the script returned %v", n)
	}
	if err != nil {
		if ctx.Err() == nil { // not just a client who hung up
			before := l.pausedUntil.Swap(time.Now().Add(pause).UnixNano())
			if before < time.Now().UnixNano() { // the others who waited have nothing to add
				slog.WarnContext(ctx, "can't count requests, so nobody is limited", "for", pause.String(), "error", err)
			}
		}
		return b, false
	}
	return bucket{n[0] == 1, int(n[1]), time.Duration(n[2]) * time.Millisecond, time.Duration(n[3]) * time.Millisecond}, true
}

// Streams limits how many streams an account has open in this process. The handler
// must return when the stream ends. Use it behind Authenticate.
func (l *Limiter) Streams(next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if !l.open(p.ID) {
			w.Header().Set("Retry-After", seconds(streamRetry))
			respond.Error(r.Context(), w, respond.NewError(http.StatusTooManyRequests, "TOO_MANY_STREAMS",
				fmt.Sprintf("You have %d open streams, which is the limit. Close one first", maxStreams)))
			return
		}
		defer l.close(p.ID)
		next.ServeHTTP(w, r)
	})
}

func (l *Limiter) open(user uuid.UUID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[user] >= maxStreams {
		return false
	}
	l.streams[user]++
	return true
}

func (l *Limiter) close(user uuid.UUID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[user]--; l.streams[user] == 0 {
		delete(l.streams, user)
	}
}

// SetHeaders tells the client where they stand: the size of the bucket, what is
// left in it, and in how many seconds it is full again.
func SetHeaders(w http.ResponseWriter, limit, left int, full time.Duration) {
	h := w.Header()
	h.Set("RateLimit-Limit", strconv.Itoa(limit))
	h.Set("RateLimit-Remaining", strconv.Itoa(left))
	h.Set("RateLimit-Reset", seconds(full))
}

// Refuse writes the 429, with how long to wait.
func Refuse(ctx context.Context, w http.ResponseWriter, wait time.Duration, message string) {
	w.Header().Set("Retry-After", seconds(max(wait, time.Second)))
	respond.Error(ctx, w, respond.NewError(http.StatusTooManyRequests, "RATE_LIMITED", message))
}

// seconds rounds up, or a client who waits that long would come too early.
func seconds(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}
