package gateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 退避时间应按指数增长，并受最大延迟限制。
func TestRetryPolicyDelayForRetry(t *testing.T) {
	policy := RetryPolicy{
		MaxAttempts: 5,
		BaseDelay:   200 * time.Millisecond,
		MaxDelay:    time.Second,
	}

	tests := []struct {
		retryNumber int
		want        time.Duration
	}{
		{retryNumber: 1, want: 200 * time.Millisecond},
		{retryNumber: 2, want: 400 * time.Millisecond},
		{retryNumber: 3, want: 800 * time.Millisecond},
		{retryNumber: 4, want: time.Second},
		{retryNumber: 5, want: time.Second},
	}

	for _, tt := range tests {
		got := policy.delayForRetry(tt.retryNumber)
		if got != tt.want {
			t.Fatalf(
				"第 %d 次重试的退避时间应为 %s，实际为 %s",
				tt.retryNumber,
				tt.want,
				got,
			)
		}
	}
}

// 随机抖动不能超过对应的退避上限。
func TestRetryPolicyJitterWithinCap(t *testing.T) {
	policy := RetryPolicy{
		MaxAttempts: 3,
		BaseDelay:   100 * time.Millisecond,
		MaxDelay:    400 * time.Millisecond,
	}

	for i := 0; i < 100; i++ {
		got := policy.delayWithJitter(2)
		if got < 0 || got >= 400*time.Millisecond {
			t.Fatalf("随机抖动时间越界: %s", got)
		}
	}
}

// 等待期间应有能力响应 context 取消。
func TestWaitForRetryCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := waitForRetry(ctx, time.Hour)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("预期等待因取消而结束，实际错误为 %v", err)
	}
}
