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

	uiRecorder := httptest.NewRecorder()
	mux.ServeHTTP(
		uiRecorder,
		httptest.NewRequest(http.MethodGet, "/swagger/", nil),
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
