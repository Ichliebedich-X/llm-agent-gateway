package requestid

import (
	"context"
	"testing"
)

func TestRequestIDContext(t *testing.T) {
	ctx := WithContext(context.Background(), "request-123")
	if got := FromContext(ctx); got != "request-123" {
		t.Fatalf("预期 request_id 为 request-123，实际为 %q", got)
	}

	if got := FromContext(context.Background()); got != "" {
		t.Fatalf("没有 request_id 时应返回空字符串，实际为 %q", got)
	}
}

func TestGenerateRequestID(t *testing.T) {
	first, err := Generate()
	if err != nil {
		t.Fatalf("生成 request_id 失败: %v", err)
	}

	second, err := Generate()
	if err != nil {
		t.Fatalf("生成第二个 request_id 失败: %v", err)
	}

	if len(first) != 32 {
		t.Fatalf("request_id 长度应为 32，实际为 %d", len(first))
	}
	if first == second {
		t.Fatal("连续生成的 request_id 不应相同")
	}
	for _, char := range first {
		if !((char >= '0' && char <= '9') ||
			(char >= 'a' && char <= 'f')) {
			t.Fatalf("request_id 包含非法字符: %q", char)
		}
	}
}
