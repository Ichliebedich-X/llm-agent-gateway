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
  -api-key xxx-key
```

流式请求：

```powershell
go run ./scripts/loadtest `
  -url http://127.0.0.1:18090/v1/chat/completions `
  -concurrency 10 `
  -requests 60 `
  -stream `
  -api-key xxx-key
```

## 非流式响应结果

```text
requests=5000 concurrency=50 stream=false
duration=157ms rps=31787.99
success=5000 error=0 error_rate=0.0000%
success_latency_p50=1.1094ms success_latency_p95=4.2669ms success_latency_p99=6.4774ms
response_header_latency_p50=1.2695ms response_header_latency_p95=4.3198ms response_header_latency_p99=6.6268ms
status_codes=map[200:5000]
```

结论：

- 本轮共发送 5000 个非流式请求，5000 个请求全部成功，HTTP 状态码均为 `200`。
- 错误率为 `0.0000%`。
- 吞吐量约为 `31,787.99 RPS`。
- 成功请求完整响应耗时：P50 为 `1.1094ms`，P95 为 `4.2669ms`，P99 为 `6.4774ms`。
- 收到 HTTP 响应头的耗时：P50 为 `1.2695ms`，P95 为 `4.3198ms`，P99 为 `6.6268ms`。

## SSE 流式响应结果

```text
requests=60 concurrency=10 stream=true
duration=3.615s rps=16.60
success=60 error=0 error_rate=0.0000%
success_latency_p50=602.0917ms success_latency_p95=604.3198ms success_latency_p99=604.3198ms
response_header_latency_p50=201.1928ms response_header_latency_p95=203.0998ms response_header_latency_p99=203.0998ms
status_codes=map[200:60]
```

结论与解释：

- 本轮共发送 60 个 SSE 流式请求，60 个请求全部成功，HTTP 状态码均为 `200`。
- 错误率为 `0.0000%`，吞吐量约为 `16.60 RPS`。
- 成功请求完整响应耗时：P50 为 `602.0917ms`，P95/P99 均为 `604.3198ms`。
- 收到 HTTP 响应头的耗时：P50 为 `201.1928ms`，P95 为 `203.0998ms`，P99 为 `203.0998ms`。
- `success_latency_*` 统计完整响应耗时，流式请求需要等到 SSE 响应读取完成，因此包含整个流的传输时间。
- `response_header_latency_*` 统计从发起请求到收到 HTTP 响应头的耗时，不等同于收到第一个 SSE 数据片段的时间。
- Mock 流的响应耗时受模拟片段生成逻辑影响，不能据此推断真实模型推理延迟。

## 当前限制与结果解读

- 压测客户端和服务端运行在同一台机器上，客户端会与服务端竞争 CPU、网络和调度资源；因此结果不等同于独立压测机环境下的服务端性能。
- Mock Provider 不访问真实模型服务，测试结果主要用于观察 Gateway 自身请求处理、鉴权、中间件和流式转发链路的基础开销，不能代表 DeepSeek 等真实模型的推理延迟或真实服务吞吐量。
- 本轮关闭 Redis 限流，结果不包含 Redis 限流链路带来的额外开销。
- 非流式测试使用 50 并发、5000 个请求；SSE 测试使用 10 并发、60 个请求。两组测试参数不同，RPS 不宜直接作为同一负载条件下的横向比较。
- 本报告记录的是本轮指定参数下的压测观测值，不代表系统的最大承载能力。若要评估容量，还需要逐步提高并发、观察延迟分位数、错误率和资源占用的变化。
 