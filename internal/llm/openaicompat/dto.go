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

//type completionError struct {
//	Message string          `json:"message"`
//	Type    string          `json:"type"`
//	Code    json.RawMessage `json:"code"`
//}
//
//func toHTTPMessages(messages []llm.Message) []completionMessage {
//	result := make([]completionMessage, 0, len(messages))
//	for _, message := range messages {
//		result = append(result, completionMessage{
//			Role:    string(message.Role),
//			Content: message.Content,
//		})
//	}
//	return result
//}
