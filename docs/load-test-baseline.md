# Mock Provider 压测基线

## 测试环境

- 环境：Windows 本机
- 服务：`go 1.26`、同一台机器上的本地 HTTP Server
- Provider：Mock Provider
- API Key 鉴权：开启
- Redis 限流：关闭
- 熔断器：开启，但压测中未触发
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

## 普通响应结果

```text
requests=5000 concurrency=50 stream=false
duration=128ms rps=39015.07
success=5000 error=0 error_rate=0.0000%
p50=1.0042ms p95=3.7381ms p99=4.8194ms
ttfb_p50=908.2µs ttfb_p95=3.6866ms ttfb_p99=4.786ms
status_codes=map[200:5000]
server_max_working_set_mb=20.7
server_cpu_seconds=0.031
server_cpu_percent_of_wall=5.44
```

结论：

- 5000 个请求全部返回 `200`。
- 错误率为 0。
- P95 约 3.74ms，P99 约 4.82ms。
- 观测到的进程峰值工作集约 20.7 MB。

## SSE 流式响应结果

```text
requests=60 concurrency=10 stream=true
duration=3.616s rps=16.59
success=60 error=0 error_rate=0.0000%
p50=602.5795ms p95=603.9064ms p99=603.9064ms
ttfb_p50=201.2418ms ttfb_p95=203.2326ms ttfb_p99=203.2326ms
status_codes=map[200:60]
server_max_working_set_mb=20.5
server_cpu_seconds=0.031
server_cpu_percent_of_wall=0.77
```

解释：

- `p50/p95/p99` 是完整响应耗时，包含读取完 SSE 流。
- `ttfb_*` 是从发送请求到收到首片段的时间。
- Mock 流每 200ms 产生一个片段，共三个片段，所以总耗时约 600ms 是预期行为。
- 60 个流式请求全部成功，错误率为 0。

## 资源占用口径

资源数据通过 PowerShell 每 20ms 读取服务进程：

- 峰值工作集：`WorkingSet64`
- CPU 时间：`TotalProcessorTime` 在采样区间内的增量
- CPU 占墙钟比例：采样区间 CPU 时间增量 ÷ 压测总墙钟时间

这是近似观测值，不是 Windows Performance Monitor 的严格平均值。

## 当前限制

- 压测客户端和服务端共享同一台机器，客户端会竞争 CPU、网络和调度资源。
- Mock Provider 不访问 DeepSeek，因此不能代表真实模型延迟。
- 普通响应压测未读取复杂业务数据库或 Redis 限流，因为本次目标是隔离 Mock Gateway 基线。
- SSE 基线只使用 60 个请求和 10 并发，用于验证流式吞吐和片段延迟，不是最大容量结论。
