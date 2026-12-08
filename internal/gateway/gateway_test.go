package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
)

// fakeProvider 是测试专用的 Provider
// 可以自定义普通 Chat 和 ChatStream 的返回结果，并记录调用次数
type fakeProvider struct {
	response llm.ChatResponse
	err      error

	called    bool
	callCount int

	// 普通 Chat 的自定义行为
	chatFunc func(context.Context, llm.ChatRequest) (llm.ChatResponse, error)

	// 流式 ChatStream 的自定义行为
	streamCallCount int
	streamFunc      func(context.Context, llm.ChatRequest) (<-chan llm.StreamEvent, error)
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
	f.streamCallCount++

	if f.streamFunc != nil {
		return f.streamFunc(ctx, req)
	}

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

// -------------------- 普通 Chat 测试 --------------------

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

// TestGatewayProviderError 测试普通 Provider 错误直接返回，不进行重试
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

// TestGatewayChatRetrySuccess 测试第一次调用失败，重试后成功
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

// TestGatewayChatMaxAttempts 测试达到最大尝试次数后停止重试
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

// TestGatewayChatNonRetryableError 测试不可重试错误只调用一次 Provider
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

// TestGatewayChatTotalTimeout 测试总超时耗尽后停止调用
func TestGatewayChatTotalTimeout(t *testing.T) {
	fake := &fakeProvider{}

	fake.chatFunc = func(
		ctx context.Context,
		req llm.ChatRequest,
	) (llm.ChatResponse, error) {
		// 模拟 Provider 一直等待，直到总超时结束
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

// -------------------- 流式 Chat 测试 --------------------

// TestGatewayChatStreamRetrySuccess
// 测试流式初始化失败后，可以在建立流式连接前重试
func TestGatewayChatStreamRetrySuccess(t *testing.T) {
	fake := &fakeProvider{}

	fake.streamFunc = func(
		ctx context.Context,
		req llm.ChatRequest,
	) (<-chan llm.StreamEvent, error) {
		if fake.streamCallCount == 1 {
			return nil, llm.NewRetryableProviderError(
				llm.ErrorCodeUnavailable,
				"模型服务暂时不可用",
				errors.New("temporary failure"),
			)
		}

		events := make(chan llm.StreamEvent, 2)
		events <- llm.StreamEvent{Delta: "你好"}
		events <- llm.StreamEvent{Done: true}
		close(events)

		return events, nil
	}

	gw := newTestGateway(fake, 3)

	events, err := gw.ChatStream(context.Background(), llm.ChatRequest{})

	if err != nil {
		t.Fatalf("expected stream retry success, got error: %v", err)
	}

	if fake.streamCallCount != 2 {
		t.Fatalf("expected 2 stream calls, got %d", fake.streamCallCount)
	}

	var (
		gotDelta bool
		gotDone  bool
	)

	for event := range events {
		if event.Err != nil {
			t.Fatalf("unexpected stream error: %v", event.Err)
		}

		if event.Delta == "你好" {
			gotDelta = true
		}

		if event.Done {
			gotDone = true
		}
	}

	if !gotDelta {
		t.Error("expected to receive delta event")
	}

	if !gotDone {
		t.Error("expected to receive done event")
	}
}

// TestGatewayChatStreamMaxAttempts
// 测试流式初始化连续失败时，达到最大尝试次数后停止
func TestGatewayChatStreamMaxAttempts(t *testing.T) {
	fake := &fakeProvider{
		streamFunc: func(
			ctx context.Context,
			req llm.ChatRequest,
		) (<-chan llm.StreamEvent, error) {
			return nil, llm.NewRetryableProviderError(
				llm.ErrorCodeUnavailable,
				"模型服务暂时不可用",
				errors.New("temporary failure"),
			)
		},
	}

	const maxAttempts = 3

	gw := newTestGateway(fake, maxAttempts)

	_, err := gw.ChatStream(context.Background(), llm.ChatRequest{})

	if err == nil {
		t.Fatal("expected error after max attempts")
	}

	if fake.streamCallCount != maxAttempts {
		t.Fatalf(
			"expected %d stream calls, got %d",
			maxAttempts,
			fake.streamCallCount,
		)
	}
}

// TestGatewayChatStreamNonRetryableError
// 测试流式初始化遇到不可重试错误时，只调用一次 Provider
func TestGatewayChatStreamNonRetryableError(t *testing.T) {
	fake := &fakeProvider{
		streamFunc: func(
			ctx context.Context,
			req llm.ChatRequest,
		) (<-chan llm.StreamEvent, error) {
			return nil, llm.NewProviderError(
				llm.ErrorCodeInvalidRequest,
				"请求参数错误",
				errors.New("invalid parameter"),
			)
		},
	}

	gw := newTestGateway(fake, 3)

	_, err := gw.ChatStream(context.Background(), llm.ChatRequest{})

	if err == nil {
		t.Fatal("expected non-retryable error")
	}

	if fake.streamCallCount != 1 {
		t.Fatalf("expected 1 stream call, got %d", fake.streamCallCount)
	}
}

// TestGatewayChatStreamNoRetryAfterStarted
// 测试流式通道建立后，即使收到可重试错误，也不能重新发起请求
func TestGatewayChatStreamNoRetryAfterStarted(t *testing.T) {
	expectedErr := llm.NewRetryableProviderError(
		llm.ErrorCodeUnavailable,
		"流式生成过程中模型服务异常",
		errors.New("stream interrupted"),
	)

	fake := &fakeProvider{
		streamFunc: func(
			ctx context.Context,
			req llm.ChatRequest,
		) (<-chan llm.StreamEvent, error) {
			events := make(chan llm.StreamEvent, 1)
			events <- llm.StreamEvent{
				Err: expectedErr,
			}
			close(events)

			return events, nil
		},
	}

	gw := newTestGateway(fake, 3)

	events, err := gw.ChatStream(context.Background(), llm.ChatRequest{})

	if err != nil {
		t.Fatalf("expected stream initialization success, got error: %v", err)
	}

	event, ok := <-events

	if !ok {
		t.Fatal("expected to receive stream error event")
	}

	if event.Err == nil {
		t.Fatal("expected stream error event")
	}

	if !errors.Is(event.Err, expectedErr) {
		t.Fatalf("expected original stream error, got %v", event.Err)
	}

	if fake.streamCallCount != 1 {
		t.Fatalf(
			"expected no retry after stream started, got %d calls",
			fake.streamCallCount,
		)
	}
}

// TestGatewayChatStreamTotalTimeout
// 测试流式生成期间总超时耗尽，Gateway 应向上层传递超时事件
func TestGatewayChatStreamTotalTimeout(t *testing.T) {
	fake := &fakeProvider{
		streamFunc: func(
			ctx context.Context,
			req llm.ChatRequest,
		) (<-chan llm.StreamEvent, error) {
			events := make(chan llm.StreamEvent)

			// 模拟 Provider 建立流式通道后一直等待模型输出
			go func() {
				<-ctx.Done()
				close(events)
			}()

			return events, nil
		},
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

	events, err := gw.ChatStream(context.Background(), llm.ChatRequest{})

	if err != nil {
		t.Fatalf("expected stream initialization success, got error: %v", err)
	}

	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("expected timeout event, but stream closed")
		}

		if event.Err == nil {
			t.Fatal("expected timeout error event")
		}

	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stream timeout event")
	}

	if fake.streamCallCount != 1 {
		t.Fatalf(
			"expected 1 stream call, got %d",
			fake.streamCallCount,
		)
	}
}
