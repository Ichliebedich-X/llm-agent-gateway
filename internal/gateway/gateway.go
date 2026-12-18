package gateway

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

// Gateway 负责模型调用的业务编排
type Gateway struct {
	//provider并不是某个具体的 MockProvider，而是一个接口类型
	//Gateway不需要知道底层用的是哪个模型
	provider llm.Provider

	modelTimeout time.Duration //整条模型调用链的总超时时间
	retryPolicy  RetryPolicy   //Gateway的重试策略
}

// New 创建 Gateway：Gateway 不负责自己创建 Mock，而是接收外部传入的 Provider
/*
依赖注入（Dependency Injection，DI）：
简单来说，就是一个模块需要什么依赖，由外部提供，而不是自己在内部创建
这样以后想换成 OpenAI Provider，只需要传入另一个实现接口的对象，不必修改 Gateway 的代码
*/
func New(
	provider llm.Provider,
	modelTimeout time.Duration,
	retryPolicy RetryPolicy,
) *Gateway {
	return &Gateway{
		provider:     provider,
		modelTimeout: modelTimeout,
		retryPolicy:  retryPolicy,
	}
}

// Chat 调用 Provider，完成一次普通模型对话
func (g *Gateway) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	//整条普通调用链只创建一个总超时上下文
	modelCtx, cancel := context.WithTimeout(ctx, g.modelTimeout)
	defer cancel()

	var lastErr error

	for attempt := 1; attempt <= g.retryPolicy.MaxAttempts; attempt++ {
		//请求已经取消或总时间已耗尽，不再调用 Provider
		if err := modelCtx.Err(); err != nil {
			return llm.ChatResponse{}, err
		}

		resp, err := g.provider.Chat(modelCtx, req)
		if err == nil {
			return resp, nil
		}

		lastErr = err

		//判断错误是否属于允许重试的 ProviderError
		var providerErr *llm.ProviderError
		if !errors.As(err, &providerErr) || providerErr == nil || !providerErr.Retryable {
			return llm.ChatResponse{}, lastErr
		}

		//已经达到最大重试次数
		if attempt == g.retryPolicy.MaxAttempts {
			return llm.ChatResponse{}, lastErr
		}

		//如果总超时已经耗尽，不再等待下一次重试
		if err := modelCtx.Err(); err != nil {
			return llm.ChatResponse{}, err
		}

		//attempt=1 对应第一次重试的等待时间
		delay := g.retryPolicy.delayWithJitter(attempt)
		slog.Warn(
			"模型调用失败，准备重试",
			"request_id", requestid.FromContext(modelCtx),
			"attempt", attempt,
			"max_attempts", g.retryPolicy.MaxAttempts,
			"error_code", providerErr.Code,
			"retryable", providerErr.Retryable,
			"delay", delay,
		)

		if err := waitForRetry(modelCtx, delay); err != nil {
			return llm.ChatResponse{}, err
		}
	}
	return llm.ChatResponse{}, lastErr
}

// ChatStream 调用 Provider，完成一次流式模型对话
/*
在流式响应正式启动之前，允许进行有限重试
一旦 Provider 成功返回 channel，Gateway 就不再重试
后续流式事件由转发协程持续传递给 Handler
*/
func (g *Gateway) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	//整条流式调用链只创建一个总超时上下文
	modelCtx, cancel := context.WithTimeout(ctx, g.modelTimeout)

	var lastErr error

	for attempt := 1; attempt <= g.retryPolicy.MaxAttempts; attempt++ {
		if err := modelCtx.Err(); err != nil {
			cancel()
			return nil, err
		}

		events, err := g.provider.ChatStream(modelCtx, req)

		// Provider 已经成功启动流式响应
		if err == nil {
			// 防止 Provider 违反接口约定，返回 nil channel
			if events == nil {
				cancel()
				return nil, errors.New("模型服务返回了空的流式数据channel")
			}

			// 不能在这里 cancel
			// 总 Context 必须一直存活到流式响应结束
			return forwardStream(ctx, modelCtx, cancel, events), nil
		}

		lastErr = err

		// 只有明确允许重试的 ProviderError 才能重试
		var providerErr *llm.ProviderError
		if !errors.As(err, &providerErr) ||
			providerErr == nil ||
			!providerErr.Retryable {
			cancel()
			return nil, lastErr
		}

		// 已经达到最大尝试次数
		if attempt == g.retryPolicy.MaxAttempts {
			cancel()
			return nil, lastErr
		}

		// 总超时已经耗尽，不再发起下一次请求
		if err := modelCtx.Err(); err != nil {
			cancel()
			return nil, err
		}

		delay := g.retryPolicy.delayWithJitter(attempt)
		slog.Warn(
			"流式模型调用初始化失败，准备重试",
			"request_id", requestid.FromContext(modelCtx),
			"attempt", attempt,
			"max_attempts", g.retryPolicy.MaxAttempts,
			"error_code", providerErr.Code,
			"retryable", providerErr.Retryable,
			"delay", delay,
		)

		if err := waitForRetry(modelCtx, delay); err != nil {
			cancel()
			return nil, err
		}
	}

	cancel()
	return nil, lastErr
}

// forwardStream 将 Provider 的事件转发给 Gateway 的调用方
/*
负责管理流式请求的 Context 生命周期：
1. Done 或 Err 是终止事件；没有终止事件就关闭 channel 属于异常
2. 客户端取消请求后停止转发
3. Gateway 总超时耗尽时，发送一个超时事件
4. 转发结束后取消总 Context
*/
func forwardStream(
	parentCtx context.Context,
	modelCtx context.Context,
	cancel context.CancelFunc,
	source <-chan llm.StreamEvent,
) <-chan llm.StreamEvent {
	output := make(chan llm.StreamEvent, 1)

	go func() {
		defer close(output)
		defer cancel()

		// 流已经启动，不能再重试
		// 总超时耗尽时，通过 StreamEvent.Err 通知 Handler
		sendTimeoutEvent := func() {
			if !errors.Is(modelCtx.Err(), context.DeadlineExceeded) {
				return
			}

			// 如果是客户端主动取消，不需要再发送超时事件
			if parentCtx.Err() != nil {
				return
			}

			event := llm.StreamEvent{
				Err: llm.NewProviderError(
					llm.ErrorCodeTimeout,
					"模型流式请求总超时",
					modelCtx.Err(),
				),
			}

			select {
			case output <- event:
			case <-parentCtx.Done():
			}
		}

		for {
			// 优先检查 Context 状态
			if modelCtx.Err() != nil {
				sendTimeoutEvent()
				return
			}

			select {
			case <-parentCtx.Done():
				// 客户端取消请求
				return

			case <-modelCtx.Done():
				sendTimeoutEvent()
				return

			case event, ok := <-source:
				if !ok {
					// 没有终止事件就关闭 channel，不能视为生成成功
					if modelCtx.Err() != nil {
						sendTimeoutEvent()
					} else if parentCtx.Err() == nil {
						select {
						case output <- llm.StreamEvent{Err: llm.NewProviderError(
							llm.ErrorCodeUpstreamError, "模型流式响应意外结束", nil,
						)}:
						case <-parentCtx.Done():
						case <-modelCtx.Done():
							sendTimeoutEvent()
						}
					}
					return
				}

				// 将事件转发给 Handler
				select {
				case output <- event:
					if event.Done || event.Err != nil {
						return
					}
				case <-parentCtx.Done():
					return
				case <-modelCtx.Done():
					sendTimeoutEvent()
					return
				}
			}
		}
	}()

	return output
}
