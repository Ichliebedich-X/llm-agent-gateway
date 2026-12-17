package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-agent-gateway/internal/ratelimit"
	"llm-agent-gateway/internal/requestid"
)

type fakeLimiter struct {
	decision ratelimit.Decision
	err      error
	called   bool
	gotKey   string
}

func (f *fakeLimiter) Allow(
	ctx context.Context,
	key string,
) (ratelimit.Decision, error) {
	f.called = true
	f.gotKey = key
	return f.decision, f.err
}

func rateLimitRequest() *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx := requestid.WithContext(request.Context(), "req-rate-limit")
	ctx = WithAPIKey(ctx, "client-key")
	return request.WithContext(ctx)
}

func TestRateLimitAllowsRequest(t *testing.T) {
	limiter := &fakeLimiter{
		decision: ratelimit.Decision{
			Allowed:    true,
			Limit:      10,
			Remaining:  9,
			ResetAfter: 1500 * time.Millisecond,
		},
	}
	nextCalled := false
	handler := RateLimit(limiter, false, slog.Default())(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, rateLimitRequest())

	if !nextCalled {
		t.Fatal("限流通过后应调用后续 Handler")
	}
	if !limiter.called || limiter.gotKey != "client-key" {
		t.Fatal("限流器应收到鉴权后的 API Key")
	}
	if recorder.Header().Get("X-RateLimit-Limit") != "10" {
		t.Fatalf("Limit Header 不正确: %q", recorder.Header().Get("X-RateLimit-Limit"))
	}
	if recorder.Header().Get("X-RateLimit-Remaining") != "9" {
		t.Fatalf("Remaining Header 不正确: %q", recorder.Header().Get("X-RateLimit-Remaining"))
	}
	if recorder.Header().Get("X-RateLimit-Reset") != "2" {
		t.Fatalf("Reset Header 不正确: %q", recorder.Header().Get("X-RateLimit-Reset"))
	}
}

func TestRateLimitRejectsOverLimit(t *testing.T) {
	limiter := &fakeLimiter{
		decision: ratelimit.Decision{
			Allowed:    false,
			Limit:      2,
			Remaining:  0,
			ResetAfter: 7 * time.Second,
		},
	}
	nextCalled := false
	handler := RateLimit(limiter, false, slog.Default())(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		nextCalled = true
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, rateLimitRequest())

	if nextCalled {
		t.Fatal("超限请求不应调用后续 Handler")
	}
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("预期状态码 429，实际为 %d", recorder.Code)
	}
	if recorder.Header().Get("Retry-After") != "7" {
		t.Fatalf("Retry-After 不正确: %q", recorder.Header().Get("Retry-After"))
	}
	if !strings.Contains(recorder.Body.String(), "rate_limited") {
		t.Fatalf("预期错误码 rate_limited，实际响应为 %s", recorder.Body.String())
	}
}

func TestRateLimitRedisFailure(t *testing.T) {
	tests := []struct {
		name       string
		failOpen   bool
		wantStatus int
		wantCalled bool
	}{
		{
			name:       "fail closed",
			failOpen:   false,
			wantStatus: http.StatusServiceUnavailable,
			wantCalled: false,
		},
		{
			name:       "fail open",
			failOpen:   true,
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limiter := &fakeLimiter{err: errors.New("redis unavailable")}
			nextCalled := false
			handler := RateLimit(limiter, tt.failOpen, slog.Default())(http.HandlerFunc(func(
				w http.ResponseWriter,
				r *http.Request,
			) {
				nextCalled = true
				w.WriteHeader(http.StatusOK)
			}))

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, rateLimitRequest())

			if recorder.Code != tt.wantStatus {
				t.Fatalf("预期状态码 %d，实际为 %d", tt.wantStatus, recorder.Code)
			}
			if nextCalled != tt.wantCalled {
				t.Fatalf("后续 Handler 调用状态应为 %t，实际为 %t", tt.wantCalled, nextCalled)
			}
			if !tt.failOpen &&
				!strings.Contains(recorder.Body.String(), "rate_limiter_unavailable") {
				t.Fatalf("预期返回 rate_limiter_unavailable，实际响应为 %s", recorder.Body.String())
			}
		})
	}
}
