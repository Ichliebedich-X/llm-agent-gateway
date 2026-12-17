package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPIKeyAuth(t *testing.T) {
	var gotKey string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = APIKeyFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	handler := APIKeyAuth("client-secret")(next)

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Header.Set("X-API-Key", "client-secret")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("预期状态码 200，实际为 %d", recorder.Code)
	}
	if gotKey != "client-secret" {
		t.Fatalf("context 中的 API Key 不正确: %q", gotKey)
	}
}

func TestAPIKeyAuthRejectsMissingOrInvalidKey(t *testing.T) {
	nextCalled := false
	handler := APIKeyAuth("client-secret")(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		nextCalled = true
	}))

	tests := []string{"", "wrong-key"}
	for _, apiKey := range tests {
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		if apiKey != "" {
			request.Header.Set("X-API-Key", apiKey)
		}
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("预期状态码 401，实际为 %d", recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), "invalid_api_key") {
			t.Fatalf("预期返回 invalid_api_key，实际响应为 %s", recorder.Body.String())
		}
	}

	if nextCalled {
		t.Fatal("鉴权失败时不应调用后续 Handler")
	}
}

func TestAPIKeyContextHelpers(t *testing.T) {
	ctx := WithAPIKey(context.Background(), "test-key")
	if got := APIKeyFromContext(ctx); got != "test-key" {
		t.Fatalf("预期 API Key 为 test-key，实际为 %q", got)
	}
	if got := APIKeyFromContext(nil); got != "" {
		t.Fatalf("nil context 应返回空字符串，实际为 %q", got)
	}
}
