package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

const (
	maxRequestBodySize = 1 << 20 // 2^20 = 1048576Bytes = 1 MB
	maxTokensLimit     = 4096
)

// ChatMessage 表示 HTTP 请求中的一条消息
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatCompletionRequest 表示客户端发起聊天请求时提交的数据
type ChatCompletionRequest struct {
	Model     string        `json:"model"`
	Messages  []ChatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
	Stream    bool          `json:"stream"` //通过 stream 字段选择响应方式：普通/流式
}

// ChatCompletionResponse 表示聊天接口返回给客户端的数据
type ChatCompletionResponse struct {
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Content  string    `json:"content"`
	Usage    HTTPUsage `json:"usage"`
}

// HTTPUsage 表示本次请求的 Token 用量
type HTTPUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// ErrorResponse 表示统一的错误响应
type ErrorResponse struct {
	Error APIError `json:"error"`
}

// APIError 表示具体的错误信息
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ChatGateway 普通聊天调用能力
type ChatGateway interface {
	Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error)
}

// StreamChatGateway 流式聊天调用能力
type StreamChatGateway interface {
	ChatStream(
		ctx context.Context,
		req llm.ChatRequest,
	) (<-chan llm.StreamEvent, error)
}

// providerErrorInfo 表示 HTTP层对 Provider 错误的处理结果
type providerErrorInfo struct {
	StatusCode int
	Code       string
	Message    string
	Canceled   bool
}

// classifyProviderError 将 Provider 错误分类为 HTTP 状态码和对外业务的错误码
func classifyProviderError(err error) providerErrorInfo {
	//优先识别取消：客户端断开或者请求被主动取消时不再写响应
	if errors.Is(err, context.Canceled) {
		return providerErrorInfo{Canceled: true}
	}

	code, isProviderError := llm.ErrorCodeOf(err)
	if !isProviderError {
		// 兼容尚未包装成 ProviderError 的上下文超时错误
		if errors.Is(err, context.DeadlineExceeded) {
			code = llm.ErrorCodeTimeout
		} else {
			// 普通 error 不等于 Provider 故障，按内部错误处理
			return providerErrorInfo{
				StatusCode: http.StatusInternalServerError,
				Code:       "internal_error",
				Message:    "内部服务错误",
			}
		}
	}

	switch code {
	case llm.ErrorCodeInvalidRequest:
		return providerErrorInfo{
			StatusCode: http.StatusBadRequest,
			Code:       "invalid_request",
			Message:    "模型服务拒绝了当前请求",
		}
	case llm.ErrorCodeAuthentication:
		return providerErrorInfo{
			StatusCode: http.StatusServiceUnavailable,
			Code:       "provider_authentication_failed",
			Message:    "模型服务认证失败",
		}
	case llm.ErrorCodeRateLimited:
		return providerErrorInfo{
			StatusCode: http.StatusTooManyRequests,
			Code:       "provider_rate_limited",
			Message:    "模型服务请求频率超出限制",
		}
	case llm.ErrorCodeTimeout:
		return providerErrorInfo{
			StatusCode: http.StatusGatewayTimeout,
			Code:       "provider_timeout",
			Message:    "模型服务请求超时",
		}
	case llm.ErrorCodeUnavailable:
		return providerErrorInfo{
			StatusCode: http.StatusServiceUnavailable,
			Code:       "provider_unavailable",
			Message:    "模型服务暂时不可用",
		}
	case llm.ErrorCodeCircuitOpen:
		return providerErrorInfo{
			StatusCode: http.StatusServiceUnavailable,
			Code:       "circuit_open",
			Message:    "模型服务已熔断，请稍后再试",
		}
	case llm.ErrorCodeCanceled:
		return providerErrorInfo{Canceled: true}
	case llm.ErrorCodeUpstreamError:
		return providerErrorInfo{
			StatusCode: http.StatusBadGateway,
			Code:       "provider_error",
			Message:    "模型服务返回异常",
		}
	default:
		// 能识别为 ProviderError 但没有对应业务码时，按未知 Provider 错误处理
		return providerErrorInfo{
			StatusCode: http.StatusBadGateway,
			Code:       "provider_error",
			Message:    "模型服务返回异常",
		}
	}
}

// classifyRequestProviderError 同时检查 HTTP 请求自身是否已经被取消
func classifyRequestProviderError(r *http.Request, err error) providerErrorInfo {
	if errors.Is(r.Context().Err(), context.Canceled) {
		return providerErrorInfo{Canceled: true}
	}
	return classifyProviderError(err)
}

