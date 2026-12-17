package main

import (
	"context"
	"errors"
	"fmt"
	"llm-agent-gateway/internal/gateway"
	"llm-agent-gateway/internal/httpapi"
	"llm-agent-gateway/internal/httpapi/middleware"
	"llm-agent-gateway/internal/providerbreaker"
	"llm-agent-gateway/internal/providerfactory"
	"llm-agent-gateway/internal/ratelimit"
	"llm-agent-gateway/internal/redisclient"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"llm-agent-gateway/internal/config"
	"llm-agent-gateway/internal/logger"
)

func main() {
	if err := run(); err != nil {
		slog.Error("服务器出现错误并停止运行", "err", err)
		os.Exit(1)
	}
}

func run() error {
	//1.读取配置
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("加载配置失败: %w", err)
	}

	//2.初始化 logger
	log := logger.New(cfg.LogLevel)
	slog.SetDefault(log)

	//3.初始化 Redis 客户端
	redisClient := redisclient.New(cfg)

	//服务退出时关闭 Redis客户端，释放资源
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Warn("关闭 Redis 客户端失败", "err", err)
		}
	}()

	//4.验证 Redis 连接
	//为 ping 操作设置三秒超时
	pingCtx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)

	//仅在启用限流时检查 Redis 连接
	if cfg.RateLimitEnabled {
		err = redisClient.Ping(pingCtx).Err()
	}
	cancel()

	//Redis 连接检查只用于记录状态，不阻止服务启动
	if cfg.RateLimitEnabled {
		if err != nil {
			if cfg.RateLimitFailOpen {
				log.Warn(
					"Redis 连接失败，限流中间件将按 fail-open 策略放行请求",
					"err", err,
				)
			} else {
				log.Warn(
					"Redis 连接失败，限流中间件将按 fail-closed 策略拒绝请求",
					"err", err,
				)
			}
		} else {
			log.Info(
				"Redis 连接成功",
				"addr", cfg.RedisAddr,
				"db", cfg.RedisDB,
			)
		}
	}

	//5.输出一条结构化启动日志
	log.Info("服务器启动中",
		"service", "llm-agent-gateway",
		"env", cfg.AppEnv,
		"addr", cfg.HTTPAddr,
		"log_level", cfg.LogLevel,
		"provider", cfg.ModelProvider,
	)

	//6.根据配置创建 Provider
	provider, err := providerfactory.New(cfg)
	if err != nil {
		return fmt.Errorf("创建模型服务提供方失败: %w", err)
	}
	if cfg.BreakerEnabled {
		provider = providerbreaker.New(
			provider,
			providerbreaker.Policy{
				FailureThreshold: cfg.BreakerFailureThreshold,
				OpenDuration:     cfg.BreakerOpenTimeout,
			},
		)
	}

	//7.创建 Gateway，并注入 Provider
	retryPolicy := gateway.RetryPolicy{
		MaxAttempts: cfg.RetryMaxAttempts,
		BaseDelay:   cfg.RetryBaseDelay,
		MaxDelay:    cfg.RetryMaxDelay,
	}

	gw := gateway.New(
		provider,
		cfg.ModelTimeout,
		retryPolicy,
	)

	//8.配置 Chat 请求中间件：API Key认证和可选的 Redis限流

	//API Key认证始终开启
	chatMiddlewares := []func(http.Handler) http.Handler{
		middleware.APIKeyAuth(cfg.GatewayAPIKey),
	}

	//Redis限流根据配置决定是否开启
	if cfg.RateLimitEnabled {
		limiter, err := ratelimit.NewRedisLimiter(
			redisClient,
			cfg.RateLimitRequests,
			cfg.RateLimitWindow,
		)
		if err != nil {
			return fmt.Errorf("创建限流器失败: %w", err)
		}

		chatMiddlewares = append(
			chatMiddlewares,
			middleware.RateLimit(
				limiter,
				cfg.RateLimitFailOpen,
				log,
			),
		)
	}

	//9.创建 Router，并注入 Gateway 和中间件
	router := httpapi.NewRouter(gw, chatMiddlewares...)

	//为所有请求注入 Request ID
	handler := middleware.WithRequestID(log, router)

	//10.创建 HTTP Server
	server := &http.Server{
		Addr:    cfg.HTTPAddr,
		Handler: handler,

		// HTTP 超时配置
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       60 * time.Second,
	}

	//11.监听退出信号
	ctx, stop := signal.NotifyContext( //收到退出信号后，这个通道会被关闭，说明该开始关闭服务了
		context.Background(),
		os.Interrupt,    //通常对应终端里的 Ctrl+C
		syscall.SIGTERM, //常见的系统终止信号
	)
	defer stop() //停止监听信号，释放相关资源

	//12.在 goroutine 中启动 HTTP 服务
	serverErr := make(chan error, 1)

	go func() {
		log.Info("HTTP 服务器正在监听", "addr", server.Addr)
		//ListenAndServe() 是阻塞调用。如果直接在主 goroutine 中执行，程序就没有机会同时等待退出信号
		serverErr <- server.ListenAndServe()
	}()

	//13.主 goroutine 通过 select 等待服务异常退出，或者收到退出信号
	select {
	case err := <-serverErr:
		// HTTP 服务自行退出
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP 服务器故障: %w", err)
		}
		return nil

	case <-ctx.Done():
		// 收到退出信号
		log.Info("收到退出信号")
	}

	//14.有序关闭 HTTP 服务
	//设置最多等待10s的关闭等待时间，Shutdown 会停止接受新请求，并等待正在处理的请求结束；超过期限就会返回错误
	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error("优雅关闭失败", "err", err)

		//超时后尝试强制关闭
		if closeErr := server.Close(); closeErr != nil {
			log.Error("强制关闭失败", "err", closeErr)
		}
	}

	//15.等待 HTTP服务退出
	err = <-serverErr
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("HTTP 服务器在关闭期间发生故障: %w", err)
	}

	log.Info("服务器已关闭")
	return nil
}
