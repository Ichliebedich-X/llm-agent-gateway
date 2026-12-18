package openaicompat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
)

func TestProviderStreamTerminalEvents(t *testing.T) {
	const chunk = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	tests := []struct {
		name     string
		body     string
		wantCode llm.ErrorCode
	}{
		{"正常结束", chunk + "data: [DONE]\n\n", ""},
		{"没有结束标志", chunk, llm.ErrorCodeUpstreamError},
		{"无效 JSON", "data: {\n\n", llm.ErrorCodeUpstreamError},
		{"上游错误对象", "data: {\"error\":{\"message\":\"failed\"}}\n\ndata: [DONE]\n\n", llm.ErrorCodeUpstreamError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			p := New(server.URL, "test", 2*time.Second)
			events, err := p.ChatStream(ctx, llm.ChatRequest{})
			if err != nil {
				t.Fatalf("初始化失败: %v", err)
			}
			var gotDone bool
			var gotCode llm.ErrorCode
			for event := range events {
				if event.Done {
					gotDone = true
				}
				if event.Err != nil {
					gotCode, _ = llm.ErrorCodeOf(event.Err)
				}
			}
			if gotCode != tt.wantCode || gotDone != (tt.wantCode == "") {
				t.Fatalf("done=%t code=%s，预期 code=%s", gotDone, gotCode, tt.wantCode)
			}
		})
	}
}

func TestProviderStreamTimeoutReachesConsumer(t *testing.T) {
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	p := New(server.URL, "test", 500*time.Millisecond)
	events, err := p.ChatStream(ctx, llm.ChatRequest{})
	if err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	select {
	case event := <-events:
		if event.Delta != "hello" {
			t.Fatalf("预期先收到文本增量，实际为 %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("没有收到第一段文本")
	}

	// 故意等 Provider 超时后再消费，验证终止错误不会因子 Context 结束而丢失
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("上游没有响应取消")
	}
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("单次超时错误丢失，channel 已关闭")
		}
		code, _ := llm.ErrorCodeOf(event.Err)
		if code != llm.ErrorCodeTimeout || event.Done {
			t.Fatalf("预期单次超时而非完成，实际为 %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("没有收到超时事件")
	}
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("终止错误之后不应再发送事件")
		}
	case <-ctx.Done():
		t.Fatal("channel 未关闭")
	}
}

func TestProviderChatBodyTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, "{")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := New(server.URL, "test", 500*time.Millisecond)
	_, err := p.Chat(ctx, llm.ChatRequest{})
	var providerErr *llm.ProviderError
	if !errors.As(err, &providerErr) || providerErr.Code != llm.ErrorCodeTimeout || providerErr.Retryable {
		t.Fatalf("响应体超时应为不可重试 timeout，实际为 %v", err)
	}
}

func TestProviderRejectsNonSSEContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"error":{"message":"not a stream"}}`)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := New(server.URL, "test", time.Second)
	events, err := p.ChatStream(ctx, llm.ChatRequest{})
	code, _ := llm.ErrorCodeOf(err)
	if events != nil || code != llm.ErrorCodeUpstreamError {
		t.Fatalf("非 SSE 响应应在初始化时失败，实际为 %v", err)
	}
}
