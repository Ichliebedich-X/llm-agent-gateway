package redisclient

import (
	"llm-agent-gateway/internal/config"

	"github.com/redis/go-redis/v9"
)

// New 创建 Redis客户端
func New(cfg *config.Config) *redis.Client {
	client := redis.NewClient(&redis.Options{
		//客户端连接配置
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})

	return client
}
