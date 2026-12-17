package ratelimit

import (
	"context"
	"strings"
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

// 测试固定窗口限流、TTL 不重置以及窗口过期后恢复
func TestRedisLimiterFixedWindowAndReset(t *testing.T) {
	limiter, server := newTestRedisLimiter(t, 2, time.Minute)
	ctx := context.Background()
	apiKey := "client-secret-key"

	// 第一次请求
	first, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("第一次限流调用失败: %v", err)
	}
	if !first.Allowed || first.Remaining != 1 || first.ResetAfter <= 0 {
		t.Fatalf("第一次决策不正确: %+v", first)
	}

	// 获取 Redis Key
	keys := server.Keys()
	if len(keys) != 1 {
		t.Fatalf("预期只有一个 Redis Key，实际为 %v", keys)
	}

	// 验证 Redis Key 不包含原始 API Key
	if strings.Contains(keys[0], apiKey) {
		t.Fatal("Redis Key 不应包含原始 API Key")
	}

	// 记录第一次请求后的 TTL
	ttlBefore := server.TTL(keys[0])
	if ttlBefore <= 0 {
		t.Fatalf("第一次请求后 TTL 应大于 0，实际为 %v", ttlBefore)
	}

	// 模拟时间过去 10 秒
	server.FastForward(10 * time.Second)

	// 第二次请求
	second, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("第二次限流调用失败: %v", err)
	}
	if !second.Allowed || second.Remaining != 0 {
		t.Fatalf("第二次决策不正确: %+v", second)
	}

	// 再次读取 TTL，验证后续请求没有重置过期时间
	ttlAfter := server.TTL(keys[0])

	if ttlAfter >= ttlBefore {
		t.Fatalf(
			"后续请求不应重置 TTL，之前=%v，之后=%v",
			ttlBefore,
			ttlAfter,
		)
	}
	if ttlAfter <= 0 {
		t.Fatalf("Redis Key 不应提前过期，TTL=%v", ttlAfter)
	}

	// 第三次请求应被拒绝
	third, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("第三次限流调用失败: %v", err)
	}
	if third.Allowed || third.Remaining != 0 {
		t.Fatalf("超限决策不正确: %+v", third)
	}

	// 等待当前窗口过期
	server.FastForward(time.Minute)

	// 窗口重置后再次请求
	afterReset, err := limiter.Allow(ctx, apiKey)
	if err != nil {
		t.Fatalf("窗口重置后调用失败: %v", err)
	}
	if !afterReset.Allowed || afterReset.Remaining != 1 {
		t.Fatalf("窗口重置后决策不正确: %+v", afterReset)
	}
}

// 测试不同 API Key 之间的限流额度相互独立
func TestRedisLimiterIndependentKeys(t *testing.T) {
	limiter, _ := newTestRedisLimiter(t, 2, time.Minute)
	ctx := context.Background()

	apiKeyA := "client-a"
	apiKeyB := "client-b"

	// API Key A 使用完自己的限流额度
	for i := 1; i <= 3; i++ {
		decision, err := limiter.Allow(ctx, apiKeyA)
		if err != nil {
			t.Fatalf("API Key A 第 %d 次请求失败: %v", i, err)
		}

		if i <= 2 && !decision.Allowed {
			t.Fatalf("API Key A 第 %d 次请求应被放行: %+v", i, decision)
		}

		if i == 3 && decision.Allowed {
			t.Fatalf("API Key A 第三次请求应被拒绝: %+v", decision)
		}
	}

	// API Key B 应拥有独立的限流额度
	decisionB, err := limiter.Allow(ctx, apiKeyB)
	if err != nil {
		t.Fatalf("API Key B 请求失败: %v", err)
	}

	if !decisionB.Allowed || decisionB.Remaining != 1 {
		t.Fatalf("API Key B 应独立获得限流额度: %+v", decisionB)
	}
}

// 测试并发请求下限流计数的原子性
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

			decision, err := limiter.Allow(
				context.Background(),
				"same-api-key",
			)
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
		t.Fatalf(
			"并发情况下应恰好放行 %d 次，实际放行 %d 次",
			limit,
			got,
		)
	}
}

// 测试 Redis 不可用时返回错误
func TestRedisLimiterRedisFailure(t *testing.T) {
	limiter, server := newTestRedisLimiter(t, 10, time.Minute)
	server.Close()

	if _, err := limiter.Allow(context.Background(), "api-key"); err == nil {
		t.Fatal("Redis 不可用时应返回错误")
	}
}
