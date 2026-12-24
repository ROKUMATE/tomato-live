package support

import (
	"context"
	_ "embed" // the Lua script
	"fmt"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ROKUMATE/tomato-live/internal/platform/clock"
)

const (
	questionsPerMinute = 20
	redisTimeout       = time.Second // how long to wait for a Redis that hangs
	keepCount          = 48 * time.Hour
)

var (
	//go:embed limit.lua
	limitLua    string
	limitScript = goredis.NewScript(limitLua)
)

// limits protects the API credits. The counts are in Redis, so all copies of the
// app share them. Without Redis nobody can count, so nothing may be spent.
type limits struct {
	rdb    *goredis.Client
	prefix string
	now    clock.Clock
	daily  int // requests to the model per UTC day
}

// question counts one question of a user. wait is 0 when they may ask it, and
// otherwise how long until they may. No 60 seconds hold more than 20 questions.
func (l limits) question(ctx context.Context, user uuid.UUID) (wait time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	ms, err := limitScript.Run(ctx, l.rdb, []string{l.prefix + "support:questions:" + user.String()},
		time.Minute.Milliseconds(), questionsPerMinute, uuid.NewString()).Int64()
	if err != nil {
		return 0, fmt.Errorf("count questions: %w", err)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// model counts one request to the model, before it is sent. ok is false when the
// day's requests are used up.
func (l limits) model(ctx context.Context) (ok bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	key := l.prefix + "support:llm:" + l.now().UTC().Format(time.DateOnly)
	var used *goredis.IntCmd
	if _, err := l.rdb.TxPipelined(ctx, func(p goredis.Pipeliner) error {
		used = p.Incr(ctx, key)
		p.Expire(ctx, key, keepCount)
		return nil
	}); err != nil {
		return false, fmt.Errorf("count model requests: %w", err)
	}
	return used.Val() <= int64(l.daily), nil
}
