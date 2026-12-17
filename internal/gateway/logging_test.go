package gateway

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

// 验证重试日志携带请求上下文中的 request_id
func TestGatewayRetryLogIncludesRequestID(t *testing.T) {
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previousLogger)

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
		return llm.ChatResponse{Content: "成功"}, nil
	}

	gw := newTestGateway(fake, 3)
	ctx := requestid.WithContext(context.Background(), "req-gateway-log")
	if _, err := gw.Chat(ctx, llm.ChatRequest{}); err != nil {
		t.Fatalf("预期重试后成功，实际错误为 %v", err)
	}

	if !strings.Contains(logs.String(), "request_id=req-gateway-log") {
		t.Fatalf("重试日志应包含 request_id，实际日志为 %s", logs.String())
	}
}
