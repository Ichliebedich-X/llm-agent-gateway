package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-agent-gateway/internal/llm"
)

// fakeStreamGateway 用于模拟 Gateway 的流式行为
type fakeStreamGateway struct {
	events <-chan llm.StreamEvent
	err    error
	called chan struct{}
}

func (f *fakeStreamGateway) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	if f.called != nil {
		close(f.called)
	}

	return f.events, f.err
}

func TestHandleChatStreamSuccess(t *testing.T) {
	events := make(chan llm.StreamEvent, 3)

	events <- llm.StreamEvent{Delta: "Hello "}
	events <- llm.StreamEvent{Delta: "World"}
	events <- llm.StreamEvent{Done: true}
	close(events)

	gw := &fakeStreamGateway{
		events: events,
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)
	recorder := httptest.NewRecorder()

	handleChatStream(
		recorder,
		req,
		gw,
		llm.ChatRequest{},
	)

	resp := recorder.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf(
			"expected status 200, got %d",
			resp.StatusCode,
		)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType != "text/event-stream" {
		t.Fatalf(
			"expected text/event-stream, got %s",
			contentType,
		)
	}

	body := recorder.Body.String()

	if !strings.Contains(body, `event: message`) {
		t.Fatal("expected message event")
	}

	if !strings.Contains(body, `data: {"delta":"Hello "}`) {
		t.Fatal("expected first text delta")
	}

	if !strings.Contains(body, `data: {"delta":"World"}`) {
		t.Fatal("expected second text delta")
	}

	if !strings.Contains(body, "event: done\ndata: [DONE]\n\n") {
		t.Fatal("expected raw [DONE] end marker")
	}

	if strings.Contains(body, `data: "[DONE]"`) {
		t.Fatal("[DONE] should not be JSON-encoded")
	}
}

func TestHandleChatStreamInitializationInternalError(t *testing.T) {
	gw := &fakeStreamGateway{
		err: errors.New("unexpected stream initialization failure"),
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)
	recorder := httptest.NewRecorder()

	handleChatStream(
		recorder,
		req,
		gw,
		llm.ChatRequest{},
	)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf(
			"expected status 500, got %d",
			recorder.Code,
		)
	}

	if !strings.Contains(
		recorder.Body.String(),
		"internal_error",
	) {
		t.Fatal("expected internal_error code")
	}
}

func TestHandleChatStreamTimeout(t *testing.T) {
	gw := &fakeStreamGateway{
		err: context.DeadlineExceeded,
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)
	recorder := httptest.NewRecorder()

	handleChatStream(
		recorder,
		req,
		gw,
		llm.ChatRequest{},
	)

	if recorder.Code != http.StatusGatewayTimeout {
		t.Fatalf(
			"expected status 504, got %d",
			recorder.Code,
		)
	}
}

func TestHandleChatStreamEventError(t *testing.T) {
	events := make(chan llm.StreamEvent, 1)

	events <- llm.StreamEvent{
		Err: errors.New("generation failed"),
	}
	close(events)

	gw := &fakeStreamGateway{
		events: events,
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)
	recorder := httptest.NewRecorder()

	handleChatStream(
		recorder,
		req,
		gw,
		llm.ChatRequest{},
	)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected status 200, got %d",
			recorder.Code,
		)
	}

	body := recorder.Body.String()

	if !strings.Contains(body, "event: error") {
		t.Fatal("expected SSE error event")
	}

	if !strings.Contains(body, "internal_error") {
		t.Fatal("expected internal_error code")
	}
}

func TestHandleChatStreamCanceled(t *testing.T) {
	events := make(chan llm.StreamEvent)

	gw := &fakeStreamGateway{
		events: events,
		called: make(chan struct{}),
	}

	ctx, cancel := context.WithCancel(context.Background())

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	).WithContext(ctx)

	recorder := httptest.NewRecorder()
	handlerDone := make(chan struct{})

	go func() {
		defer close(handlerDone)

		handleChatStream(
			recorder,
			req,
			gw,
			llm.ChatRequest{},
		)
	}()

	// 确认 Handler 已经调用 Gateway
	<-gw.called

	// 模拟客户端断开连接
	cancel()

	// Handler 应当及时停止
	select {
	case <-handlerDone:
	case <-time.After(1 * time.Second):
		t.Fatal("handler did not stop after cancellation")
	}
}
