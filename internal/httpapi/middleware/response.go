package middleware

import (
	"net/http"

	"llm-agent-gateway/internal/httpresponse"
)

// writeMiddlewareError 写入统一格式的 HTTP 错误响应
func writeMiddlewareError(
	w http.ResponseWriter,
	status int,
	code string,
	message string,
) {
	httpresponse.WriteError(w, status, code, message)
}
