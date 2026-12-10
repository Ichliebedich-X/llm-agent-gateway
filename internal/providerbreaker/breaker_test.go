package providerbreaker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
)

// fakeProvider 是用于测试的模拟 Provider
// 使用 mutex 保护共享字段，避免并发测试产生数据竞争
type fakeProvider struct {
	mu sync.Mutex

	chatErr   error
	chatCalls int

	streamErr   error
	streamCalls int
}

func (f *fakeProvider) Name() string {
	return "fake"
}

// Chat 模拟普通模型调用
func (f *fakeProvider) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.chatCalls++
	return llm.ChatResponse{}, f.chatErr
}

// ChatStream 模拟流式模型调用
func (f *fakeProvider) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.streamCalls++

	if f.streamErr != nil {
		return nil, f.streamErr
	}

	events := make(chan llm.StreamEvent)
	close(events)

	return events, nil
}

// setChatErr 修改普通调用的模拟错误
func (f *fakeProvider) setChatErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.chatErr = err
}

// setStreamErr 修改流式调用的模拟错误
func (f *fakeProvider) setStreamErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.streamErr = err
}

// getChatCalls 获取普通调用次数
func (f *fakeProvider) getChatCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.chatCalls
}

// getStreamCalls 获取流式调用次数
func (f *fakeProvider) getStreamCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.streamCalls
}

// unavailableError 构造可重试的上游不可用错误
func unavailableError() error {
	return llm.NewRetryableProviderError(
		llm.ErrorCodeUnavailable,
		"模型服务暂时不可用",
		errors.New("temporary failure"),
	)
}

// newTestBreaker 创建测试用熔断器
func newTestBreaker(
	provider llm.Provider,
	threshold int,
	now func() time.Time,
) *Breaker {
	return NewWithClock(
		provider,
		Policy{
			FailureThreshold: threshold,
			OpenDuration:     time.Minute,
		},
		now,
	)
}

// getBreakerState 在线程安全的前提下读取熔断器状态
func getBreakerState(b *Breaker) State {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.state
}

// TestBreakerOpensAfterThresholdAndFailsFast
// 验证连续健康故障达到阈值后进入 Open
// 并且 Open 状态下不会继续调用底层 Provider
func TestBreakerOpensAfterThresholdAndFailsFast(t *testing.T) {
	fake := &fakeProvider{}
	fake.setChatErr(unavailableError())

	breaker := newTestBreaker(fake, 2, time.Now)

	for i := 0; i < 2; i++ {
		_, err := breaker.Chat(context.Background(), llm.ChatRequest{})
		if err == nil {
			t.Fatalf("第 %d 次调用应返回错误", i+1)
		}
	}

	if state := getBreakerState(breaker); state != StateOpen {
		t.Fatalf("预期熔断器为 Open，实际为 %s", state)
	}

	_, err := breaker.Chat(context.Background(), llm.ChatRequest{})
	if err == nil {
		t.Fatal("Open 状态应快速失败")
	}

	if calls := fake.getChatCalls(); calls != 2 {
		t.Fatalf("Open 状态不应调用 Provider，实际调用了 %d 次", calls)
	}
}

// TestBreakerHalfOpenSuccessCloses
// 验证冷却时间结束后允许探测，探测成功后恢复 Closed
func TestBreakerHalfOpenSuccessCloses(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	fake := &fakeProvider{}
	fake.setChatErr(unavailableError())

	breaker := newTestBreaker(fake, 1, func() time.Time {
		return now
	})

	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})

	if state := getBreakerState(breaker); state != StateOpen {
		t.Fatal("首次健康失败后应进入 Open")
	}

	// 模拟冷却时间结束
	now = now.Add(time.Minute)
	fake.setChatErr(nil)

	if _, err := breaker.Chat(context.Background(), llm.ChatRequest{}); err != nil {
		t.Fatalf("半开探测应成功，实际错误为 %v", err)
	}

	if state := getBreakerState(breaker); state != StateClosed {
		t.Fatalf("探测成功后应恢复 Closed，实际为 %s", state)
	}
}

// TestBreakerHalfOpenFailureReopens
// 验证 Half-Open 探测失败后重新进入 Open
func TestBreakerHalfOpenFailureReopens(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	fake := &fakeProvider{}
	fake.setChatErr(unavailableError())

	breaker := newTestBreaker(fake, 1, func() time.Time {
		return now
	})

	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})

	// 模拟第一次冷却时间结束
	now = now.Add(time.Minute)

	// 探测请求仍然失败
	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})

	if state := getBreakerState(breaker); state != StateOpen {
		t.Fatalf("半开探测失败后应重新 Open，实际为 %s", state)
	}
}

// TestBreakerNonHealthErrorDoesNotOpen
// 验证请求参数错误不会被统计为 Provider 健康故障
func TestBreakerNonHealthErrorDoesNotOpen(t *testing.T) {
	fake := &fakeProvider{}
	fake.setChatErr(
		llm.NewProviderError(
			llm.ErrorCodeInvalidRequest,
			"请求参数错误",
			errors.New("bad request"),
		),
	)

	breaker := newTestBreaker(fake, 1, time.Now)

	for i := 0; i < 3; i++ {
		_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})
	}

	if state := getBreakerState(breaker); state != StateClosed {
		t.Fatalf("非健康错误不应触发熔断，当前状态为 %s", state)
	}
}

// TestBreakerCanceledDoesNotOpen
// 验证客户端取消请求不会触发熔断
func TestBreakerCanceledDoesNotOpen(t *testing.T) {
	fake := &fakeProvider{}
	fake.setChatErr(
		llm.NewProviderError(
			llm.ErrorCodeCanceled,
			"请求已取消",
			context.Canceled,
		),
	)

	breaker := newTestBreaker(fake, 1, time.Now)

	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})

	if state := getBreakerState(breaker); state != StateClosed {
		t.Fatalf("取消不应触发熔断，当前状态为 %s", state)
	}
}

// TestBreakerStreamInitializationFailureOpens
// 验证流式请求在初始化阶段发生健康故障时触发熔断
func TestBreakerStreamInitializationFailureOpens(t *testing.T) {
	fake := &fakeProvider{}
	fake.setStreamErr(unavailableError())

	breaker := newTestBreaker(fake, 1, time.Now)

	if _, err := breaker.ChatStream(
		context.Background(),
		llm.ChatRequest{},
	); err == nil {
		t.Fatal("流初始化失败应返回错误")
	}

	if state := getBreakerState(breaker); state != StateOpen {
		t.Fatalf("流初始化健康失败后应进入 Open，实际为 %s", state)
	}

	if _, err := breaker.ChatStream(
		context.Background(),
		llm.ChatRequest{},
	); err == nil {
		t.Fatal("Open 状态流请求应快速失败")
	}

	if calls := fake.getStreamCalls(); calls != 1 {
		t.Fatalf("Open 状态不应调用流 Provider，实际为 %d 次", calls)
	}
}
