package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config 是程序运行所需配置的集中定义
// 所有字段都来自环境变量，便于本地、Docker、测试环境切换
type Config struct {
	AppEnv          string        // dev / test / prod
	HTTPAddr        string        // 监听地址，如 :8080
	LogLevel        string        // debug / info / warn / error
	ModelProvider   string        // mock / openAI / ...
	ModelBaseURL    string        // 模型服务的基础地址
	ModelAPIKey     string        // 模型服务的 APIkey
	ModelTimeout    time.Duration // Gateway 整条模型调用链的总超时时间
	ProviderTimeout time.Duration // Provider 单次模型调用的超时时间

	RetryMaxAttempts int           //最大尝试次数，包含第一次请求
	RetryBaseDelay   time.Duration //第一次重试前的等待时间
	RetryMaxDelay    time.Duration //单次退避等待的最大时间

	BreakerEnabled          bool          //是否启用 Provider 熔断
	BreakerFailureThreshold int           //连续健康故障达到该次数后打开熔断
	BreakerOpenTimeout      time.Duration //熔断打开后的冷却时间

	RedisAddr     string //Redis地址
	RedisPassword string //Redis密码
	RedisDB       int    //数据库编号

	//API KEY 认证配置
	GatewayAPIKey string

	//Redis 限流配置
	RateLimitEnabled  bool
	RateLimitRequests int
	RateLimitWindow   time.Duration
	RateLimitFailOpen bool
}

