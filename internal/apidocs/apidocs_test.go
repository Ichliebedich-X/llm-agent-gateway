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
	if !strings.Contains(specRecorder.Body.String(), "openapi: 3.0.3") ||
		!strings.Contains(specRecorder.Body.String(), "/v1/chat/completions") {
		t.Fatal("OpenAPI 文档缺少接口定义")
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
