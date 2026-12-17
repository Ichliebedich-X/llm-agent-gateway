package ratelimit

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestRedisLimiter(
	t *testing.T,
	limit int,
	window time.Duration,
) (*RedisLimiter, *miniredis.Miniredis) {
	t.Helper()

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{
		Addr: server.Addr(),
	})
	t.Cleanup(func() {
		_ = client.Close()
	})

	limiter, err := NewRedisLimiter(client, limit, window)
	if err != nil {
		t.Fatalf("创建限流器失败: %v", err)
	}
	return limiter, server
}

func TestRedisLimiterFixedWindowAndReset(t *testing.T) {
	limiter, server := newTestRedisLimiter(t, 2, time.Minute)
	ctx := context.Background()
	apiKey := "client-secret-key"

	first, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("第一次限流调用失败: %v", err)
	}
	if !first.Allowed || first.Remaining != 1 || first.ResetAfter <= 0 {
		t.Fatalf("第一次决策不正确: %+v", first)
	}

	second, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("第二次限流调用失败: %v", err)
	}
	if !second.Allowed || second.Remaining != 0 {
		t.Fatalf("第二次决策不正确: %+v", second)
	}

	third, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("第三次限流调用失败: %v", err)
	}
	if third.Allowed || third.Remaining != 0 {
		t.Fatalf("超限决策不正确: %+v", third)
	}

	keys := server.Keys()
	if len(keys) != 1 {
		t.Fatalf("预期只有一个 Redis Key，实际为 %v", keys)
	}
	if keys[0] == "rate_limit:"+apiKey {
		t.Fatal("Redis Key 不应包含原始 API Key")
	}

	server.FastForward(time.Minute + time.Millisecond)

	afterReset, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("窗口重置后调用失败: %v", err)
	}
	if !afterReset.Allowed || afterReset.Remaining != 1 {
		t.Fatalf("窗口重置后决策不正确: %+v", afterReset)
	}
}

func TestRedisLimiterConcurrentRequests(t *testing.T) {
	const (
		limit   = 10
		workers = 50
	)
	limiter, _ := newTestRedisLimiter(t, limit, time.Minute)

	var (
		allowed atomic.Int32
		wg      sync.WaitGroup
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := limiter.Allow(context.Background(), "same-api-key")
			if err != nil {
				t.Errorf("并发调用限流器失败: %v", err)
				return
			}
			if decision.Allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != limit {
		t.Fatalf("并发情况下应恰好放行 %d 次，实际放行 %d 次", limit, got)
	}
}

func TestRedisLimiterRedisFailure(t *testing.T) {
	limiter, server := newTestRedisLimiter(t, 10, time.Minute)
	server.Close()

	if _, err := limiter.Allow(context.Background(), "api-key"); err == nil {
		t.Fatal("Redis 不可用时应返回错误")
	}
}
