// 接收 Gateway 返回的事件，将它们转换成 SSE 格式写入 HTTP 响应

package httpapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

// StreamMessage 表示 SSE 中一次文本增量事件的数据
type StreamMessage struct {
	Delta string `json:"delta"`
}

// handleChatStream 负责将 Gateway 的流式事件转换成 SSE 响应
/*
先调用 Gateway，再设置 SSE Header：因为 ChatStream() 可能在流启动前就返回错误
例如 Provider 暂时不可用。如果我们先写入 SSE 响应头，再发现启动失败，就不能再正常返回 JSON 格式的 503 了

调用 Gateway
    ↓
是否启动成功？
    ├── 否：返回 JSON 错误
    └── 是：设置 SSE Header
              ↓
           开始写事件
*/
func handleChatStream(
	w http.ResponseWriter,
	r *http.Request,
	gw StreamChatGateway,
	req llm.ChatRequest,
) {
	// 先向 Gateway 请求流
	// 如果这里直接返回错误，HTTP 响应还没有开始
	// 因此仍然可以返回普通 JSON 错误
	events, err := gw.ChatStream(r.Context(), req)
	if err != nil {
		errorCode := "internal_error"
		if code, ok := llm.ErrorCodeOf(err); ok {
			errorCode = string(code)
		}
		slog.Error(
			"聊天流初始化失败",
			"request_id", requestid.FromContext(r.Context()),
			"error_code", errorCode,
			"err", err,
		)
		writeProviderError(w, r, err)
		return
	}

	if events == nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部服务错误")
		return
	}

	// 流启动前尚未写入 HTTP 响应，因此可以正常返回 JSON 格式的错误及对应 429、502、503、504 等 HTTP 状态码
	// 流启动后 HTTP 响应头已经发送，无法再修改状态码，只能通过 SSE error 事件告诉客户端发生了什么错误
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	controller := http.NewResponseController(w)

	for {
		select {
		case <-r.Context().Done():
			// 客户端断开或请求被取消，停止消费
			return

		case event, ok := <-events:
			// 没有 Done/Err 就关闭 channel 是异常结束，而非正常完成
			// 客户端已断开时不再尝试写入
			if !ok {
				if r.Context().Err() == nil {
					_ = writeSSEEvent(w, controller, "error", map[string]string{
						"code":    "provider_error",
						"message": "模型服务返回异常",
					})
				}
				return
			}

			// 处理流式生成期间发生的普通错误
			if event.Err != nil {
				errorCode := "internal_error"
				if code, ok := llm.ErrorCodeOf(event.Err); ok {
					errorCode = string(code)
				}
				slog.Error(
					"聊天流生成失败",
					"request_id", requestid.FromContext(r.Context()),
					"error_code", errorCode,
					"err", event.Err,
				)

				info := classifyRequestProviderError(r, event.Err)
				if info.Canceled {
					return
				}

				code := info.Code
				message := info.Message

				// SSE 已经开始后不能再修改 HTTP 状态码，只通过业务错误码传递失败原因
				errData := map[string]string{
					"code":    code,
					"message": message,
				}

				if err := writeSSEEvent(w, controller, "error", errData); err != nil {
					return
				}
				return
			}

			// 正常结束事件
			if event.Done {
				if err := writeSSERawEvent(w, controller, "done", "[DONE]"); err != nil {
					return
				}
				// Done 表示流已经结束，不能继续等待 Provider 关闭 channel
				return
			}

			// 普通文本增量事件
			if event.Delta != "" {
				data := StreamMessage{
					Delta: event.Delta,
				}

				if err := writeSSEEvent(w, controller, "message", data); err != nil {
					slog.Error(
						"写入 SSE 事件失败",
						"request_id", requestid.FromContext(r.Context()),
						"err", err,
					)
					return
				}
			}
		}
	}
}

// writeSSEEvent 将数据编码成 SSE 格式并立即 Flush
/*
ResponseWriter.Write() 只是将数据写入响应流，不保证数据立即被发送给客户端
Flush() 会要求 HTTP 层尽快把当前缓冲内容推送出去
如果不 Flush，客户端可能等到整个响应结束才看到内容，那就失去了流式输出的意义
*/
func writeSSEEvent(
	w http.ResponseWriter,
	controller *http.ResponseController,
	eventName string,
	data any,
) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("序列化 SSE 数据失败: %w", err)
	}

	if _, err := fmt.Fprintf(
		w,
		"event: %s\ndata: %s\n\n",
		eventName,
		encoded,
	); err != nil {
		return fmt.Errorf("写入 SSE 事件失败: %w", err)
	}

	if err := controller.Flush(); err != nil {
		return fmt.Errorf("刷新 SSE 事件失败: %w", err)
	}

	return nil
}

// writeSSERawEvent 写入不需要 JSON 编码的 SSE 数据
func writeSSERawEvent(
	w http.ResponseWriter,
	controller *http.ResponseController,
	eventName string,
	data string,
) error {
	if _, err := fmt.Fprintf(
		w,
		"event: %s\ndata: %s\n\n",
		eventName,
		data,
	); err != nil {
		return fmt.Errorf("写入 SSE 事件失败: %w", err)
	}

	if err := controller.Flush(); err != nil {
		return fmt.Errorf("刷新 SSE 事件失败: %w", err)
	}

	return nil
}
