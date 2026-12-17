package middleware

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"llm-agent-gateway/internal/ratelimit"
	"llm-agent-gateway/internal/requestid"
)

// RateLimit 在进入 Chat Handler 前执行固定窗口限流
func RateLimit(
	limiter ratelimit.Limiter,
	failOpen bool,
	logger *slog.Logger,
) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiKey := APIKeyFromContext(r.Context())
			if apiKey == "" || limiter == nil {
				writeMiddlewareError(
					w,
					http.StatusUnauthorized,
					"invalid_api_key",
					"API Key 无效",
				)
				return
			}

			decision, err := limiter.Allow(r.Context(), apiKey)
			if err != nil {
				if failOpen {
					logger.Warn(
						"限流器不可用，按配置放行",
						"request_id", requestid.FromContext(r.Context()),
						"error_code", "rate_limiter_unavailable",
						"err", err,
					)
					next.ServeHTTP(w, r)
					return
				}

				logger.Error(
					"限流器不可用",
					"request_id", requestid.FromContext(r.Context()),
					"error_code", "rate_limiter_unavailable",
					"err", err,
				)
				writeMiddlewareError(
					w,
					http.StatusServiceUnavailable,
					"rate_limiter_unavailable",
					"限流服务暂时不可用",
				)
				return
			}

			resetSeconds := int(math.Ceil(decision.ResetAfter.Seconds()))
			if resetSeconds < 0 {
				resetSeconds = 0
			}
			w.Header().Set(
				"X-RateLimit-Limit",
				strconv.Itoa(decision.Limit),
			)
			w.Header().Set(
				"X-RateLimit-Remaining",
				strconv.Itoa(decision.Remaining),
			)
			w.Header().Set(
				"X-RateLimit-Reset",
				strconv.Itoa(resetSeconds),
			)

			if !decision.Allowed {
				retryAfter := resetSeconds
				if retryAfter < 1 {
					retryAfter = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				writeMiddlewareError(
					w,
					http.StatusTooManyRequests,
					"rate_limited",
					"请求频率超过限制，请稍后再试",
				)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
