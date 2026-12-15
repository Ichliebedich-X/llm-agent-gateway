package requestid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
)

type contextKey struct{}

// WithContext 把 request_id 放入请求上下文，供后续 Handler 和 Gateway 读取
func WithContext(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, contextKey{}, requestID)
}

// FromContext 读取当前请求的 request_id，不存在时返回空字符串
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}

	requestID, _ := ctx.Value(contextKey{}).(string)
	return requestID
}

// Generate 使用加密随机数生成新的 request_id
func Generate() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return hex.EncodeToString(random), nil
}
