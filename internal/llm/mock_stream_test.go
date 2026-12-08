package llm

import (
	"context"
	"testing"
	"time"
)

func TestMockProviderChatStream(t *testing.T) {
	provider := MockProvider{}

	events, err := provider.ChatStream(context.Background(), ChatRequest{
		Model: "mock",
		Messages: []Message{
			{
				Role:    RoleUser,
				Content: "你好",
			},
		},
	})
	if err != nil {
		t.Fatalf("ChatStream 返回错误: %v", err)
	}

	var deltas []string
	var receivedDone bool

	for event := range events {
		if event.Err != nil {
			t.Fatalf("未预期的流式错误: %v", event.Err)
		}

		if event.Delta != "" {
			deltas = append(deltas, event.Delta)
		}

		if event.Done {
			receivedDone = true
		}
	}

	if len(deltas) == 0 {
		t.Fatal("预期至少收到一个文本增量")
	}

	if !receivedDone {
		t.Fatal("预期收到 Done 事件")
	}
}

func TestMockProviderChatStreamCanceled(t *testing.T) {
	provider := MockProvider{}

	ctx, cancel := context.WithCancel(context.Background())

	events, err := provider.ChatStream(ctx, ChatRequest{})
	if err != nil {
		t.Fatalf("ChatStream 返回错误: %v", err)
	}

	// 先接收一个事件，确保流已经启动
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("流在第一个事件前关闭")
		}
		if event.Err != nil {
			t.Fatalf("未预期的流式错误: %v", event.Err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待第一个流式事件超时")
	}

	// 模拟客户端取消请求
	cancel()

	// Provider 应当停止生成并关闭 channel
	select {
	case _, ok := <-events:
		if ok {
			// 如果还有缓冲事件，继续等待 channel 关闭
			for range events {
			}
		}
	case <-time.After(1 * time.Second):
		t.Fatal("context 取消后流未停止")
	}
}
