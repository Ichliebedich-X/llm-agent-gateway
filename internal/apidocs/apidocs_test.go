package apidocs

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSwaggerDocsRoutes(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux)

	specRecorder := httptest.NewRecorder()
	mux.ServeHTTP(
		specRecorder,
		httptest.NewRequest(http.MethodGet, "/swagger/openapi.yaml", nil),
	)
	if specRecorder.Code != http.StatusOK {
		t.Fatalf("预期 OpenAPI 状态码 200，实际为 %d", specRecorder.Code)
	}
	if !strings.Contains(specRecorder.Header().Get("Content-Type"), "application/yaml") {
		t.Fatal("OpenAPI 应提供 YAML Content-Type")
	}
	spec := specRecorder.Body.String()
	if !strings.Contains(spec, "openapi: 3.0.3") ||
		!strings.Contains(spec, "/v1/chat/completions") {
		t.Fatal("OpenAPI 文档缺少接口定义")
	}
	if !strings.Contains(spec, "securitySchemes:") ||
		!strings.Contains(spec, "- GatewayApiKey: []") {
		t.Fatal("OpenAPI 文档缺少 API Key security 定义")
	}
	if strings.Contains(spec, "      parameters:\n        - in: header") {
		t.Fatal("OpenAPI 不应同时重复定义 X-API-Key header 参数")
	}
	if !strings.Contains(spec, "X-API-Key 认证始终开启，Redis 限流是可选功能") {
		t.Fatal("OpenAPI 应准确说明认证和限流的关系")
	}
	for _, status := range []string{
		`"400":`,
		`"401":`,
		`"405":`,
		`"413":`,
		`"429":`,
		`"500":`,
		`"501":`,
		`"502":`,
		`"503":`,
		`"504":`,
	} {
		if !strings.Contains(spec, status) {
			t.Fatalf("OpenAPI 缺少状态码 %s", status)
		}
	}

	redirectRecorder := httptest.NewRecorder()
	mux.ServeHTTP(redirectRecorder, httptest.NewRequest(http.MethodGet, "/swagger", nil))
	if redirectRecorder.Code != http.StatusMovedPermanently || redirectRecorder.Header().Get("Location") != "/swagger/" {
		t.Fatal("无尾斜杠路径应重定向到调试台")
	}

	consoleRecorder := httptest.NewRecorder()
	mux.ServeHTTP(consoleRecorder, httptest.NewRequest(http.MethodGet, "/swagger/", nil))
	if consoleRecorder.Code != http.StatusOK || !strings.Contains(consoleRecorder.Body.String(), "接口调试台") {
		t.Fatal("中文调试台未正确注册")
	}
	console := consoleRecorder.Body.String()
	for _, token := range []string{"id=\"scenario\"", "id=\"streamMode\"", "id=\"apiKey\"", "getReader()", "requestId", "reference"} {
		if !strings.Contains(console, token) {
			t.Fatalf("调试台缺少功能标识 %q", token)
		}
	}
	if !strings.Contains(consoleRecorder.Header().Get("Content-Type"), "text/html") {
		t.Fatal("调试台应提供 HTML Content-Type")
	}
	notFoundRecorder := httptest.NewRecorder()
	mux.ServeHTTP(notFoundRecorder, httptest.NewRequest(http.MethodGet, "/swagger/unknown", nil))
	if notFoundRecorder.Code != http.StatusNotFound {
		t.Fatal("未知文档路径应返回 404")
	}

	for _, token := range []string{"text/event-stream", "invalid_json", "stream_not_supported", "provider_rate_limited", "provider_authentication_failed", "event: error", "[DONE]"} {
		if !strings.Contains(spec, token) {
			t.Fatalf("OpenAPI 缺少契约说明 %q", token)
		}
	}
	uiRecorder := httptest.NewRecorder()
	mux.ServeHTTP(
		uiRecorder,
		httptest.NewRequest(http.MethodGet, "/swagger/reference", nil),
	)
	if uiRecorder.Code != http.StatusOK {
		t.Fatalf("预期 Swagger UI 状态码 200，实际为 %d", uiRecorder.Code)
	}
	if !strings.Contains(uiRecorder.Body.String(), "SwaggerUIBundle") {
		t.Fatal("Swagger UI 页面内容不正确")
	}
	if !strings.Contains(uiRecorder.Body.String(), `url: "openapi.yaml"`) {
		t.Fatal("Swagger UI 应使用相对路径加载同目录 OpenAPI 文档")
	}
}
