package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestValidateResponse(t *testing.T) {
	const jsonOK = `{"provider":"mock","model":"mock","content":"hello","usage":{"input_tokens":0,"output_tokens":0}}`
	const message = "event: message\ndata: {\"delta\":\"hello\"}\n\n"
	const done = "event: done\ndata: [DONE]\n\n"
	const streamError = "event: error\ndata: {\"code\":\"provider_timeout\",\"message\":\"模型服务请求超时\"}\n\n"

	tests := []struct {
		name        string
		stream      bool
		contentType string
		body        string
		wantError   bool
	}{
		{"正常 JSON", false, "application/json; charset=utf-8", jsonOK, false},
		{"JSON 缺字段", false, "application/json", `{"content":"hello"}`, true},
		{"JSON 多余数据", false, "application/json", jsonOK + "{}", true},
		{"JSON 错误", false, "application/json", `{"error":{"code":"internal_error"}}`, true},
		{"JSON Content-Type 错误", false, "text/plain", jsonOK, true},
		{"正常 SSE", true, "text/event-stream", message + done, false},
		{"CRLF 和注释", true, "text/event-stream; charset=utf-8", ": heartbeat\r\n\r\n" + strings.ReplaceAll(message+done, "\n", "\r\n"), false},
		{"SSE error", true, "text/event-stream", message + streamError, true},
		{"SSE 没有 done", true, "text/event-stream", message, true},
		{"SSE done 帧缺空行", true, "text/event-stream", message + strings.TrimSuffix(done, "\n"), true},
		{"SSE 假 done", true, "text/event-stream", "event: message\ndata: {\"delta\":\"[DONE]\"}\n\n", true},
		{"SSE 错误数据", true, "text/event-stream", "event: message\ndata: {}\n\n" + done, true},
		{"SSE done 后有错误", true, "text/event-stream", done + streamError, true},
		{"SSE 响应类型错误", true, "application/json", jsonOK, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{tt.contentType}},
				Body:       io.NopCloser(strings.NewReader(tt.body)),
			}
			defer resp.Body.Close()
			err := validateResponse(resp, tt.stream)
			if (err != nil) != tt.wantError {
				t.Fatalf("wantError=%t, err=%v", tt.wantError, err)
			}
		})
	}
}
