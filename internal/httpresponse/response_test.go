package httpresponse

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteError(t *testing.T) {
	recorder := httptest.NewRecorder()

	const (
		wantStatus  = http.StatusTooManyRequests
		wantCode    = "rate_limited"
		wantMessage = "请求过于频繁"
	)

	// 调用统一错误响应方法
	WriteError(
		recorder,
		wantStatus,
		wantCode,
		wantMessage,
	)

	// 验证 HTTP 状态码
	if recorder.Code != wantStatus {
		t.Fatalf(
			"状态码不正确，期望 %d，实际 %d",
			wantStatus,
			recorder.Code,
		)
	}

	// 验证 Content-Type
	wantContentType := "application/json; charset=utf-8"
	gotContentType := recorder.Header().Get("Content-Type")

	if gotContentType != wantContentType {
		t.Fatalf(
			"Content-Type 不正确，期望 %q，实际 %q",
			wantContentType,
			gotContentType,
		)
	}

	// 验证响应体是否为合法 JSON
	var response ErrorResponse

	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("响应体不是合法 JSON: %v", err)
	}

	// 验证错误码
	if response.Error.Code != wantCode {
		t.Fatalf(
			"错误码不正确，期望 %q，实际 %q",
			wantCode,
			response.Error.Code,
		)
	}

	// 验证错误信息
	if response.Error.Message != wantMessage {
		t.Fatalf(
			"错误信息不正确，期望 %q，实际 %q",
			wantMessage,
			response.Error.Message,
		)
	}
}
