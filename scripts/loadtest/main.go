package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"time"
)

type sample struct {
	latency time.Duration
	ttfb    time.Duration
	status  int
	err     error
}

func main() {
	url := flag.String("url", "http://127.0.0.1:8080/v1/chat/completions", "target URL")
	concurrency := flag.Int("concurrency", 20, "concurrent workers")
	requests := flag.Int("requests", 1000, "total requests")
	stream := flag.Bool("stream", false, "use SSE stream=true request")
	apiKey := flag.String("api-key", "", "gateway X-API-Key")
	flag.Parse()

	if *concurrency < 1 || *requests < 1 {
		fmt.Println("concurrency 和 requests 必须大于 0")
		return
	}

	body := fmt.Sprintf(
		`{"model":"mock","stream":%t,"max_tokens":16,"messages":[{"role":"user","content":"load test"}]}`,
		*stream,
	)

	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency * 2,
			MaxIdleConnsPerHost: *concurrency,
			MaxConnsPerHost:     *concurrency,
		},
	}

	jobs := make(chan struct{}, *requests)
	results := make(chan sample, *requests)
	start := time.Now()

	var workers sync.WaitGroup
	for i := 0; i < *concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range jobs {
				req, err := http.NewRequest(
					http.MethodPost,
					*url,
					bytes.NewBufferString(body),
				)
				if err != nil {
					results <- sample{err: err}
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
				ttfb := time.Since(requestStart)
				if err != nil {
					results <- sample{latency: ttfb, err: err}
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				results <- sample{
					latency: time.Since(requestStart),
					ttfb:    ttfb,
					status:  resp.StatusCode,
				}
			}
		}()
	}

	for i := 0; i < *requests; i++ {
		jobs <- struct{}{}
	}
	close(jobs)
	go func() {
		workers.Wait()
		close(results)
	}()

	latencies := make([]time.Duration, 0, *requests)
	ttfbLatencies := make([]time.Duration, 0, *requests)
	statusCounts := make(map[int]int)
	errorCount := 0
	for result := range results {
		latencies = append(latencies, result.latency)
		ttfbLatencies = append(ttfbLatencies, result.ttfb)
		if result.err != nil || result.status != http.StatusOK {
			errorCount++
		}
		if result.err != nil {
			statusCounts[0]++
		} else {
			statusCounts[result.status]++
		}
	}

	elapsed := time.Since(start)
	sort.Slice(latencies, func(i, j int) bool {
		return latencies[i] < latencies[j]
	})
	sort.Slice(ttfbLatencies, func(i, j int) bool {
		return ttfbLatencies[i] < ttfbLatencies[j]
	})

	fmt.Printf("requests=%d concurrency=%d stream=%t\n", *requests, *concurrency, *stream)
	fmt.Printf("duration=%s rps=%.2f\n", elapsed.Round(time.Millisecond), float64(*requests)/elapsed.Seconds())
	fmt.Printf(
		"success=%d error=%d error_rate=%.4f%%\n",
		*requests-errorCount,
		errorCount,
		float64(errorCount)*100/float64(*requests),
	)
	fmt.Printf(
		"p50=%s p95=%s p99=%s\n",
		percentile(latencies, 0.50),
		percentile(latencies, 0.95),
		percentile(latencies, 0.99),
	)
	fmt.Printf(
		"ttfb_p50=%s ttfb_p95=%s ttfb_p99=%s\n",
		percentile(ttfbLatencies, 0.50),
		percentile(ttfbLatencies, 0.95),
		percentile(ttfbLatencies, 0.99),
	)
	fmt.Printf("status_codes=%v\n", statusCounts)
}

func percentile(values []time.Duration, ratio float64) time.Duration {
	if len(values) == 0 {
		return 0
	}
	index := int(float64(len(values)-1) * ratio)
	return values[index]
}
