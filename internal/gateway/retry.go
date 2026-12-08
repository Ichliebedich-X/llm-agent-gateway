package gateway

import "time"

// RetryPolicy 定义 Gateway 的重试策略
type RetryPolicy struct {
	MaxAttempts int           // 最大尝试次数，包含第一次调用
	BaseDelay   time.Duration // 第一次重试前的基础等待时间
	MaxDelay    time.Duration // 单次退避等待的最大时间
}

// delayForRetry 根据重试次数计算退避等待时间
// retryNumber 从 1 开始：第一次 Provider调用失败后才会进入第一次重试等待
// 1 表示第一次重试，2 表示第二次重试
func (p RetryPolicy) delayForRetry(retryNumber int) time.Duration {
	if retryNumber <= 0 || p.BaseDelay <= 0 || p.MaxDelay <= 0 {
		return 0
	}

	// 基础等待时间已经达到或超过上限，直接返回上限
	if p.BaseDelay >= p.MaxDelay {
		return p.MaxDelay
	}

	delay := p.BaseDelay

	// 每增加一次重试，等待时间翻倍，但不能超过 MaxDelay
	for i := 1; i < retryNumber; i++ {
		// 先判断是否即将超过上限，避免时间翻倍时发生溢出
		if delay >= p.MaxDelay || delay > p.MaxDelay/2 {
			return p.MaxDelay
		}

		delay *= 2
	}

	if delay > p.MaxDelay {
		return p.MaxDelay
	}

	return delay
}
