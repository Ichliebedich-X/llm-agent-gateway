package middleware

import (
	"log/slog"
	"net/http"
	"time"

	"llm-agent-gateway/internal/requestid"
)

// WithRequestID 为每个请求生成 request_id，写入 context 和响应 Header
// 并记录请求开始与结束的结构化日志
func WithRequestID(logger *slog.Logger, next http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID, err := requestid.Generate()
		if err != nil {
			logger.Error(
				"生成 request_id 失败",
				"method", r.Method,
				"path", r.URL.Path,
				"err", err,
			)
			writeMiddlewareError(w, http.StatusInternalServerError, "internal_error", "内部服务错误")
			return
		}

		start := time.Now()
		r = r.WithContext(requestid.WithContext(r.Context(), requestID))
		w.Header().Set("X-Request-ID", requestID)

		logger.Info(
			"HTTP 请求开始",
			"request_id", requestID,
			"method", r.Method,
			"path", r.URL.Path,
		)

		writer := &statusResponseWriter{
			ResponseWriter: w,
		}
		next.ServeHTTP(writer, r)

		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		logger.Info(
			"HTTP 请求完成",
			"request_id", requestID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

// Unwrap 让 http.ResponseController 能继续访问底层 ResponseWriter
// 从而保持 SSE 的 Flush 能力
func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
