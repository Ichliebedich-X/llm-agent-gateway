// 接收 Gateway 返回的事件，将它们转换成 SSE 格式写入 HTTP 响应

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"llm-agent-gateway/internal/llm"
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
		log.Printf("chat stream initialization failed: %v", err)

		if errors.Is(err, context.DeadlineExceeded) {
			writeError(
				w,
				http.StatusGatewayTimeout,
				"provider_timeout",
				"provider request timed out",
			)
			return
		}

		writeError(
			w,
			http.StatusServiceUnavailable,
			"provider_unavailable",
			"provider is temporarily unavailable",
		)
		return
	}

	// 设置 SSE 响应头
	// 必须在第一次写入 Body 之前完成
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
			// Provider 关闭 channel，说明不会再产生事件
			if !ok {
				return
			}

			// 处理流式生成期间发生的错误
			if event.Err != nil {
				log.Printf("chat stream failed: %v", event.Err)

				errData := map[string]string{
					"code":    "stream_error",
					"message": "stream generation failed",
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
			}

			// 普通文本增量事件
			if event.Delta != "" {
				data := StreamMessage{
					Delta: event.Delta,
				}

				if err := writeSSEEvent(w, controller, "message", data); err != nil {
					log.Printf("write SSE event failed: %v", err)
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
		return fmt.Errorf("marshal SSE data: %w", err)
	}

	if _, err := fmt.Fprintf(
		w,
		"event: %s\ndata: %s\n\n",
		eventName,
		encoded,
	); err != nil {
		return fmt.Errorf("write SSE event: %w", err)
	}

	if err := controller.Flush(); err != nil {
		return fmt.Errorf("flush SSE event: %w", err)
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
		return fmt.Errorf("write SSE event: %w", err)
	}

	if err := controller.Flush(); err != nil {
		return fmt.Errorf("flush SSE event: %w", err)
	}

	return nil
}
