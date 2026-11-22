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
		t.Fatalf("ChatStream returned error: %v", err)
	}

	var deltas []string
	var receivedDone bool

	for event := range events {
		if event.Err != nil {
			t.Fatalf("unexpected stream error: %v", event.Err)
		}

		if event.Delta != "" {
			deltas = append(deltas, event.Delta)
		}

		if event.Done {
			receivedDone = true
		}
	}

	if len(deltas) == 0 {
		t.Fatal("expected at least one text delta")
	}

	if !receivedDone {
		t.Fatal("expected Done event")
	}
}

func TestMockProviderChatStreamCanceled(t *testing.T) {
	provider := MockProvider{}

	ctx, cancel := context.WithCancel(context.Background())

	events, err := provider.ChatStream(ctx, ChatRequest{})
	if err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	// 先接收一个事件，确保流已经启动
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("stream closed before first event")
		}
		if event.Err != nil {
			t.Fatalf("unexpected stream error: %v", event.Err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first event")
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
		t.Fatal("stream did not stop after context cancellation")
	}
}
