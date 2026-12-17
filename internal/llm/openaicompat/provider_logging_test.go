package openaicompat

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

// 验证 Provider 失败日志携带 request_id，且不泄露 API Key。
func TestProviderLoggingIncludesRequestID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previousLogger)

	provider := New(server.URL, "test-api-key", time.Second)
	ctx := requestid.WithContext(context.Background(), "req-provider-log")
	_, err := provider.Chat(ctx, llm.ChatRequest{
		Model:     "test-model",
		Messages:  []llm.Message{{Role: llm.RoleUser, Content: "你好"}},
		MaxTokens: 16,
	})
	if err == nil {
		t.Fatal("预期上游 500 返回错误")
	}

	logText := logs.String()
	if !strings.Contains(logText, "request_id=req-provider-log") {
		t.Fatalf("Provider 日志应包含 request_id，实际日志为 %s", logText)
	}
	if strings.Contains(logText, "test-api-key") {
		t.Fatal("Provider 日志不应包含 API Key")
	}
}
