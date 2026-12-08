package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
)

// fakeProvider 是测试专用的 Provider
// 可以控制每次 Chat 调用的返回结果，并记录调用次数
/*
MockProvider 是项目中的模拟模型实现，可以在开发和演示时使用
fakeProvider 是测试专用的假实现，方便人为控制返回结果和错误
*/
type fakeProvider struct {
	response llm.ChatResponse
	err      error

	called    bool
	callCount int

	// chatFunc 允许测试自定义每次调用的行为
	chatFunc func(context.Context, llm.ChatRequest) (llm.ChatResponse, error)
}

func (f *fakeProvider) Name() string {
	return "fake"
}

func (f *fakeProvider) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	f.called = true
	f.callCount++

	if f.chatFunc != nil {
		return f.chatFunc(ctx, req)
	}

	return f.response, f.err
}

func (f *fakeProvider) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	events := make(chan llm.StreamEvent)
	close(events)

	return events, nil
}

// newTestGateway 创建测试用 Gateway
func newTestGateway(provider llm.Provider, maxAttempts int) *Gateway {
	return New(
		provider,
		time.Second,
		RetryPolicy{
			MaxAttempts: maxAttempts,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		},
	)
}

// TestGatewayChat 测试普通 Chat 正常返回
func TestGatewayChat(t *testing.T) {
	// 准备假 Provider
	fake := &fakeProvider{
		response: llm.ChatResponse{
			Content:  "测试回答",
			Provider: "fake",
			Model:    "test-model",
		},
	}

	// 创建 Gateway
	gw := newTestGateway(fake, 1)

	// 发起请求
	req := llm.ChatRequest{
		Model: "test-model",
		Messages: []llm.Message{
			{
				Role:    llm.RoleUser,
				Content: "你好",
			},
		},
	}

	resp, err := gw.Chat(context.Background(), req)

	// 检查错误
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 检查是否调用了 Provider
	if !fake.called {
		t.Fatal("expected provider to be called")
	}

	// 检查响应
	if fake.callCount != 1 {
		t.Fatalf("expected 1 provider call, got %d", fake.callCount)
	}

	if resp.Content != "测试回答" {
		t.Errorf("expected 测试回答, got %s", resp.Content)
	}

	if resp.Provider != "fake" {
		t.Errorf("expected fake, got %s", resp.Provider)
	}
}

// TestGatewayProviderError 测试普通 Provider 错误直接返回，不进行重试。
func TestGatewayProviderError(t *testing.T) {
	expectedErr := errors.New("provider failed")

	fake := &fakeProvider{
		err: expectedErr,
	}

	gw := newTestGateway(fake, 3)

	_, err := gw.Chat(context.Background(), llm.ChatRequest{})

	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected provider error, got %v", err)
	}

	if fake.callCount != 1 {
		t.Fatalf("expected 1 provider call, got %d", fake.callCount)
	}
}

// TestGatewayChatRetrySuccess 测试第一次调用失败，重试后成功。
func TestGatewayChatRetrySuccess(t *testing.T) {
	fake := &fakeProvider{}

	fake.chatFunc = func(
		ctx context.Context,
		req llm.ChatRequest,
	) (llm.ChatResponse, error) {
		if fake.callCount == 1 {
			return llm.ChatResponse{}, llm.NewRetryableProviderError(
				llm.ErrorCodeUnavailable,
				"模型服务暂时不可用",
				errors.New("temporary failure"),
			)
		}

		return llm.ChatResponse{
			Content:  "重试成功",
			Provider: "fake",
			Model:    "test-model",
		}, nil
	}

	gw := newTestGateway(fake, 3)

	resp, err := gw.Chat(context.Background(), llm.ChatRequest{})

	if err != nil {
		t.Fatalf("expected retry success, got error: %v", err)
	}

	if fake.callCount != 2 {
		t.Fatalf("expected 2 provider calls, got %d", fake.callCount)
	}

	if resp.Content != "重试成功" {
		t.Errorf("expected 重试成功, got %s", resp.Content)
	}
}

// TestGatewayChatMaxAttempts 测试达到最大尝试次数后停止重试。
func TestGatewayChatMaxAttempts(t *testing.T) {
	fake := &fakeProvider{
		err: llm.NewRetryableProviderError(
			llm.ErrorCodeUnavailable,
			"模型服务暂时不可用",
			errors.New("temporary failure"),
		),
	}

	const maxAttempts = 3

	gw := newTestGateway(fake, maxAttempts)

	_, err := gw.Chat(context.Background(), llm.ChatRequest{})

	if err == nil {
		t.Fatal("expected error after max attempts")
	}

	if fake.callCount != maxAttempts {
		t.Fatalf(
			"expected %d provider calls, got %d",
			maxAttempts,
			fake.callCount,
		)
	}
}

// TestGatewayChatNonRetryableError 测试不可重试错误只调用一次 Provider。
func TestGatewayChatNonRetryableError(t *testing.T) {
	fake := &fakeProvider{
		err: llm.NewProviderError(
			llm.ErrorCodeInvalidRequest,
			"请求参数错误",
			errors.New("invalid parameter"),
		),
	}

	gw := newTestGateway(fake, 3)

	_, err := gw.Chat(context.Background(), llm.ChatRequest{})

	if err == nil {
		t.Fatal("expected non-retryable error")
	}

	if fake.callCount != 1 {
		t.Fatalf("expected 1 provider call, got %d", fake.callCount)
	}
}

// TestGatewayChatTotalTimeout 测试总超时耗尽后停止调用。
func TestGatewayChatTotalTimeout(t *testing.T) {
	fake := &fakeProvider{}

	fake.chatFunc = func(
		ctx context.Context,
		req llm.ChatRequest,
	) (llm.ChatResponse, error) {
		// 模拟 Provider 一直等待，直到总超时结束。
		<-ctx.Done()

		return llm.ChatResponse{}, llm.NewRetryableProviderError(
			llm.ErrorCodeTimeout,
			"模型请求超时",
			ctx.Err(),
		)
	}

	gw := New(
		fake,
		30*time.Millisecond,
		RetryPolicy{
			MaxAttempts: 3,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		},
	)

	_, err := gw.Chat(context.Background(), llm.ChatRequest{})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}

	if fake.callCount != 1 {
		t.Fatalf("expected 1 provider call, got %d", fake.callCount)
	}
}
