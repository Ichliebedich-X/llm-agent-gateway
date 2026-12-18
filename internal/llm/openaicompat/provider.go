package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

const (
	maxErrorBodySize = 4 * 1024
	providerName     = "openaicompat"
)

// Provider 实现 OpenAI-compatible 协议的普通和流式聊天调用
type Provider struct {
	baseURL string
	apiKey  string
	timeout time.Duration
	client  *http.Client
}

// New 创建真实 Provider。API Key 只保存在内存中，不写日志
func New(baseURL, apiKey string, timeout time.Duration) *Provider {
	return &Provider{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		timeout: timeout,
		client:  &http.Client{},
	}
}

func (p *Provider) Name() string {
	return providerName
}

// logProviderResult 记录 Provider 调用结果，不记录 API Key、Prompt 或上游原始错误体。
func logProviderResult(
	ctx context.Context,
	operation string,
	model string,
	start time.Time,
	err error,
) {
	attrs := []any{
		"request_id", requestid.FromContext(ctx),
		"provider", providerName,
		"operation", operation,
		"model", model,
		"duration_ms", time.Since(start).Milliseconds(),
	}

	if err == nil {
		slog.Info("模型服务调用成功", attrs...)
		return
	}

	errorCode := "unknown"
	if code, ok := llm.ErrorCodeOf(err); ok {
		errorCode = string(code)
	}
	attrs = append(attrs, "error_code", errorCode)
	slog.Warn("模型服务调用失败", attrs...)
}

// Chat暂时负责普通的非流式模式调用
func (p *Provider) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (result llm.ChatResponse, err error) {
	start := time.Now()
	defer func() {
		logProviderResult(ctx, "chat", req.Model, start, err)
	}()

	//1.为本次请求设置超过时间
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	//2.将内部请求转换成为上游 api 请求
	upstreamReq := chatCompletionRequest{
		Model:     req.Model,
		MaxTokens: req.MaxTokens,
		Stream:    false,
	}

	for _, msg := range req.Messages {
		upstreamReq.Messages = append(upstreamReq.Messages, chatMessage{
			Role:    string(msg.Role),
			Content: msg.Content,
		})
	}

	//3.序列化请求体
	body, err := json.Marshal(upstreamReq)
	if err != nil {
		// Provider 适配层内部失败属于上游调用错误，不能交给 Handler 误判为内部 500
		return result, llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"序列化上游请求失败",
			err,
		)
	}

	//4.创建 HTTP 请求
	httpReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		p.baseURL+"/chat/completions",
		bytes.NewReader(body),
	)
	if err != nil {
		// 创建上游 HTTP 请求失败同样属于 Provider 适配错误
		return result, llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"创建上游请求失败",
			err,
		)
	}

	//5.设置请求头
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

	//6.发送请求
	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return result, llm.NewRetryableProviderError(
				llm.ErrorCodeTimeout,
				"模型请求超时",
				err,
			)
		}

		if errors.Is(ctx.Err(), context.Canceled) {
			return result, llm.NewProviderError(
				llm.ErrorCodeCanceled,
				"模型请求已取消",
				err,
			)
		}

		return result, llm.NewRetryableProviderError(
			llm.ErrorCodeUnavailable,
			"无法连接模型服务",
			err,
		)
	}
	defer httpResp.Body.Close()

	//7.处理上游非 2xx 响应
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return result, readUpstreamError(httpResp)
	}

	// 8. 解析上游响应
	var upstreamResp chatCompletionResponse
	if err := json.NewDecoder(httpResp.Body).Decode(&upstreamResp); err != nil {
		// HTTP 响应头已收到，不代表响应体不会超时。
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// 已开始读取模型结果，不自动重放请求，避免重复调用或计费。
			return result, llm.NewProviderError(llm.ErrorCodeTimeout, "模型请求超时", err)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return result, llm.NewProviderError(llm.ErrorCodeCanceled, "模型请求已取消", err)
		}
		return result, llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"无法解析模型服务响应",
			err,
		)
	}

	// 9. 检查是否存在有效的模型回答
	if len(upstreamResp.Choices) == 0 ||
		upstreamResp.Choices[0].Message == nil {
		return result, llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"模型服务未返回有效回答",
			nil,
		)
	}

	// 10. 转换成项目内部响应格式
	result = llm.ChatResponse{
		Provider: p.Name(),
		Model:    upstreamResp.Model,
		Content:  upstreamResp.Choices[0].Message.Content,
	}

	if upstreamResp.Usage != nil {
		result.Usage = llm.Usage{
			InputTokens:  upstreamResp.Usage.PromptTokens,
			OutputTokens: upstreamResp.Usage.CompletionTokens,
			TotalTokens:  upstreamResp.Usage.TotalTokens,
		}
	}

	return result, nil
}

// readUpstreamError 有限制地读取上游错误响应体，
// 但不把原始响应内容放进返回给调用方的错误信息
func readUpstreamError(resp *http.Response) *llm.ProviderError {
	body, readErr := io.ReadAll(
		io.LimitReader(resp.Body, maxErrorBodySize),
	)

	// 只保留状态码和读取情况，不保留可能包含敏感信息的原始响应内容
	internalErr := fmt.Errorf(
		"上游返回 HTTP %d；已读取错误响应体 %d 字节",
		resp.StatusCode,
		len(body),
	)

	if readErr != nil {
		internalErr = fmt.Errorf("%w；读取错误响应体失败: %v", internalErr, readErr)
	}

	return classifyHTTPError(resp.StatusCode, internalErr)
}

// classifyHTTPError 根据上游 HTTP 状态码转换成统一错误类型
// 重试：429、500、502、503、504；其他不重试
func classifyHTTPError(statusCode int, cause error) *llm.ProviderError {
	switch statusCode {
	case http.StatusBadRequest:
		//HTTP：400
		//Provider：invalid_request
		//Retryable：false不重试
		return llm.NewProviderError(
			llm.ErrorCodeInvalidRequest,
			"模型服务拒绝了请求",
			cause,
		)

	case http.StatusUnauthorized, http.StatusForbidden:
		//HTTP：401、403
		//Provider：authentication
		//Retryable：false不重试
		return llm.NewProviderError(
			llm.ErrorCodeAuthentication,
			"模型服务认证失败",
			cause,
		)

	case http.StatusTooManyRequests:
		//HTTP：429
		//Provider：rate_limited
		//Retryable：true重试
		return llm.NewRetryableProviderError(
			llm.ErrorCodeRateLimited,
			"模型服务请求频率超限",
			cause,
		)

	case http.StatusInternalServerError:
		//HTTP：500
		//Provider：upstream_error
		//Retryable：true重试
		return llm.NewRetryableProviderError(
			llm.ErrorCodeUpstreamError,
			"模型服务发生内部错误",
			cause,
		)

	case http.StatusGatewayTimeout:
		// 上游明确返回 504，统一为超时，而不是不可用。
		return llm.NewRetryableProviderError(llm.ErrorCodeTimeout, "模型服务请求超时", cause)

	case http.StatusBadGateway,
		http.StatusServiceUnavailable:
		//HTTP：502、503
		//Provider：unavailable
		//Retryable：true重试
		return llm.NewRetryableProviderError(
			llm.ErrorCodeUnavailable,
			"模型服务暂时不可用",
			cause,
		)

	default:
		return llm.NewProviderError(
			//HTTP：其他 5xx、其他非 2xx
			//Provider：upstream_error
			//Retryable：false不重试
			llm.ErrorCodeUpstreamError,
			"模型服务返回异常状态码",
			cause,
		)
	}
}
