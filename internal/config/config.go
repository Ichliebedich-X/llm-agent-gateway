package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Config 是程序运行所需配置的集中定义
// 所有字段都来自环境变量，便于本地、Docker、测试环境切换
type Config struct {
	AppEnv        string        // dev / test / prod
	HTTPAddr      string        // 监听地址，如 :8080
	LogLevel      string        // debug / info / warn / error
	ModelProvider string        // mock / openAI / ...
	ModelBaseURL  string        // 模型服务的基础地址
	ModelAPIKey   string        // 模型服务的 APIkey
	ModelTimeout  time.Duration // 模型请求超时时间，创建超时请求上下文时也可以直接用
}

// Load 读取环境变量、补默认值并校验
func Load() (*Config, error) {
	timeout, err := time.ParseDuration(getEnv("MODEL_TIMEOUT", "60s"))
	if err != nil {
		return nil, fmt.Errorf("无效的 MODEL_TIMEOUT:%w", err)
	}

	cfg := &Config{
		AppEnv:        getEnv("APP_ENV", "dev"),
		HTTPAddr:      getEnv("HTTP_ADDR", ":8080"),
		LogLevel:      strings.ToLower(getEnv("LOG_LEVEL", "info")),
		ModelProvider: strings.ToLower(getEnv("MODEL_PROVIDER", "mock")),
		ModelBaseURL:  strings.TrimRight(os.Getenv("MODEL_BASE_URL"), "/"),
		ModelAPIKey:   os.Getenv("MODEL_API_KEY"),
		ModelTimeout:  timeout,
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func (c *Config) validate() error {
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("无效的 LOG_LEVEL: %s", c.LogLevel)
	}

	if c.HTTPAddr == "" {
		return fmt.Errorf("HTTP_ADDR 不能为空")
	}

	switch c.ModelProvider {
	case "mock":
		//Mock Provider 不需要真实模型服配置
	case "openaicompat":
		if c.ModelBaseURL == "" {
			return fmt.Errorf("当 MODEL_PROVIDER=openaicompat 时，MODEL_BASE_URL 不能为空")
		}
		if c.ModelAPIKey == "" {
			return fmt.Errorf("当 MODEL_PROVIDER=openaicompat 时，MODEL_API_KEY 不能为空")
		}
	default:
		return fmt.Errorf("不支持 MODEL_PROVIDER: %s", c.ModelProvider)
	}

	if c.ModelTimeout <= 0 {
		return fmt.Errorf("MODEL_TIMEOUT 必须大于零")
	}

	return nil
}

// getEnv 读取环境变量；为空时返回 fallback
func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
