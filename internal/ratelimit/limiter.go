package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Limiter 定义限流器行为
type Limiter interface {
	Allow(ctx context.Context, key string) (Decision, error)
}

// Decision 表示一次限流决策的结果
type Decision struct {
	Allowed    bool          //是否允许请求
	Limit      int           //窗口最大请求数
	Remaining  int           //剩余请求次数
	ResetAfter time.Duration //窗口剩余时间
}

// RedisLimiter 基于 Redis固定窗口算法实现限流
type RedisLimiter struct {
	client *redis.Client //使用的 Redis客户端
	limit  int           //每个窗口允许多少请求
	window time.Duration //一个窗口持续多长时间
}

// NewRedisLimiter 创建 Redis固定窗口限流器
func NewRedisLimiter(
	client *redis.Client,
	limit int,
	window time.Duration,
) (*RedisLimiter, error) {
	if client == nil {
		return nil, fmt.Errorf("Redis client 不能为空")
	}

	if limit <= 0 {
		return nil, fmt.Errorf("限流次数必须大于零")
	}

	if window < time.Millisecond {
		return nil, fmt.Errorf("限流窗口不能小于 1ms")
	}

	return &RedisLimiter{
		client: client,
		limit:  limit,
		window: window,
	}, nil
}

// Allow 判断当前请求是否允许通过
func (l *RedisLimiter) Allow(
	ctx context.Context,
	key string,
) (Decision, error) {
	if key == "" {
		return Decision{}, fmt.Errorf("限流 Key 不能为空")
	}

	//对 API Key 进行 SHA-256 哈希，避免将原始 Key 暴露在 Redis 键名中
	hash := sha256.Sum256([]byte(key))
	redisKey := "rate_limit:" + hex.EncodeToString(hash[:])

	//执行 lua脚本
	result, err := fixedWindowScript.Run(
		ctx,
		l.client,
		[]string{redisKey},
		l.window.Milliseconds(),
	).Result()

	if err != nil {
		return Decision{}, fmt.Errorf("执行 Redis 限流脚本失败: %w", err)
	}

	//解析 Lua 返回的计数和剩余 TTL
	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		return Decision{}, fmt.Errorf("Redis 限流脚本返回格式异常")
	}

	current, ok := values[0].(int64)
	if !ok {
		return Decision{}, fmt.Errorf("Redis 限流计数类型异常")
	}

	ttl, ok := values[1].(int64)
	if !ok || ttl < 0 {
		return Decision{}, fmt.Errorf("Redis 限流 TTL 异常")
	}

	//计算剩余请求次数
	remaining := l.limit - int(current)
	if remaining < 0 {
		remaining = 0
	}

	return Decision{
		Allowed:    current <= int64(l.limit),
		Limit:      l.limit,
		Remaining:  remaining,
		ResetAfter: time.Duration(ttl) * time.Millisecond,
	}, nil
}
