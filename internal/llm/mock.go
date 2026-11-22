package llm

import (
	"context"
	"fmt"
	"time"
)

// MockProvider 是一个不访问真实模型的模拟实现
type MockProvider struct{}

// Name 返回Provider名称
func (m MockProvider) Name() string {
	return "mock"
}

// Chat 模拟模型对话调用
func (m MockProvider) Chat(
	ctx context.Context,
	req ChatRequest,
) (ChatResponse, error) { //同时返回结果和错误：成功时返回响应和 nil；失败时返回空响应和具体错误

	//检查请求是否已经被取消，如果上游取消了请求，mock就不再继续返回成功结果
	if err := ctx.Err(); err != nil {
		return ChatResponse{}, err
	}

	//获取用户最后一条消息
	var userMessage string

	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == RoleUser {
			userMessage = req.Messages[i].Content
			break
		}
	}

	return ChatResponse{
		Content:  fmt.Sprintf("Mock reply：收到的消息：%s", userMessage),
		Provider: m.Name(),
		Model:    req.Model,
		Usage:    Usage{},
	}, nil
}

// 编译期检查：确保 MockProvider实现了 Provider
var _ Provider = MockProvider{}

// ChatStream 模拟模型的流式输出
/*
流式调用是逐段产生内容的，用 channel + goroutine 来模拟这个过程：
1.Provider 创建一个 channel
2.Provider 启动 goroutine，模拟模型逐段生成文本
3.每生成一段，就通过 channel 发送一个 StreamEvent
4.全部发送完成后，发送结束事件，并关闭 channel
5.如果请求上下文被取消，就停止生成并关闭 channel

注意：
channel 由 Provider 创建，也由 Provider 负责关闭
Gateway 和 Handler 只负责接收事件，不负责关闭 channel
*/
func (MockProvider) ChatStream(
	ctx context.Context,
	req ChatRequest,
) (<-chan StreamEvent, error) {
	// 如果请求在启动时就已经被取消，直接返回错误
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 创建一个无缓冲 channel
	events := make(chan StreamEvent)

	// 使用 goroutine 模拟模型持续生成内容
	go func() {
		// 无论正常结束还是提前退出，都关闭 channel
		defer close(events)

		// 模拟模型分三段生成文本
		chunks := []string{
			"Mock reply: ",
			"收到你的消息",
			"，这是流式输出。",
		}

		for _, chunk := range chunks {
			// 模拟模型生成内容需要的时间
			timer := time.NewTimer(200 * time.Millisecond)

			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}

			// 将本次生成的文本片段发送给消费者
			// 如果客户端已经断开，会触发 ctx.Done()
			// 能让 Provider 在请求取消时退出，避免 goroutine 永久阻塞在 channel 发送操作上而泄露
			select {
			case <-ctx.Done():
				return
			case events <- StreamEvent{
				Delta: chunk,
			}:
			}
		}

		// 所有文本片段发送完毕，发送结束事件
		select {
		case <-ctx.Done():
			return
		case events <- StreamEvent{
			Done: true,
			Usage: &Usage{
				InputTokens:  6,
				OutputTokens: 8,
			},
		}:
		}
	}()

	return events, nil
}
