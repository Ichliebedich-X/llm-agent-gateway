package apidocs

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// 解析真实 OpenAPI YAML，可以发现错误码被放到错误状态码下等问题
func TestOpenAPIResponseContract(t *testing.T) {
	type media struct {
		Examples map[string]struct {
			Value yaml.Node `yaml:"value"`
		} `yaml:"examples"`
	}
	type response struct {
		Content map[string]media `yaml:"content"`
		Headers map[string]any   `yaml:"headers"`
	}
	var spec struct {
		Paths map[string]map[string]struct {
			Responses map[string]response   `yaml:"responses"`
			Security  []map[string][]string `yaml:"security"`
		} `yaml:"paths"`
	}

	if err := yaml.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("无法解析 OpenAPI: %v", err)
	}
	chat := spec.Paths["/v1/chat/completions"]["post"]
	if len(chat.Security) != 1 {
		t.Fatal("聊天接口必须声明 API Key 鉴权")
	}
	if _, ok := chat.Security[0]["GatewayApiKey"]; !ok {
		t.Fatal("聊天接口缺少 GatewayApiKey")
	}
	for _, path := range []string{"/health", "/ready"} {
		op, ok := spec.Paths[path]["get"]
		if !ok || len(op.Security) != 0 {
			t.Fatalf("%s 必须存在且不要求 API Key", path)
		}
		if _, ok := op.Responses["200"].Content["application/json"]; !ok {
			t.Fatalf("%s 缺少 JSON 200 响应", path)
		}
	}

	expected := map[string][]string{
		"400": {"invalid_json", "invalid_request"},
		"401": {"invalid_api_key"},
		"405": {"method_not_allowed"},
		"413": {"request_too_large"},
		"429": {"provider_rate_limited", "rate_limited"},
		"500": {"internal_error"},
		"501": {"stream_not_supported"},
		"502": {"provider_error"},
		"503": {"circuit_open", "provider_authentication_failed", "provider_unavailable", "rate_limiter_unavailable"},
		"504": {"provider_timeout"},
	}
	for status, want := range expected {
		examples := chat.Responses[status].Content["application/json"].Examples
		codes := make(map[string]bool)
		for _, example := range examples {
			var result struct {
				Error struct {
					Code    string `yaml:"code"`
					Message string `yaml:"message"`
				} `yaml:"error"`
			}
			if err := example.Value.Decode(&result); err != nil || result.Error.Code == "" || result.Error.Message == "" {
				t.Fatalf("HTTP %s 的错误示例无效: %v", status, err)
			}
			codes[result.Error.Code] = true
		}
		got := make([]string, 0, len(codes))
		for code := range codes {
			got = append(got, code)
		}
		sort.Strings(got)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("HTTP %s 错误码与实现不符: got=%v want=%v", status, got, want)
		}
	}

	okResponse := chat.Responses["200"]
	if _, ok := okResponse.Content["application/json"]; !ok {
		t.Fatal("HTTP 200 缺少普通 JSON")
	}
	sse, ok := okResponse.Content["text/event-stream"]
	if !ok {
		t.Fatal("HTTP 200 缺少 SSE")
	}
	for _, name := range []string{"Cache-Control", "X-Accel-Buffering"} {
		if _, ok := okResponse.Headers[name]; !ok {
			t.Fatalf("SSE 缺少响应头说明: %s", name)
		}
	}
	for _, name := range []string{"success", "timeout"} {
		example, ok := sse.Examples[name]
		if !ok {
			t.Fatalf("缺少 SSE %s 示例", name)
		}
		var text string
		if err := example.Value.Decode(&text); err != nil {
			t.Fatalf("SSE %s 示例不是文本: %v", name, err)
		}
		if !strings.HasSuffix(text, "\n\n") {
			t.Fatalf("SSE %s 示例缺少事件空行", name)
		}
		var terminal string
		frames := strings.Split(strings.TrimSuffix(text, "\n\n"), "\n\n")
		for _, frame := range frames {
			lines := strings.Split(frame, "\n")
			if terminal != "" || len(lines) != 2 || !strings.HasPrefix(lines[0], "event: ") ||
				!strings.HasPrefix(lines[1], "data: ") {
				t.Fatalf("SSE %s 示例帧不合法: %q", name, frame)
			}
			kind := strings.TrimPrefix(lines[0], "event: ")
			payload := strings.TrimPrefix(lines[1], "data: ")
			switch kind {
			case "message":
				var data struct {
					Delta string `json:"delta"`
				}
				if err := json.Unmarshal([]byte(payload), &data); err != nil || data.Delta == "" {
					t.Fatalf("SSE message 示例格式不合法")
				}
			case "done":
				if payload != "[DONE]" {
					t.Fatal("done 必须是没有引号的 [DONE]")
				}
				terminal = "done"
			case "error":
				var data struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				}
				if err := json.Unmarshal([]byte(payload), &data); err != nil || data.Code != "provider_timeout" || data.Message == "" {
					t.Fatal("timeout 示例必须为平铺的 provider_timeout 错误")
				}
				terminal = "error"
			default:
				t.Fatalf("未知事件 %q", kind)
			}
		}
		if (name == "success" && terminal != "done") || (name == "timeout" && terminal != "error") {
			t.Fatalf("SSE %s 示例终止事件错误: %s", name, terminal)
		}
	}
}
