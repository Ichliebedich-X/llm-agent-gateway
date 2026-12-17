package httpresponse

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// ErrorResponse 表示统一的 HTTP 错误响应
type ErrorResponse struct {
	Error APIError `json:"error"`
}

// APIError 表示具体的错误信息
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// WriteError 写入统一格式的 JSON 错误响应
func WriteError(
	w http.ResponseWriter,
	status int,
	code string,
	message string,
) {
	response := ErrorResponse{
		Error: APIError{
			Code:    code,
			Message: message,
		},
	}

	data, err := json.Marshal(response)
	if err != nil {
		slog.Error("序列化 HTTP 错误响应失败", "err", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError),
			http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)

	if _, err := w.Write(data); err != nil {
		slog.Error("写入 HTTP 错误响应失败", "err", err)
	}
}
