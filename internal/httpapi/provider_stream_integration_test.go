package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-agent-gateway/internal/gateway"
	"llm-agent-gateway/internal/httpapi/middleware"
	"llm-agent-gateway/internal/llm/openaicompat"
)

// 使用真实 HTTP Provider、Gateway、鉴权和 Request ID 中间件
// 验证 PROVIDER_TIMEOUT 先于 MODEL_TIMEOUT 到期时，对外仍是 SSE error
func TestProviderTimeoutBecomesSSEError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()

	p := openaicompat.New(upstream.URL, "test-upstream", 500*time.Millisecond)
	gw := gateway.New(p, 4*time.Second, gateway.RetryPolicy{
		MaxAttempts: 1, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond,
	})
	router := middleware.WithRequestID(nil, NewRouter(gw, middleware.APIKeyAuth("test-gateway")))
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(
		`{"model":"mock","messages":[{"role":"user","content":"hello"}],"max_tokens":16,"stream":true}`,
	))
	req.Header.Set("X-API-Key", "test-gateway")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	body := recorder.Body.String()
	if recorder.Code != http.StatusOK || recorder.Header().Get("X-Request-ID") == "" ||
		!strings.Contains(body, "event: message") ||
		!strings.Contains(body, "event: error") ||
		!strings.Contains(body, `"code":"provider_timeout"`) ||
		strings.Contains(body, "[DONE]") {
		t.Fatalf("预期 HTTP 200 + message + provider_timeout: %d %s", recorder.Code, body)
	}
}
