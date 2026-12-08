package openaicompat

import (
	"errors"
	"net/http"
	"testing"

	"llm-agent-gateway/internal/llm"
)

// 验证 HTTP 状态码会转换成稳定的 Provider 错误分类和重试标记。
func TestClassifyHTTPError(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		wantCode  llm.ErrorCode
		retryable bool
	}{
		{name: "请求参数错误", status: http.StatusBadRequest, wantCode: llm.ErrorCodeInvalidRequest},
		{name: "鉴权失败", status: http.StatusUnauthorized, wantCode: llm.ErrorCodeAuthentication},
		{name: "请求限流", status: http.StatusTooManyRequests, wantCode: llm.ErrorCodeRateLimited, retryable: true},
		{name: "上游内部错误", status: http.StatusInternalServerError, wantCode: llm.ErrorCodeUpstreamError, retryable: true},
		{name: "上游网关错误", status: http.StatusBadGateway, wantCode: llm.ErrorCodeUnavailable, retryable: true},
		{name: "上游服务不可用", status: http.StatusServiceUnavailable, wantCode: llm.ErrorCodeUnavailable, retryable: true},
		{name: "上游超时", status: http.StatusGatewayTimeout, wantCode: llm.ErrorCodeUnavailable, retryable: true},
		{name: "未知状态", status: http.StatusTeapot, wantCode: llm.ErrorCodeUpstreamError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := classifyHTTPError(tt.status, errors.New("测试错误"))

			code, ok := llm.ErrorCodeOf(err)
			if !ok {
				t.Fatal("预期错误应被识别为 ProviderError")
			}
			if code != tt.wantCode {
				t.Fatalf("错误分类应为 %s，实际为 %s", tt.wantCode, code)
			}
			if err.Retryable != tt.retryable {
				t.Fatalf(
					"重试标记应为 %t，实际为 %t",
					tt.retryable,
					err.Retryable,
				)
			}
		})
	}
}
