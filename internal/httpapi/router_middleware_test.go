package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-agent-gateway/internal/llm"
)

type middlewareGateway struct{}

func (middlewareGateway) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, nil
}

func (middlewareGateway) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	events := make(chan llm.StreamEvent)
	close(events)
	return events, nil
}

// 验证 Router 真正注册并执行了包装后的 Chat Handler。
func TestRouterUsesChatMiddlewares(t *testing.T) {
	marker := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Middleware-Test", "executed")
			next.ServeHTTP(w, r)
		})
	}

	router := NewRouter(middlewareGateway{}, marker)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{"model":"mock","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`),
	)

	router.ServeHTTP(recorder, request)

	if recorder.Header().Get("X-Middleware-Test") != "executed" {
		t.Fatal("Router 没有执行包装后的 Chat middleware")
	}
}