// writeProviderError 将 Provider 错误转换为统一 JSON 错误响应
// 返回 false 表示请求已取消，不应该再写入响应
func writeProviderError(w http.ResponseWriter, r *http.Request, err error) bool {
	info := classifyRequestProviderError(r, err)
	if info.Canceled {
		return false
	}

	writeError(w, info.StatusCode, info.Code, info.Message)
	return true
}

// NewChatHandler 创建聊天接口 Handler
func NewChatHandler(gw ChatGateway) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed,
				"method_not_allowed",
				"仅允许 POST 请求",
			)
			return
		}

		// 限制客户端最多只能提交 1MB的请求 Body,避免内存损耗
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)

		var input ChatCompletionRequest

		//限制未知字段，返回解析错误
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		if err := decoder.Decode(&input); err != nil {
			var maxBytesErr *http.MaxBytesError

			if errors.As(err, &maxBytesErr) {
				writeError(
					w,
					http.StatusRequestEntityTooLarge,
					"request_too_large",
					"请求体过大",
				)
				return
			}

			writeError(
				w,
				http.StatusBadRequest,
				"invalid_json",
				"请求体不是合法 JSON",
			)
			return
		}

		// 确保请求 Body 中只有一个 JSON 对象
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大")
				return
			}
			writeError(w, http.StatusBadRequest,
				"invalid_json",
				"请求体只能包含一个 JSON 对象",
			)
			return
		}

		// 校验模型名称
		if strings.TrimSpace(input.Model) == "" {
			writeError(w, http.StatusBadRequest,
				"invalid_request",
				"模型名称不能为空",
			)
			return
		}

		// 校验消息数组
		if len(input.Messages) == 0 {
			writeError(w, http.StatusBadRequest,
				"invalid_request",
				"消息列表不能为空",
			)
			return
		}

		// 校验 max_tokens
		if input.MaxTokens <= 0 || input.MaxTokens > maxTokensLimit {
			writeError(w, http.StatusBadRequest,
				"invalid_request",
				"max_tokens 必须在 1 到 4096 之间",
			)
			return
		}

		// 将 HTTP 消息转换成内部消息
		messages := make([]llm.Message, 0, len(input.Messages))

		for _, msg := range input.Messages {
			role := llm.MessageRole(msg.Role)

			switch role {
			case llm.RoleSystem, llm.RoleUser,
				llm.RoleAssistant, llm.RoleTool:
			default:
				writeError(w, http.StatusBadRequest,
					"invalid_request",
					"消息角色不合法",
				)
				return
			}

			if strings.TrimSpace(msg.Content) == "" {
				writeError(w, http.StatusBadRequest,
					"invalid_request",
					"消息内容不能为空",
				)
				return
			}

			messages = append(messages, llm.Message{
				Role:    role,
				Content: msg.Content,
			})
		}

		// 构造内部业务请求
		req := llm.ChatRequest{
			Model:     input.Model,
			Messages:  messages,
			MaxTokens: input.MaxTokens,
		}

		// 调用 Gateway 分流判断：
		//1.流式调用
		if input.Stream {
			streamGW, ok := gw.(StreamChatGateway)
			if !ok {
				writeError(
					w,
					http.StatusNotImplemented,
					"stream_not_supported",
					"当前服务不支持流式响应",
				)
				return
			}

			handleChatStream(w, r, streamGW, req)
			return
		}

		//2.普通调用：统一交给分类函数判断超时、鉴权失败等情况
		resp, err := gw.Chat(r.Context(), req)
		if err != nil {
			errorCode := "internal_error"
			if code, ok := llm.ErrorCodeOf(err); ok {
				errorCode = string(code)
			}
			slog.Error(
				"聊天网关调用失败",
				"request_id", requestid.FromContext(r.Context()),
				"error_code", errorCode,
				"err", err,
			)
			writeProviderError(w, r, err)
			return
		}

		// 将内部响应转换为 HTTP 响应
		output := ChatCompletionResponse{
			Provider: resp.Provider,
			Model:    resp.Model,
			Content:  resp.Content,
			Usage: HTTPUsage{
				InputTokens:  resp.Usage.InputTokens,
				OutputTokens: resp.Usage.OutputTokens,
			},
		}

		writeJSON(w, http.StatusOK, output)
	})
}
