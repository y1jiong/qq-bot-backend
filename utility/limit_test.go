package utility

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/os/gcache"
)

var limitTestSequence atomic.Uint64

func limitTestKey(t *testing.T) string {
	t.Helper()
	key := fmt.Sprintf("%s-%d", t.Name(), limitTestSequence.Add(1))
	t.Cleanup(func() {
		if _, err := gcache.Remove(context.Background(), "LimitTimes_test_"+key); err != nil {
			t.Error(err)
		}
	})
	return key
}

func TestAutoLimitConcurrent(t *testing.T) {
	for _, limit := range []int{1, 7} {
		t.Run(fmt.Sprintf("limit_%d", limit), func(t *testing.T) {
			// A limit of one models the API's same-signature replay guard.
			ctx := context.Background()
			key := limitTestKey(t)
			const attempts = 128
			start := make(chan struct{})
			counts := make(chan int, attempts)
			var passed atomic.Int64
			var wg sync.WaitGroup
			for range attempts {
				wg.Go(func() {
					<-start
					limited, count := AutoLimit(ctx, "test", key, limit, time.Minute)
					if !limited {
						passed.Add(1)
					}
					counts <- count
				})
			}
			close(start)
			wg.Wait()
			close(counts)

			if got := passed.Load(); got != int64(limit) {
				t.Errorf("passed = %d, want exactly %d", got, limit)
			}
			seen := make(map[int]bool, attempts)
			for count := range counts {
				if count < 1 || count > attempts || seen[count] {
					t.Errorf("non-unique or invalid attempt count: %d", count)
				}
				seen[count] = true
			}
		})
	}
}

func TestAutoLimitWindowExpiresWithoutExtension(t *testing.T) {
	ctx := context.Background()
	key := limitTestKey(t)
	const window = 200 * time.Millisecond
	if limited, count := AutoLimit(ctx, "test", key, 1, window); limited || count != 1 {
		t.Fatalf("first attempt = (%v, %d), want (false, 1)", limited, count)
	}
	cacheKey := "LimitTimes_test_" + key
	initialTTL, err := gcache.GetExpire(ctx, cacheKey)
	if err != nil || initialTTL <= 0 || initialTTL > window {
		t.Fatalf("initial TTL = %v, err = %v", initialTTL, err)
	}

	// No sleeps inside the production limiter: wait until its actual cache TTL
	// expires. Rejected attempts must not turn this into a sliding window.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	attempts := 1
	for {
		select {
		case <-deadline.C:
			t.Fatal("window never expired while rejected attempts continued")
		case <-tick.C:
			attempts++
			limited, count := AutoLimit(ctx, "test", key, 1, window)
			if !limited {
				if count != 1 {
					t.Fatalf("new window count = %d, want 1", count)
				}
				return
			}
			if count != attempts {
				t.Fatalf("attempt count = %d, want %d", count, attempts)
			}
			ttl, err := gcache.GetExpire(ctx, cacheKey)
			if err != nil {
				t.Fatal(err)
			}
			if ttl > initialTTL {
				t.Fatalf("rejected attempt extended TTL from %v to %v", initialTTL, ttl)
			}
		}
	}
}

func TestAutoLimitIndependentKeys(t *testing.T) {
	ctx := context.Background()
	for range 2 {
		key := limitTestKey(t)
		if limited, count := AutoLimit(ctx, "test", key, 1, time.Minute); limited || count != 1 {
			t.Fatalf("first attempt for %s = (%v, %d)", key, limited, count)
		}
		if limited, count := AutoLimit(ctx, "test", key, 1, time.Minute); !limited || count != 2 {
			t.Fatalf("second attempt for %s = (%v, %d)", key, limited, count)
		}
	}
}
