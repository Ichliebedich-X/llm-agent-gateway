package openaicompat

// chatCompletionRequest 表示发送给上游模型的请求结构，OpenAI-compatible 协议请求，不是项目内部请求结构
type chatCompletionRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
	Stream    bool          `json:"stream,omitempty"`
}

// chatMessage 表示上游 API 中的一条对话消息
type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatCompletionResponse 表示上游普通聊天响应
type chatCompletionResponse struct {
	ID      string       `json:"id"`
	Model   string       `json:"model"`
	Choices []chatChoice `json:"choices"`
	Usage   *chatUsage   `json:"usage,omitempty"`
}

// chatChoice 表示模型生成的一条候选回答
type chatChoice struct {
	Index   int          `json:"index"`
	Message *chatMessage `json:"message,omitempty"`
}

// chatUsage 表示上游返回的 Token 用量
type chatUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// chatCompletionChunk 表示上游 SSE 流式响应中的一块流式数据
type chatCompletionChunk struct {
	Error   *struct{}         `json:"error,omitempty"` // 上游错误对象，存在时不得视为正常增量
	ID      string            `json:"id"`
	Model   string            `json:"model"`
	Choices []chatChunkChoice `json:"choices"`
	Usage   *chatUsage        `json:"usage,omitempty"` //使用指针是为了区分上游没有提供 Usage 和提供了一个具体的用量对象
}

// chatChunkChoice 表示流式响应中的一条候选内容
type chatChunkChoice struct {
	Index int            `json:"index"`
	Delta chatChunkDelta `json:"delta"`
}

// chatChunkDelta 表示本次增量生成的内容
type chatChunkDelta struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}
