package providerbreaker

import (
	"context"
	"sync"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
)

// probeProvider 用于验证 HalfOpen 状态下只能有一个探测请求进入 Provider
type probeProvider struct {
	mu        sync.Mutex
	calls     int
	started   chan struct{}
	release   <-chan struct{}
	callErr   error
	startOnce sync.Once
}

func (p *probeProvider) Name() string {
	return "probe-provider"
}

func (p *probeProvider) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	p.mu.Lock()
	p.calls++
	started := p.started
	release := p.release
	callErr := p.callErr
	p.mu.Unlock()

	if started != nil {
		p.startOnce.Do(func() {
			close(started)
		})
	}

	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return llm.ChatResponse{}, ctx.Err()
		}
	}

	if callErr != nil {
		return llm.ChatResponse{}, callErr
	}

	return llm.ChatResponse{Content: "探测成功"}, nil
}

func (p *probeProvider) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	events := make(chan llm.StreamEvent)
	close(events)
	return events, nil
}

func (p *probeProvider) setProbe(
	started chan struct{},
	release <-chan struct{},
) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = started
	p.release = release
}

func (p *probeProvider) setError(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.callErr = err
}

func (p *probeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// 验证冷却结束后只放行一个 HalfOpen 探测请求
func TestBreakerHalfOpenAllowsSingleProbe(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	provider := &probeProvider{}
	breaker := NewWithClock(
		provider,
		Policy{
			FailureThreshold: 1,
			OpenDuration:     time.Minute,
		},
		func() time.Time { return now },
	)
	provider.setError(unavailableError())

	// 先用一次健康故障打开熔断
	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})

	now = now.Add(time.Minute)
	provider.setError(nil)
	started := make(chan struct{})
	release := make(chan struct{})
	provider.setProbe(started, release)

	probeDone := make(chan error, 1)
	go func() {
		_, err := breaker.Chat(context.Background(), llm.ChatRequest{})
		probeDone <- err
	}()

	<-started

	// 探测仍在执行时，第二个请求必须被熔断器快速拒绝
	_, err := breaker.Chat(context.Background(), llm.ChatRequest{})
	if code, ok := llm.ErrorCodeOf(err); !ok || code != llm.ErrorCodeCircuitOpen {
		t.Fatalf("预期第二个请求返回 circuit_open，实际为 %v", err)
	}

	if calls := provider.callCount(); calls != 2 {
		t.Fatalf("HalfOpen 只应有一个探测请求，实际调用 Provider %d 次", calls)
	}

	close(release)
	if err := <-probeDone; err != nil {
		t.Fatalf("探测请求应成功，实际错误为 %v", err)
	}
}

// 验证 429 限流不会作为 Provider 健康故障计数
func TestBreakerRateLimitedDoesNotOpen(t *testing.T) {
	provider := &probeProvider{}
	provider.setError(llm.NewRetryableProviderError(
		llm.ErrorCodeRateLimited,
		"请求频率超限",
		nil,
	))

	breaker := NewWithClock(
		provider,
		Policy{
			FailureThreshold: 1,
			OpenDuration:     time.Minute,
		},
		time.Now,
	)

	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})
	if state := getBreakerState(breaker); state != StateClosed {
		t.Fatalf("429 不应打开熔断，实际状态为 %s", state)
	}
}

// Provider 自身超时即使包装 DeadlineExceeded，也应计入健康故障
func TestBreakerProviderTimeoutCountsButBudgetTimeoutDoesNot(t *testing.T) {
	provider := &probeProvider{}
	provider.setError(llm.NewRetryableProviderError(
		llm.ErrorCodeTimeout, "Provider 单次超时", context.DeadlineExceeded,
	))
	breaker := newTestBreaker(provider, 1, time.Now)
	_, _ = breaker.Chat(context.Background(), llm.ChatRequest{})
	if state := getBreakerState(breaker); state != StateOpen {
		t.Fatalf("Provider 单次超时应计入熔断，实际为 %s", state)
	}

	breaker = newTestBreaker(provider, 1, time.Now)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, _ = breaker.Chat(ctx, llm.ChatRequest{})
	if state := getBreakerState(breaker); state != StateClosed {
		t.Fatalf("外层总预算超时不应计入熔断，实际为 %s", state)
	}
}
