package gateway

import (
	"context"
	"errors"
	"time"

	"llm-agent-gateway/internal/llm"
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

// Chat 调用 Provider，完成一次模型对话
func (g *Gateway) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	//整条模型调用链只创建一个总超时上下文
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

		if err := waitForRetry(modelCtx, delay); err != nil {
			return llm.ChatResponse{}, err
		}
	}
	return llm.ChatResponse{}, lastErr
}

// ChatStream 将流调用转发给 Provider
func (g *Gateway) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	return g.provider.ChatStream(ctx, req)
}
