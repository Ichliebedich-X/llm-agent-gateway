package config

import "testing"

// 启用熔断时，非法阈值和冷却时间必须阻止启动
func TestBreakerConfigValidation(t *testing.T) {
	t.Setenv("MODEL_PROVIDER", "mock")
	t.Setenv("RATE_LIMIT_ENABLED", "false")
	t.Setenv("GATEWAY_API_KEY", "test-gateway-key")
	t.Setenv("BREAKER_ENABLED", "true")
	t.Setenv("BREAKER_FAILURE_THRESHOLD", "0")
	t.Setenv("BREAKER_OPEN_TIMEOUT", "30s")

	if _, err := Load(); err == nil {
		t.Fatal("启用熔断但阈值为 0 时应返回配置错误")
	}

	t.Setenv("BREAKER_FAILURE_THRESHOLD", "5")
	t.Setenv("BREAKER_OPEN_TIMEOUT", "0s")

	if _, err := Load(); err == nil {
		t.Fatal("启用熔断但冷却时间为 0 时应返回配置错误")
	}
}

// 关闭熔断时，不应因为熔断参数为空而阻止服务启动
func TestBreakerConfigDisabled(t *testing.T) {
	t.Setenv("MODEL_PROVIDER", "mock")
	t.Setenv("RATE_LIMIT_ENABLED", "false")
	t.Setenv("GATEWAY_API_KEY", "test-gateway-key")
	t.Setenv("BREAKER_ENABLED", "false")
	t.Setenv("BREAKER_FAILURE_THRESHOLD", "0")
	t.Setenv("BREAKER_OPEN_TIMEOUT", "0s")

	if _, err := Load(); err != nil {
		t.Fatalf("关闭熔断时不应阻止启动，实际错误为 %v", err)
	}
}

// 确认关闭限流时仍然必须配置 API Key
func TestGatewayAPIKeyRequiredWhenRateLimitDisabled(t *testing.T) {
	t.Setenv("MODEL_PROVIDER", "mock")
	t.Setenv("RATE_LIMIT_ENABLED", "false")
	t.Setenv("GATEWAY_API_KEY", "")

	if _, err := Load(); err == nil {
		t.Fatal("未配置 GATEWAY_API_KEY 时应返回配置错误")
	}
}
