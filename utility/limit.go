package utility

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcache"
)

// AutoLimit counts attempts in a process-local fixed window starting at the first
// attempt. Rejected attempts are counted too, but never extend the window's TTL.
func AutoLimit(ctx context.Context,
	kind, key string,
	limitTimes int,
	duration time.Duration,
) (limited bool, times int) {
	cacheKey := "LimitTimes_" + kind + "_" + key

	// The memory cache creates exactly one counter per window under its lock.
	// Increment the shared counter atomically instead of doing Get + Update.
	// The counter expires with the cache entry, so no per-key lock map is retained.
	value, err := gcache.GetOrSetFuncLock(ctx, cacheKey, func(context.Context) (any, error) {
		return new(atomic.Int64), nil
	}, duration)
	if err != nil {
		g.Log().Error(ctx, err)
		return true, 0
	}
	if value == nil {
		g.Log().Error(ctx, "limit counter is missing")
		return true, 0
	}
	counter, ok := value.Val().(*atomic.Int64)
	if !ok || counter == nil {
		g.Log().Error(ctx, "invalid limit counter")
		return true, 0
	}

	count := counter.Add(1)
	return count > int64(limitTimes), int(count)
}
