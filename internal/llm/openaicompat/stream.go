package openaicompat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"llm-agent-gateway/internal/llm"
)

// ChatStream 向上游模型发起流式请求，并持续返回模型生成的事件
func (p *Provider) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (result <-chan llm.StreamEvent, err error) {
	start := time.Now()
	defer func() {
		logProviderResult(ctx, "chat_stream", req.Model, start, err)
	}()
	// 为本次流式请求设置超时时间
	streamCtx, cancel := context.WithTimeout(ctx, p.timeout)

	upstreamReq := chatCompletionRequest{
		Model:     req.Model,
		MaxTokens: req.MaxTokens,
		Stream:    true,
	}

	for _, msg := range req.Messages {
		upstreamReq.Messages = append(upstreamReq.Messages, chatMessage{
			Role:    string(msg.Role),
			Content: msg.Content,
		})
	}

	// 将请求结构转换成 JSON
	body, err := json.Marshal(upstreamReq)
	if err != nil {
		cancel()
		// 流式请求在启动前失败时，仍应由 Provider 层给出明确的上游错误分类
		return nil, llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"序列化上游流式请求失败",
			err,
		)
	}

	// 创建带有超时控制的 HTTP 请求
	httpReq, err := http.NewRequestWithContext(
		streamCtx,
		http.MethodPost,
		p.baseURL+"/chat/completions",
		bytes.NewReader(body),
	)
	if err != nil {
		cancel()
		// 创建流式上游请求失败不能作为未分类 error 返回给 Handler
		return nil, llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"创建上游流式请求失败",
			err,
		)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpReq.Header.Set("Accept", "text/event-stream")

	// 发起 HTTP 请求
	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		// 先获取原始 Context 状态，再执行 cancel
		ctxErr := streamCtx.Err()

		cancel()

		if errors.Is(ctxErr, context.DeadlineExceeded) {
			//Provider：timeout
			//Retryable：true（Gateway 仍有剩余请求预算时才考虑重试）
			return nil, llm.NewRetryableProviderError(
				llm.ErrorCodeTimeout,
				"模型流式请求超时",
				err,
			)
		}

		if errors.Is(ctxErr, context.Canceled) {
			//Provider：canceled
			//Retryable：false不重试
			return nil, llm.NewProviderError(
				llm.ErrorCodeCanceled,
				"模型流式请求已取消",
				err,
			)
		}

		//Provider：unavailable
		//Retryable：true
		return nil, llm.NewRetryableProviderError(
			llm.ErrorCodeUnavailable,
			"无法连接模型服务",
			err,
		)
	}

	// 流式响应尚未开始时，如果上游返回错误，
	// 直接返回普通错误，由调用方处理
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		upstreamErr := readUpstreamError(httpResp)
		httpResp.Body.Close()
		cancel()
		return nil, upstreamErr
	}

	// 创建事件 channel
	events := make(chan llm.StreamEvent)

	// 在后台持续读取上游 SSE 数据
	go func() {
		defer close(events)
		defer cancel()
		defer httpResp.Body.Close()

		scanner := bufio.NewScanner(httpResp.Body)

		// 增大 Scanner 的缓冲区，避免较长的数据行触发错误
		scanner.Buffer(
			make([]byte, 64*1024),
			1024*1024,
		)

		done := false

		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())

			// 忽略空行和 SSE 注释
			if line == "" || strings.HasPrefix(line, ":") {
				continue
			}

			// 只处理 data: 开头的数据行
			if !strings.HasPrefix(line, "data:") {
				continue
			}

			data := strings.TrimSpace(
				strings.TrimPrefix(line, "data:"),
			)

			// [DONE] 表示上游生成结束
			if data == "[DONE]" {
				sendStreamEvent(streamCtx, events, llm.StreamEvent{
					Done: true,
				})
				done = true
				return
			}

			// 将 SSE 数据解析成流式响应结构
			var chunk chatCompletionChunk
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				sendStreamEvent(streamCtx, events, llm.StreamEvent{
					Err: llm.NewProviderError(
						llm.ErrorCodeUpstreamError,
						"解析模型流式响应失败",
						err,
					),
				})
				return
			}

			// 如果上游提供了 Token 用量，则转换成内部结构
			if chunk.Usage != nil {
				usage := llm.Usage{
					InputTokens:  chunk.Usage.PromptTokens,
					OutputTokens: chunk.Usage.CompletionTokens,
					TotalTokens:  chunk.Usage.TotalTokens,
				}

				if !sendStreamEvent(streamCtx, events, llm.StreamEvent{
					Usage: &usage,
				}) {
					return
				}
			}

			// 提取每个候选结果中的增量文本
			for _, choice := range chunk.Choices {
				if choice.Delta.Content == "" {
					continue
				}

				if !sendStreamEvent(streamCtx, events, llm.StreamEvent{
					Delta: choice.Delta.Content,
				}) {
					return
				}
			}
		}

		// Scanner 读取过程中发生错误
		if err := scanner.Err(); err != nil {
			if errors.Is(streamCtx.Err(), context.DeadlineExceeded) {
				sendStreamEvent(streamCtx, events, llm.StreamEvent{
					Err: llm.NewProviderError(
						llm.ErrorCodeTimeout,
						"模型流式请求超时",
						err,
					),
				})
				return
			}

			if errors.Is(streamCtx.Err(), context.Canceled) {
				sendStreamEvent(streamCtx, events, llm.StreamEvent{
					Err: llm.NewProviderError(
						llm.ErrorCodeCanceled,
						"模型流式请求已取消",
						err,
					),
				})
				return
			}

			sendStreamEvent(streamCtx, events, llm.StreamEvent{
				Err: llm.NewProviderError(
					llm.ErrorCodeUpstreamError,
					"读取模型流式响应失败",
					err,
				),
			})
			return
		}

		// 上游没有发送 [DONE] 就结束了响应
		if !done && streamCtx.Err() == nil {
			sendStreamEvent(streamCtx, events, llm.StreamEvent{
				Err: llm.NewProviderError(
					llm.ErrorCodeUpstreamError,
					"模型流式响应意外结束",
					nil,
				),
			})
		}
	}()

	return events, nil
}

// sendStreamEvent 负责向 channel 发送事件，同时监听请求取消信号
func sendStreamEvent(
	ctx context.Context,
	events chan<- llm.StreamEvent,
	event llm.StreamEvent,
) bool {
	select {
	case events <- event:
		return true
	case <-ctx.Done():
		return false
	}
}
