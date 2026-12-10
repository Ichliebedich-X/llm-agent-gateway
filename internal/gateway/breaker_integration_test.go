package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/providerbreaker"
)

// 验证熔断器打开后，Gateway 不会继续执行剩余重试次数
func TestGatewayStopsRetryingAfterBreakerOpens(t *testing.T) {
	fake := &fakeProvider{
		err: llm.NewRetryableProviderError(
			llm.ErrorCodeUnavailable,
			"模型服务暂时不可用",
			errors.New("temporary failure"),
		),
	}

	breaker := providerbreaker.New(
		fake,
		providerbreaker.Policy{
			FailureThreshold: 1,
			OpenDuration:     time.Hour,
		},
	)

	gw := New(
		breaker,
		time.Second,
		RetryPolicy{
			MaxAttempts: 3,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		},
	)

	_, err := gw.Chat(context.Background(), llm.ChatRequest{})
	if err == nil {
		t.Fatal("预期返回熔断错误")
	}

	code, ok := llm.ErrorCodeOf(err)
	if !ok || code != llm.ErrorCodeCircuitOpen {
		t.Fatalf("预期错误码为 circuit_open，实际错误为 %v", err)
	}

	if fake.callCount != 1 {
		t.Fatalf("熔断打开后不应继续重试，实际调用 Provider %d 次", fake.callCount)
	}
}
