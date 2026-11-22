package llm

import "context"

// Provider 定义模型供应商需要实现的统一能力
type Provider interface {
	//Name 返回 Provider的名称
	Name() string

	//Chat 执行普通非流式调用，返回完整响应
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)

	//ChatStream 执行流式调用，持续返回增量事件
	//返回的 channel 由 Provider 创建并负责关闭
	ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) //<-chan StreamEvent 表示只允许接收数据的 channel
	/*注意：
	ChatStream 返回的 error：表示流还没开始就调用失败，例如参数不合法
	StreamEvent.Err：表示流已经开始，但中途发生了错误
	*/
}
