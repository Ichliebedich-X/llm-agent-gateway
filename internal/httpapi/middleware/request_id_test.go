package middleware

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-agent-gateway/internal/requestid"
)

func TestWithRequestIDAddsHeaderAndContext(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))

	seenID := make(chan string, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenID <- requestid.FromContext(r.Context())
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	})

	request := httptest.NewRequest(http.MethodGet, "/test", nil)
	request.Header.Set("X-Request-ID", "client-supplied-id")
	recorder := httptest.NewRecorder()

	WithRequestID(logger, handler).ServeHTTP(recorder, request)

	requestID := recorder.Header().Get("X-Request-ID")
	if requestID == "" {
		t.Fatal("响应应包含 X-Request-ID")
	}
	if requestID == "client-supplied-id" {
		t.Fatal("第一版应使用服务端生成的 request_id")
	}
	if got := <-seenID; got != requestID {
		t.Fatalf("context 中的 request_id 应为 %s，实际为 %s", requestID, got)
	}
	if recorder.Code != http.StatusCreated {
		t.Fatalf("预期状态码 201，实际为 %d", recorder.Code)
	}
	if !strings.Contains(logs.String(), "request_id="+requestID) {
		t.Fatalf("日志中应包含 request_id=%s，实际日志为 %s", requestID, logs.String())
	}
	if strings.Contains(logs.String(), "client-supplied-id") {
		t.Fatal("日志不应记录被忽略的客户端请求 ID")
	}
}

func TestWithRequestIDKeepsSSEFlush(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: message\ndata: test\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Fatalf("SSE Flush 失败: %v", err)
		}
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/stream", nil)

	WithRequestID(logger, handler).ServeHTTP(recorder, request)

	if recorder.Header().Get("X-Request-ID") == "" {
		t.Fatal("SSE 响应应包含 X-Request-ID")
	}
	if !strings.Contains(recorder.Body.String(), "event: message") {
		t.Fatalf("SSE 响应体不正确: %s", recorder.Body.String())
	}
	if !recorder.Flushed {
		t.Fatal("SSE 响应应执行 Flush")
	}
}
