package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// validateResponse 不仅检查传输是否成功，还检查 HTTP 200 的业务响应契约
// 非 200 仍然读完响应体，由主程序按实际 HTTP 状态码统计失败
func validateResponse(resp *http.Response, stream bool) error {
	if resp.StatusCode != http.StatusOK {
		_, err := io.Copy(io.Discard, resp.Body)
		return err
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return fmt.Errorf("响应 Content-Type 无效")
	}

	if stream {
		if mediaType != "text/event-stream" {
			return fmt.Errorf("流式响应不是 text/event-stream")
		}
		return validateSSE(resp.Body)
	}

	if mediaType != "application/json" {
		return fmt.Errorf("非流式响应不是 application/json")
	}

	// 指针字段用于区分字段缺失与正常的空字符串或 0。
	var result struct {
		Provider *string         `json:"provider"`
		Model    *string         `json:"model"`
		Content  *string         `json:"content"`
		Error    json.RawMessage `json:"error"`
		Usage    *struct {
			InputTokens  *int `json:"input_tokens"`
			OutputTokens *int `json:"output_tokens"`
		} `json:"usage"`
	}

	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(&result); err != nil {
		return fmt.Errorf("解析聊天 JSON 失败: %w", err)
	}
	if result.Error != nil || result.Provider == nil || result.Model == nil ||
		result.Content == nil || result.Usage == nil ||
		result.Usage.InputTokens == nil || result.Usage.OutputTokens == nil {
		return fmt.Errorf("聊天 JSON 不符合成功响应结构")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("聊天 JSON 后存在额外数据或读取失败")
	}
	return nil
}

// validateSSE 逐行接收数据，按 SSE 空行边界解析事件；不是只搜索字符串
// 只有收到完整 done 事件，并正常读到 EOF，才认为请求成功
func validateSSE(body io.Reader) error {
	const maxEventSize = 1 << 20
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), maxEventSize)

	var event string
	var data []string
	var size int
	done := false

	for scanner.Scan() {
		line := scanner.Text()

		if line == "" {
			if len(data) == 0 {
				event = ""
				continue
			}
			if done {
				return fmt.Errorf("SSE done 后仍收到事件")
			}

			payload := strings.Join(data, "\n")
			switch event {
			case "", "message":
				var chunk struct {
					Delta *string `json:"delta"`
				}
				if err := json.Unmarshal([]byte(payload), &chunk); err != nil || chunk.Delta == nil {
					return fmt.Errorf("SSE message 格式无效")
				}
			case "done":
				if payload != "[DONE]" {
					return fmt.Errorf("SSE done 数据不是 [DONE]")
				}
				done = true
			case "error":
				var failure struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				}
				if err := json.Unmarshal([]byte(payload), &failure); err != nil || failure.Code == "" {
					return fmt.Errorf("SSE error 格式无效")
				}
				return fmt.Errorf("SSE error: %s", failure.Code)
			default:
				return fmt.Errorf("SSE 事件类型不符合网关契约")
			}

			event, data, size = "", nil, 0
			continue
		}

		// SSE 注释和 CRLF 行结束符由 Scanner/此处处理
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			size += len(value) + 1
			if size > maxEventSize {
				return fmt.Errorf("SSE 单个事件过大")
			}
			data = append(data, value)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("读取 SSE 失败: %w", err)
	}
	if len(data) != 0 || event != "" {
		return fmt.Errorf("SSE 存在未结束的事件")
	}
	if !done {
		return fmt.Errorf("SSE 未收到完整的 done: [DONE] 事件")
	}
	return nil
}