// Load 读取环境变量、补默认值并校验
func Load() (*Config, error) {
	// 解析模型调用总超时时间
	modelTimeout, err := time.ParseDuration(
		getEnv("MODEL_TIMEOUT", "60s"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 MODEL_TIMEOUT: %w", err)
	}

	// 解析 Provider 单次调用超时时间
	providerTimeout, err := time.ParseDuration(
		getEnv("PROVIDER_TIMEOUT", "20s"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 PROVIDER_TIMEOUT: %w", err)
	}

	// 解析最大尝试次数
	retryMaxAttempts, err := strconv.Atoi(
		getEnv("RETRY_MAX_ATTEMPTS", "3"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RETRY_MAX_ATTEMPTS: %w", err)
	}

	// 解析第一次重试前的基础等待时间
	retryBaseDelay, err := time.ParseDuration(
		getEnv("RETRY_BASE_DELAY", "200ms"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RETRY_BASE_DELAY: %w", err)
	}

	// 解析单次退避等待的最大时间
	retryMaxDelay, err := time.ParseDuration(
		getEnv("RETRY_MAX_DELAY", "1s"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RETRY_MAX_DELAY: %w", err)
	}

	//解析熔断配置
	breakerEnabled, err := strconv.ParseBool(
		getEnv("BREAKER_ENABLED", "true"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 BREAKER_ENABLED: %w", err)
	}

	breakerFailureThreshold, err := strconv.Atoi(
		getEnv("BREAKER_FAILURE_THRESHOLD", "5"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 BREAKER_FAILURE_THRESHOLD: %w", err)
	}

	breakerOpenTimeout, err := time.ParseDuration(
		getEnv("BREAKER_OPEN_TIMEOUT", "30s"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 BREAKER_OPEN_TIMEOUT: %w", err)
	}

	//读取 redis 的环境变量
	redisDB, err := strconv.Atoi( //string 转换为 int
		getEnv("REDIS_DB", "0"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 REDIS_DB: %w", err)
	}

	rateLimitEnabled, err := strconv.ParseBool(
		getEnv("RATE_LIMIT_ENABLED", "true"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RATE_LIMIT_ENABLED: %w", err)
	}

	rateLimitRequests, err := strconv.Atoi(
		getEnv("RATE_LIMIT_REQUESTS", "60"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RATE_LIMIT_REQUESTS: %w", err)
	}

	rateLimitWindow, err := time.ParseDuration(
		getEnv("RATE_LIMIT_WINDOW", "1m"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RATE_LIMIT_WINDOW: %w", err)
	}

	rateLimitFailOpen, err := strconv.ParseBool(
		getEnv("RATE_LIMIT_FAIL_OPEN", "false"),
	)
	if err != nil {
		return nil, fmt.Errorf("无效的 RATE_LIMIT_FAIL_OPEN: %w", err)
	}

	cfg := &Config{
		AppEnv:          getEnv("APP_ENV", "dev"),
		HTTPAddr:        getEnv("HTTP_ADDR", ":8080"),
		LogLevel:        strings.ToLower(getEnv("LOG_LEVEL", "info")),
		ModelProvider:   strings.ToLower(getEnv("MODEL_PROVIDER", "mock")),
		ModelBaseURL:    strings.TrimRight(os.Getenv("MODEL_BASE_URL"), "/"),
		ModelAPIKey:     os.Getenv("MODEL_API_KEY"),
		ModelTimeout:    modelTimeout,
		ProviderTimeout: providerTimeout,

		RetryMaxAttempts: retryMaxAttempts,
		RetryBaseDelay:   retryBaseDelay,
		RetryMaxDelay:    retryMaxDelay,

		BreakerEnabled:          breakerEnabled,
		BreakerFailureThreshold: breakerFailureThreshold,
		BreakerOpenTimeout:      breakerOpenTimeout,

		RedisAddr:     getEnv("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
		RedisDB:       redisDB,

		GatewayAPIKey: os.Getenv("GATEWAY_API_KEY"),

		RateLimitEnabled:  rateLimitEnabled,
		RateLimitRequests: rateLimitRequests,
		RateLimitWindow:   rateLimitWindow,
		RateLimitFailOpen: rateLimitFailOpen,
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// validate 检查配置是否合法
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
		//openaicompat 需要真实模型配置
		if c.ModelBaseURL == "" {
			return fmt.Errorf("当 MODEL_PROVIDER=openaicompat 时，MODEL_BASE_URL 不能为空")
		}
		if c.ModelAPIKey == "" {
			return fmt.Errorf("当 MODEL_PROVIDER=openaicompat 时，MODEL_API_KEY 不能为空")
		}
	default:
		return fmt.Errorf("不支持 MODEL_PROVIDER: %s", c.ModelProvider)
	}

	// 模型调用总超时时间必须大于零
	if c.ModelTimeout <= 0 {
		return fmt.Errorf("MODEL_TIMEOUT 必须大于零")
	}

	// Provider 单次调用超时时间必须大于零
	if c.ProviderTimeout <= 0 {
		return fmt.Errorf("PROVIDER_TIMEOUT 必须大于零")
	}

	// 最大尝试次数至少为 1
	if c.RetryMaxAttempts < 1 {
		return fmt.Errorf("RETRY_MAX_ATTEMPTS 必须至少为 1")
	}

	// 基础等待时间必须大于零
	if c.RetryBaseDelay <= 0 {
		return fmt.Errorf("RETRY_BASE_DELAY 必须大于零")
	}

	// 最大等待时间必须大于零
	if c.RetryMaxDelay <= 0 {
		return fmt.Errorf("RETRY_MAX_DELAY 必须大于零")
	}

	// 最大等待时间不能小于基础等待时间
	if c.RetryMaxDelay < c.RetryBaseDelay {
		return fmt.Errorf(
			"RETRY_MAX_DELAY 必须大于或等于 RETRY_BASE_DELAY",
		)
	}

	// 熔断校验
	if c.BreakerEnabled {
		if c.BreakerFailureThreshold < 1 {
			return fmt.Errorf("BREAKER_FAILURE_THRESHOLD 必须至少为 1")
		}
		if c.BreakerOpenTimeout <= 0 {
			return fmt.Errorf("BREAKER_OPEN_TIMEOUT 必须大于零")
		}
	}

	// Redis校验
	if c.RedisAddr == "" {
		return fmt.Errorf("REDIS_ADDR 不能为空")
	}

	// Redis数据库编号不能是负数
	if c.RedisDB < 0 {
		return fmt.Errorf("REDIS_DB 不能小于零")
	}

	// API Key 认证始终开启配置密钥
	if c.GatewayAPIKey == "" {
		return fmt.Errorf("GATEWAY_API_KEY 不能为空")
	}

	// 仅在启用限流时检验限流参数
	if c.RateLimitEnabled {
		if c.RateLimitRequests <= 0 {
			return fmt.Errorf("RATE_LIMIT_REQUESTS 必须大于零")
		}

		if c.RateLimitWindow < time.Millisecond {
			//Redis的 PEXPIRE使用毫秒，配置阶段就拒绝小于1ms的窗口，避免启动到创建限流器时才报错
			return fmt.Errorf("RATE_LIMIT_WINDOW 不能小于1ms")
		}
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
