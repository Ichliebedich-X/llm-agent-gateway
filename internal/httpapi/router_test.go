package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-agent-gateway/internal/llm"
)

// fakeChatGateway 是专门用于测试的 Gateway 替身
type fakeChatGateway struct{}

// Chat 模拟一次模型对话，返回固定响应
func (f fakeChatGateway) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	return llm.ChatResponse{
		Provider: "test",
		Model:    "test-model",
		Content:  "test response",
	}, nil
}

// newTestRouter 创建测试使用的 Router
func newTestRouter() *http.ServeMux {
	return NewRouter(fakeChatGateway{})
}

// 测试 health 接口
func TestHealthHandler(t *testing.T) {
	// 1. 创建路由
	router := newTestRouter()

	// 2. 创建模拟响应记录器
	recorder := httptest.NewRecorder()

	// 3. 创建模拟 GET 请求
	request := httptest.NewRequest(http.MethodGet, "/health", nil)

	// 4. 将请求交给路由处理
	router.ServeHTTP(recorder, request)

	// 5. 检查响应状态码
	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"预期状态码 %d，实际为 %d",
			http.StatusOK,
			recorder.Code,
		)
	}

	// 6. 检查响应 Body 是否为合法 JSON
	var response map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应体失败: %v", err)
	}

	// 7. 检查 JSON 中的 status 是否为 ok
	if response["status"] != "ok" {
		t.Fatalf("预期状态为 ok，实际为 %q", response["status"])
	}

	// 8. 检查响应头 Content-Type
	contentType := recorder.Header().Get("Content-Type")

	if contentType != "application/json; charset=utf-8" {
		t.Fatalf(
			"预期 Content-Type 为 application/json; charset=utf-8，实际为 %q",
			contentType,
		)
	}
}

// 测试 ready 接口
func TestReadyHandler(t *testing.T) {
	// 1. 创建路由
	router := newTestRouter()

	// 2. 创建模拟响应记录器
	recorder := httptest.NewRecorder()

	// 3. 创建模拟 GET 请求
	request := httptest.NewRequest(http.MethodGet, "/ready", nil)

	// 4. 将请求交给路由处理
	router.ServeHTTP(recorder, request)

	// 5. 检查响应状态码
	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"预期状态码 %d，实际为 %d",
			http.StatusOK,
			recorder.Code,
		)
	}

	// 6. 检查响应 Body
	var response map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应体失败: %v", err)
	}

	if response["status"] != "ok" {
		t.Fatalf("预期状态为 ok，实际为 %q", response["status"])
	}

	contentType := recorder.Header().Get("Content-Type")
	if contentType != "application/json; charset=utf-8" {
		t.Fatalf(
			"预期 Content-Type 为 application/json; charset=utf-8，实际为 %q",
			contentType,
		)
	}
}

// 测试健康检查接口不受 Chat 中间件影响
func TestHealthEndpointsBypassChatMiddlewares(t *testing.T) {
	var middlewareCalls int

	// 构造一个测试中间件：
	// 每次执行时记录调用次数，并返回 401
	testMiddleware := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			middlewareCalls++

			http.Error(
				w,
				"unauthorized",
				http.StatusUnauthorized,
			)
		})
	}

	router := NewRouter(
		fakeChatGateway{},
		testMiddleware,
	)

	// 健康检查接口不应该经过 Chat 中间件
	healthTests := []struct {
		name string
		path string
	}{
		{
			name: "health",
			path: "/health",
		},
		{
			name: "ready",
			path: "/ready",
		},
	}

	for _, tt := range healthTests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodGet,
				tt.path,
				nil,
			)

			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusOK {
				t.Fatalf(
					"%s 应返回 200，实际返回 %d",
					tt.path,
					recorder.Code,
				)
			}

			if middlewareCalls != 0 {
				t.Fatalf(
					"%s 不应执行 Chat 中间件，实际调用次数为 %d",
					tt.path,
					middlewareCalls,
				)
			}
		})
	}

	// Chat 接口应该经过 Chat 中间件
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf(
			"Chat 接口应被测试中间件拦截并返回 401，实际返回 %d",
			recorder.Code,
		)
	}

	if middlewareCalls != 1 {
		t.Fatalf(
			"Chat 中间件应执行一次，实际执行 %d 次",
			middlewareCalls,
		)
	}
}

// 测试 404
func TestNotFound(t *testing.T) {
	// 1. 创建路由
	router := newTestRouter()

	// 2. 创建模拟响应记录器
	recorder := httptest.NewRecorder()

	// 3. 创建一个不存在的接口请求
	request := httptest.NewRequest(http.MethodGet, "/not-found", nil)

	// 4. 交给路由处理
	router.ServeHTTP(recorder, request)

	// 5. 检查状态码是否为 404
	if recorder.Code != http.StatusNotFound {
		t.Fatalf(
			"预期状态码 %d，实际为 %d",
			http.StatusNotFound,
			recorder.Code,
		)
	}
}

// 测试 405
func TestMethodNotAllowed(t *testing.T) {
	// 1. 创建路由
	router := newTestRouter()

	// 2. 创建模拟 POST 请求
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/health", nil)

	// 3. 交给路由处理
	router.ServeHTTP(recorder, request)

	// 4. 检查状态码
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf(
			"预期状态码 %d，实际为 %d",
			http.StatusMethodNotAllowed,
			recorder.Code,
		)
	}
}
