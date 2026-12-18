# Mock Provider 压测基线

## 测试环境

- 环境：Windows 本机
- Provider：Mock Provider
- API Key 鉴权：开启
- Redis 限流：关闭
- 熔断器：关闭
- 日志级别：`warn`
- 压测客户端与目标服务运行在同一台机器

## 压测工具

脚本：

```text
scripts/loadtest/main.go
```

普通请求：

```powershell
go run ./scripts/loadtest `
  -url http://127.0.0.1:18090/v1/chat/completions `
  -concurrency 50 `
  -requests 5000 `
  -api-key d14-key
```

流式请求：

```powershell
go run ./scripts/loadtest `
  -url http://127.0.0.1:18090/v1/chat/completions `
  -concurrency 10 `
  -requests 60 `
  -stream `
  -api-key d14-key
```

## 测试结果

测试对非流式校验 JSON 结构和 Content-Type；流式要求收到完整 done: [DONE]、没有 error 事件且正常读到 EOF。HTTP 200 不再单独代表请求成功。相同的成功样本用于两个延迟分位数。

### 测试对比

| 指标 | 非流式（5000 请求、50 并发） | 流式（60 请求、10 并发） |
| --- | --- | --- |
| duration | 131 ms | 3.624 s |
| RPS | 38312.88 | 16.56 |
| success / error | 5000 / 0 | 60 / 0 |
| error_rate | 0.0000% | 0.0000% |
| success_latency P50 / P95 / P99 | 1.0338 / 3.5013 / 5.7198 ms | 602.7925 / 609.6448 / 610.1565 ms |
| response_header_latency P50 / P95 / P99 | 0.8753 / 3.293 / 5.2284 ms | 201.5983 / 208.8473 / 208.8473 ms |
| HTTP 状态码计数 | 200: 5000 | 200: 60 |

### 正常非流式原始输出

```text
requests=5000 concurrency=50 stream=false
duration=131ms rps=38312.88
success=5000 error=0 error_rate=0.0000%
success_latency_p50=1.0338ms success_latency_p95=3.5013ms success_latency_p99=5.7198ms
response_header_latency_p50=875.3µs response_header_latency_p95=3.293ms response_header_latency_p99=5.2284ms
status_codes=map[200:5000]
```

### 正常 SSE 原始输出

```text
requests=60 concurrency=10 stream=true
duration=3.624s rps=16.56
success=60 error=0 error_rate=0.0000%
success_latency_p50=602.7925ms success_latency_p95=609.6448ms success_latency_p99=610.1565ms
response_header_latency_p50=201.5983ms response_header_latency_p95=208.8473ms response_header_latency_p99=208.8473ms
status_codes=map[200:60]
```

两种模式均无失败请求，且同批成功样本的响应头耗时 P50/P95/P99 均不大于完整响应耗时对应分位数，计时逻辑符合预期。非流式此次测得约 3.83 万 RPS，SSE 的约 600 ms 完整耗时及约 200 ms 响应头耗时符合 Mock 分段输出节奏。

## SSE 超时故障注入

将 Gateway 模型总超时缩短至 350 ms、并发数 2、请求数 6，验证已经提交响应头后的失败是否能被识别。

```powershell
go run ./scripts/loadtest -url http://127.0.0.1:18090/v1/chat/completions -concurrency 2 -requests 6 -stream -api-key d14-key
```

实际输出：

```text
requests=6 concurrency=2 stream=true
duration=1.076s rps=5.57
success=0 error=6 error_rate=100.0000%
success_latency_p50=0s success_latency_p95=0s success_latency_p99=0s
response_header_latency_p50=0s response_header_latency_p95=0s response_header_latency_p99=0s
status_codes=map[200:6]
error_reasons=map[响应校验失败: SSE error: provider_timeout:6]
```

| 验收项 | 实际结果 |
| --- | --- |
| HTTP 200 数量 | 6/6 |
| 真正成功的流式请求 | 0/6 |
| 流式失败数 | 6/6 |
| 错误原因 | provider_timeout（6 次） |
| 成功延迟分位数 | 无成功样本 |

**结论：故障注入通过。** SSE 响应已经提交 HTTP 200 后不能再修改 HTTP 状态码，但服务端会通过流内 error 事件传递超时错误。测试能正确识别业务失败，不将 HTTP 200 误计为成功。这里 100% 错误率是故意注入故障后的预期结果，而非正常服务的错误率。6 个请求、2 并发、三批次约 350 ms，总耗时 1.076 s 也与预期相符。