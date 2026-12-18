package main

import (
	"bytes"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"sync"
	"time"
)

type sample struct {
	latency               time.Duration
	responseHeaderLatency time.Duration
	status                int
	err                   error
}

func main() {
	targetURL := flag.String("url", "http://127.0.0.1:8080/v1/chat/completions", "target URL")
	concurrency := flag.Int("concurrency", 20, "concurrent workers")
	requests := flag.Int("requests", 1000, "total requests")
	stream := flag.Bool("stream", false, "use SSE stream=true request")
	apiKey := flag.String("api-key", "", "gateway X-API-Key")
	flag.Parse()

	if *concurrency < 1 || *requests < 1 {
		fmt.Fprintln(os.Stderr, "concurrency 和 requests 必须大于 0")
		os.Exit(2)
	}

	parsedURL, err := url.ParseRequestURI(*targetURL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		fmt.Fprintln(os.Stderr, "url 必须是包含 scheme 和 host 的完整 HTTP URL")
		os.Exit(2)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		fmt.Fprintln(os.Stderr, "url 仅支持 http 或 https")
		os.Exit(2)
	}

	body := []byte(fmt.Sprintf(
		`{"model":"mock","stream":%t,"max_tokens":16,"messages":[{"role":"user","content":"load test"}]}`,
		*stream,
	))

	transport := &http.Transport{
		MaxIdleConns:        *concurrency * 2,
		MaxIdleConnsPerHost: *concurrency,
		MaxConnsPerHost:     *concurrency,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	jobs := make(chan struct{}, *requests)
	results := make(chan sample, *requests)

	var workers sync.WaitGroup
	for i := 0; i < *concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()

			for range jobs {
				req, err := http.NewRequest(
					http.MethodPost,
					*targetURL,
					bytes.NewReader(body),
				)
				if err != nil {
					results <- sample{err: fmt.Errorf("构造请求失败: %w", err)}
					continue
				}

				req.Header.Set("Content-Type", "application/json")
				if *apiKey != "" {
					req.Header.Set("X-API-Key", *apiKey)
				}
				if *stream {
					req.Header.Set("Accept", "text/event-stream")
				}

				requestStart := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					results <- sample{
						latency: time.Since(requestStart),
						err:     fmt.Errorf("发送请求失败: %w", err),
					}
					continue
				}

				headerLatency := time.Since(requestStart)
				readErr := validateResponse(resp, *stream)
				closeErr := resp.Body.Close()

				if readErr != nil {
					results <- sample{
						latency:               time.Since(requestStart),
						responseHeaderLatency: headerLatency,
						status:                resp.StatusCode,
						err:                   fmt.Errorf("响应校验失败: %w", readErr),
					}
					continue
				}
				if closeErr != nil {
					results <- sample{
						latency:               time.Since(requestStart),
						responseHeaderLatency: headerLatency,
						status:                resp.StatusCode,
						err:                   fmt.Errorf("关闭响应体失败: %w", closeErr),
					}
					continue
				}

				results <- sample{
					latency:               time.Since(requestStart),
					responseHeaderLatency: headerLatency,
					status:                resp.StatusCode,
				}
			}
		}()
	}

	start := time.Now()
	for i := 0; i < *requests; i++ {
		jobs <- struct{}{}
	}
	close(jobs)

	go func() {
		workers.Wait()
		close(results)
	}()

	successCount := 0
	errorCount := 0
	successLatencies := make([]time.Duration, 0, *requests)
	responseHeaderLatencies := make([]time.Duration, 0, *requests)
	statusCounts := make(map[int]int)
	errorReasons := make(map[string]int)

	for result := range results {
		if result.status != 0 {
			statusCounts[result.status]++
		} else if result.err != nil {
			statusCounts[0]++
		}

		if result.err != nil {
			errorCount++
			errorReasons[result.err.Error()]++
			continue
		}

		if result.status != http.StatusOK {
			errorCount++
			errorReasons[fmt.Sprintf("HTTP status %d", result.status)]++
			continue
		}

		successCount++
		successLatencies = append(successLatencies, result.latency)
		// 两组分位数必须基于同一批成功请求
		responseHeaderLatencies = append(responseHeaderLatencies, result.responseHeaderLatency)
	}

	elapsed := time.Since(start)
	if elapsed <= 0 {
		fmt.Fprintln(os.Stderr, "测试耗时异常，无法计算 RPS")
		os.Exit(1)
	}

	fmt.Printf(
		"requests=%d concurrency=%d stream=%t\n",
		*requests,
		*concurrency,
		*stream,
	)
	fmt.Printf(
		"duration=%s rps=%.2f\n",
		elapsed.Round(time.Millisecond),
		float64(*requests)/elapsed.Seconds(),
	)
	fmt.Printf(
		"success=%d error=%d error_rate=%.4f%%\n",
		successCount,
		errorCount,
		float64(errorCount)*100/float64(*requests),
	)
	sort.Slice(successLatencies, func(i, j int) bool { return successLatencies[i] < successLatencies[j] })
	sort.Slice(responseHeaderLatencies, func(i, j int) bool { return responseHeaderLatencies[i] < responseHeaderLatencies[j] })

	fmt.Printf(
		"success_latency_p50=%s success_latency_p95=%s success_latency_p99=%s\n",
		percentile(successLatencies, 0.50),
		percentile(successLatencies, 0.95),
		percentile(successLatencies, 0.99),
	)
	fmt.Printf(
		"response_header_latency_p50=%s response_header_latency_p95=%s response_header_latency_p99=%s\n",
		percentile(responseHeaderLatencies, 0.50),
		percentile(responseHeaderLatencies, 0.95),
		percentile(responseHeaderLatencies, 0.99),
	)
	fmt.Printf("status_codes=%v\n", statusCounts)
	if len(errorReasons) > 0 {
		fmt.Printf("error_reasons=%v\n", errorReasons)
	}
}

// percentile 使用 nearest-rank 方法：ceil(p*n)-1。
// 调用前会对 values 排序；空样本返回 0。
func percentile(values []time.Duration, ratio float64) time.Duration {
	if len(values) == 0 {
		return 0
	}
	if ratio <= 0 {
		return values[0]
	}
	if ratio >= 1 {
		return values[len(values)-1]
	}

	index := int(math.Ceil(float64(len(values))*ratio)) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(values) {
		index = len(values) - 1
	}
	return values[index]
}
