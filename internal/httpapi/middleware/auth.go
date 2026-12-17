package middleware

import (
	"context"
	"crypto/subtle"
	"net/http"
)

type apiKeyContextKey struct{}

// WithAPIKey 保存鉴权通过后的客户端 API Key，供限流器读取
func WithAPIKey(ctx context.Context, apiKey string) context.Context {
	return context.WithValue(ctx, apiKeyContextKey{}, apiKey)
}

// APIKeyFromContext 返回鉴权通过后的客户端 API Key
func APIKeyFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	apiKey, _ := ctx.Value(apiKeyContextKey{}).(string)
	return apiKey
}

// APIKeyAuth 验证客户端提交的 API Key
func APIKeyAuth(expectedKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			providedKey := r.Header.Get("X-API-Key")
			if providedKey == "" ||
				subtle.ConstantTimeCompare(
					[]byte(providedKey),
					[]byte(expectedKey),
				) != 1 {
				writeMiddlewareError(
					w,
					http.StatusUnauthorized,
					"invalid_api_key",
					"API Key 无效",
				)
				return
			}

			next.ServeHTTP(
				w,
				r.WithContext(WithAPIKey(r.Context(), providedKey)),
			)
		})
	}
}
