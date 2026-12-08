package providerfactory

import (
	"fmt"

	"llm-agent-gateway/internal/config"
	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/llm/openaicompat"
)

// New 根据配置创建统一的模型 Provider
// Provider只负责选择和构造实现，不负责发送模型请求
func New(cfg *config.Config) (llm.Provider, error) {
	if cfg == nil {
		return nil, fmt.Errorf("配置不能为空")
	}

	switch cfg.ModelProvider {
	case "mock":
		return llm.MockProvider{}, nil

	case "openaicompat":
		return openaicompat.New(
			cfg.ModelBaseURL,
			cfg.ModelAPIKey,
			cfg.ProviderTimeout,
		), nil

	default:
		return nil, fmt.Errorf("不支持的模型服务提供方：%s", cfg.ModelProvider)
	}
}
