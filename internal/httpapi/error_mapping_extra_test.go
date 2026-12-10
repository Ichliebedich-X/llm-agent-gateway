package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-agent-gateway/internal/llm"
)

// errorChatGateway 用于稳定返回指定的普通调用错误
type errorChatGateway struct {
	err error
}

func (g errorChatGateway) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, g.err
}

// errorStreamGateway 用于稳定返回指定的流式初始化错误
type errorStreamGateway struct {
	err    error
	events <-chan llm.StreamEvent
}

func (g errorStreamGateway) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	return g.events, g.err
}

func errorMappingRequest() *http.Request {
	body := `{
		"model": "mock",
		"stream": false,
		"max_tokens": 128,
		"messages": [
			{"role": "user", "content": "错误映射测试"}
		]
	}`

	return httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(body),
	)
}

func assertHTTPErrorCode(
	t *testing.T,
	recorder *httptest.ResponseRecorder,
	wantStatus int,
	wantCode string,
) {
	t.Helper()

	if recorder.Code != wantStatus {
		t.Fatalf(
			"预期状态码 %d，实际为 %d: %s",
			wantStatus,
			recorder.Code,
			recorder.Body.String(),
		)
	}

	var response ErrorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	if response.Error.Code != wantCode {
		t.Fatalf(
			"预期错误码 %s，实际为 %s",
			wantCode,
			response.Error.Code,
		)
	}
}

// 测试公开 HTTP 接口无法稳定构造的错误分类
func TestChatHandlerErrorMappingWithoutApifox(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name: "provider unavailable",
			err: llm.NewProviderError(
				llm.ErrorCodeUnavailable,
				"模型服务暂时不可用",
				nil,
			),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "provider_unavailable",
		},
		{
			name: "provider timeout",
			err: llm.NewProviderError(
				llm.ErrorCodeTimeout,
				"模型请求超时",
				context.DeadlineExceeded,
			),
			wantStatus: http.StatusGatewayTimeout,
			wantCode:   "provider_timeout",
		},
		{
			name: "provider rate limited",
			err: llm.NewProviderError(
				llm.ErrorCodeRateLimited,
				"模型服务请求频率超限",
				nil,
			),
			wantStatus: http.StatusTooManyRequests,
			wantCode:   "provider_rate_limited",
		},
		{
			name: "known upstream error",
			err: llm.NewProviderError(
				llm.ErrorCodeUpstreamError,
				"模型服务返回异常",
				nil,
			),
			wantStatus: http.StatusBadGateway,
			wantCode:   "provider_error",
		},
		{
			// 错误来自 Provider，但 Code 是未来新增或无法识别的分类
			name: "unknown provider error",
			err: llm.NewProviderError(
				llm.ErrorCode("future_provider_error"),
				"未知 Provider 错误",
				nil,
			),
			wantStatus: http.StatusBadGateway,
			wantCode:   "provider_error",
		},
		{
			name: "circuit open",
			err: llm.NewProviderError(
				llm.ErrorCodeCircuitOpen,
				"模型服务已熔断",
				nil,
			),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "circuit_open",
		},
		{
			// 普通 error 不是 ProviderError，说明是网关内部错误
			name:       "unknown internal error",
			err:        errors.New("unexpected internal failure"),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := NewChatHandler(errorChatGateway{err: tt.err})
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, errorMappingRequest())

			assertHTTPErrorCode(
				t,
				recorder,
				tt.wantStatus,
				tt.wantCode,
			)
		})
	}
}

// 流式请求在开始前失败时，仍可以返回普通 HTTP 错误
func TestChatStreamInitializationErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name: "provider unavailable",
			err: llm.NewProviderError(
				llm.ErrorCodeUnavailable,
				"模型服务暂时不可用",
				nil,
			),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "provider_unavailable",
		},
		{
			name: "unknown provider error",
			err: llm.NewProviderError(
				llm.ErrorCode("future_provider_error"),
				"未知 Provider 错误",
				nil,
			),
			wantStatus: http.StatusBadGateway,
			wantCode:   "provider_error",
		},
		{
			name:       "unknown internal error",
			err:        errors.New("unexpected stream failure"),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			handleChatStream(
				recorder,
				request,
				errorStreamGateway{err: tt.err},
				llm.ChatRequest{},
			)

			assertHTTPErrorCode(
				t,
				recorder,
				tt.wantStatus,
				tt.wantCode,
			)
		})
	}
}

// SSE 已经开始后不能修改 HTTP 状态码，只能发送业务错误事件
func TestChatStreamStartedErrorUsesBusinessCode(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
	}{
		{
			name:     "unknown internal error after stream started",
			err:      errors.New("unexpected generation failure"),
			wantCode: "internal_error",
		},
		{
			name: "known upstream error after stream started",
			err: llm.NewProviderError(
				llm.ErrorCodeUpstreamError,
				"模型流式响应异常",
				nil,
			),
			wantCode: "provider_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := make(chan llm.StreamEvent, 1)
			events <- llm.StreamEvent{Err: tt.err}
			close(events)

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			handleChatStream(
				recorder,
				request,
				errorStreamGateway{events: events},
				llm.ChatRequest{},
			)

			// 流已经开始，所以 HTTP 状态仍是 200
			if recorder.Code != http.StatusOK {
				t.Fatalf(
					"流开始后预期状态码 200，实际为 %d",
					recorder.Code,
				)
			}

			body := recorder.Body.String()
			if !strings.Contains(body, "event: error") {
				t.Fatalf("预期收到 SSE 错误事件，实际响应为 %s", body)
			}
			if !strings.Contains(body, tt.wantCode) {
				t.Fatalf(
					"预期 SSE 业务错误码 %s，实际响应为 %s",
					tt.wantCode,
					body,
				)
			}
		})
	}
}

// 请求已经被取消时不应该再向连接写响应
func TestCanceledRequestDoesNotWriteResponse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	handler := NewChatHandler(errorChatGateway{
		err: context.Canceled,
	})

	recorder := httptest.NewRecorder()
	request := errorMappingRequest().WithContext(ctx)

	handler.ServeHTTP(recorder, request)

	if recorder.Body.Len() != 0 {
		t.Fatalf(
			"请求取消后不应写响应体，实际为 %q",
			recorder.Body.String(),
		)
	}
}
