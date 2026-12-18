package providerbreaker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"llm-agent-gateway/internal/llm"
	"llm-agent-gateway/internal/requestid"
)

// State 表示熔断器当前所处的状态
type State string

const (
	StateClosed   State = "closed"    // StateClosed 表示正常状态，允许请求通过
	StateOpen     State = "open"      // StateOpen 表示熔断状态，拒绝新的请求
	StateHalfOpen State = "half_open" // StateHalfOpen 表示半开状态，只允许一个探测请求通过
)

// Policy 定义熔断器的判定规则
type Policy struct {
	FailureThreshold int           // 连续健康故障达到该次数后，熔断器进入 Open 状态
	OpenDuration     time.Duration // Open 状态持续时间，超过该时间后允许进入 Half-Open
}

// Breaker 包装底层 Provider，在 Provider 发生连续健康故障时快速失败
/*
Breaker 实现 llm.Provider 接口，因此可以直接放在 Gateway 与真实 Provider 之间
它只负责熔断状态管理，不负责重试；重试由 Gateway 统一处理
*/
type Breaker struct {
	provider llm.Provider     //执行模型请求的服务
	policy   Policy           //熔断规则配置
	now      func() time.Time //获取当前时间

	mu            sync.Mutex //熔断器会被多个请求同时访问，状态、失败次数、探测标记等共享数据要加锁保护
	state         State      //当前状态
	failures      int        //当前连续失败次数
	openedAt      time.Time  //熔断器进入 Open 状态的时间
	halfOpenProbe bool       //Half-Open 状态下是否已经有探测请求在执行

	nextPermitID  uint64 //nextPermitID 用于生成唯一的调用凭证 ID
	activeProbeID uint64 //activeProbeID 标识当前正在执行的 Half-Open 探测请求
	generation    uint64 //generation 标识当前熔断状态周期，每次进入 Open 或从 Half-Open 恢复到 Closed 时递增，用于阻止旧请求的迟到结果修改新一轮状态
}

// permit 表示一次获得熔断器放行资格的调用
// 它是内部类型，不需要暴露给 Gateway
type permit struct {
	id         uint64
	state      State
	probe      bool
	generation uint64
}

// New 创建内存熔断器，配置非法时使用保守默认值
func New(provider llm.Provider, policy Policy) *Breaker {
	if policy.FailureThreshold <= 0 {
		policy.FailureThreshold = 5
	}

	if policy.OpenDuration <= 0 {
		policy.OpenDuration = 30 * time.Second
	}

	return &Breaker{
		provider: provider,
		policy:   policy,
		now:      time.Now,
		state:    StateClosed,
	}
}

// NewWithClock 创建可替换时钟的熔断器，主要用于测试
func NewWithClock(
	provider llm.Provider,
	policy Policy,
	now func() time.Time,
) *Breaker {
	breaker := New(provider, policy)

	if now != nil {
		breaker.now = now
	}

	return breaker
}

// Name 返回底层 Provider 的名称
func (b *Breaker) Name() string {
	return b.provider.Name()
}

// Chat 执行普通模型请求
func (b *Breaker) Chat(
	ctx context.Context,
	req llm.ChatRequest,
) (llm.ChatResponse, error) {
	// 先申请调用资格，熔断时直接返回错误
	p, err := b.acquire(ctx)
	if err != nil {
		return llm.ChatResponse{}, err
	}

	// 不持有熔断器锁执行网络请求，避免阻塞其他请求
	resp, callErr := b.provider.Chat(ctx, req)

	// 根据本次 Provider 调用结果更新熔断状态
	b.finish(ctx, p, callErr)

	return resp, callErr
}

// ChatStream 执行流式模型请求
/*
这里只统计 ChatStream 初始化阶段的结果：
1. 底层方法返回错误：根据错误类型更新熔断状态
2. 成功返回 channel：视为初始化成功
3. channel 返回后的传输错误不在这里统计，也不会重新发起请求
*/
func (b *Breaker) ChatStream(
	ctx context.Context,
	req llm.ChatRequest,
) (<-chan llm.StreamEvent, error) {
	p, err := b.acquire(ctx)
	if err != nil {
		return nil, err
	}

	events, callErr := b.provider.ChatStream(ctx, req)

	// Provider 没有返回错误，却返回了 nil channel
	// 说明流式初始化结果异常
	if callErr == nil && events == nil {
		callErr = llm.NewProviderError(
			llm.ErrorCodeUpstreamError,
			"模型服务返回了空的流式 channel",
			nil,
		)
	}

	b.finish(ctx, p, callErr)

	return events, callErr
}

// acquire 判断当前请求是否允许调用底层 Provider
// 调用期间持有互斥锁，保证状态转换和探测资格分配的原子性
func (b *Breaker) acquire(ctx context.Context) (permit, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()

	switch b.state {
	case StateClosed:
		// 正常状态：允许请求通过
		return b.newPermitLocked(StateClosed), nil

	case StateOpen:
		// 冷却时间尚未结束，拒绝请求
		if now.Sub(b.openedAt) < b.policy.OpenDuration {
			return permit{}, openError()
		}

		// 冷却时间结束，进入半开状态
		oldState := b.state
		b.state = StateHalfOpen

		slog.Info(
			"熔断器进入半开状态",
			"request_id", requestid.FromContext(ctx),
			"provider", b.Name(),
			"from_state", oldState,
			"to_state", b.state,
			"reason", "冷却时间结束，允许探测",
		)

		return b.allowProbeLocked()

	case StateHalfOpen:
		// 半开状态下只允许一个探测请求
		return b.allowProbeLocked()

	default:
		// 未知状态下采取保守策略，拒绝请求
		return permit{}, openError()
	}
}

// newPermitLocked 创建一次调用凭证
// 调用者必须已经持有 b.mu
func (b *Breaker) newPermitLocked(state State) permit {
	b.nextPermitID++

	p := permit{
		id:         b.nextPermitID,
		state:      state,
		probe:      state == StateHalfOpen,
		generation: b.generation,
	}

	if p.probe {
		b.halfOpenProbe = true
		b.activeProbeID = p.id
	}

	return p
}

// allowProbeLocked 分配唯一的半开探测资格
// 调用者必须已经持有 b.mu
func (b *Breaker) allowProbeLocked() (permit, error) {
	if b.halfOpenProbe {
		return permit{}, openError()
	}

	return b.newPermitLocked(StateHalfOpen), nil
}

// finish 根据底层 Provider 的调用结果更新熔断状态
func (b *Breaker) finish(
	ctx context.Context,
	p permit,
	err error,
) {
	healthFailure, canceled := classifyFailure(ctx, err)

	b.mu.Lock()
	defer b.mu.Unlock()

	// 如果调用凭证属于旧状态周期，忽略迟到结果
	// 例如：旧请求在熔断器恢复后才返回
	if p.generation != b.generation {
		return
	}

	// 普通请求的结果只能影响 Closed 状态
	if p.state == StateClosed && b.state != StateClosed {
		return
	}

	// 只有当前有效的探测请求才能更新 Half-Open 状态
	if p.probe {
		if b.state != StateHalfOpen ||
			!b.halfOpenProbe ||
			b.activeProbeID != p.id {
			return
		}
	}

	// 请求取消或总预算超时不代表 Provider 本身发生故障
	// 如果是探测请求，需要释放探测资格
	if canceled {
		if p.probe {
			b.releaseProbeLocked()
		}
		return
	}

	// 调用成功
	// Closed 状态下清空连续失败次数；
	// Half-Open 状态下恢复为 Closed
	if err == nil {
		b.resetLocked(ctx)
		return
	}

	// 非健康故障不增加失败次数
	// Half-Open 下如果探测结果不属于健康故障
	// 释放探测资格，允许后续请求重新探测
	if !healthFailure {
		if p.probe {
			b.releaseProbeLocked()
		}
		return
	}

	// 记录一次实际 Provider 调用产生的健康故障
	b.recordFailureLocked(ctx, p.probe)
}

// releaseProbeLocked 释放当前探测资格
// 调用者必须已经持有 b.mu
func (b *Breaker) releaseProbeLocked() {
	b.halfOpenProbe = false
	b.activeProbeID = 0
}

// resetLocked 将熔断器恢复到 Closed 状态
// 调用者必须已经持有 b.mu
func (b *Breaker) resetLocked(ctx context.Context) {
	oldState := b.state

	b.failures = 0
	b.halfOpenProbe = false
	b.activeProbeID = 0
	b.state = StateClosed
	b.openedAt = time.Time{}

	// 只有从其他状态恢复到 Closed 时才开启新一轮状态周期
	// 普通 Closed 请求成功不改变 generation
	if oldState != StateClosed {
		b.generation++

		slog.Info(
			"熔断器恢复关闭状态",
			"request_id", requestid.FromContext(ctx),
			"provider", b.Name(),
			"from_state", oldState,
			"to_state", b.state,
			"failure_count", b.failures,
			"reason", "探测成功",
		)
	}
}

// recordFailureLocked 记录一次 Provider 健康故障
// Half-Open 探测失败会重新进入 Open，并重新计算冷却时间
// 调用者必须已经持有 b.mu
func (b *Breaker) recordFailureLocked(ctx context.Context, probe bool) {
	oldState := b.state
	b.failures++

	if probe ||
		b.state == StateHalfOpen ||
		b.failures >= b.policy.FailureThreshold {

		b.state = StateOpen
		b.openedAt = b.now()
		b.halfOpenProbe = false
		b.activeProbeID = 0

		// 进入新一轮 Open 状态周期，使旧请求结果失效
		b.generation++

		slog.Warn(
			"模型服务健康故障达到阈值，熔断器打开",
			"request_id", requestid.FromContext(ctx),
			"provider", b.Name(),
			"from_state", oldState,
			"to_state", b.state,
			"failure_count", b.failures,
			"threshold", b.policy.FailureThreshold,
			"cooldown", b.policy.OpenDuration,
			"reason", "连续健康故障",
		)
	}
}

// openError 返回熔断期间拒绝请求的错误
// 使用 NewProviderError 而不是 Retryable 错误构造方式
// 避免 Gateway 将熔断拒绝误认为需要继续重试的 Provider 故障
func openError() error {
	return llm.NewProviderError(
		llm.ErrorCodeCircuitOpen,
		"模型服务已熔断，请稍后再试",
		nil,
	)
}

// classifyFailure 判断一次调用结果是否属于 Provider 健康故障
/*
计入熔断失败：Provider 超时、Provider 不可用、上游服务错误
不计入熔断失败：429 限流、请求参数错误、身份认证错误、客户端取消、外层请求总预算超时、未知错误
注意：429 可以由 Gateway 的 RetryPolicy 决定是否重试，但不代表 Provider 整体不可用，因此不触发熔断
*/
func classifyFailure(
	ctx context.Context,
	err error,
) (healthFailure bool, canceled bool) {
	if err == nil {
		return false, false
	}

	// 外层请求上下文已经结束时，不将其归于 Provider
	// 避免 Gateway 总预算超时被误计为 Provider 故障
	if ctx.Err() != nil {
		return false, true
	}

	code, ok := llm.ErrorCodeOf(err)
	if !ok {
		// 外层仍有效时，裸 DeadlineExceeded 表示本次 Provider 调用超时
		if errors.Is(err, context.DeadlineExceeded) {
			return true, false
		}
		if errors.Is(err, context.Canceled) {
			return false, true
		}
		// 未知错误不计入熔断，避免误判
		return false, false
	}

	switch code {
	case llm.ErrorCodeTimeout,
		llm.ErrorCodeUnavailable,
		llm.ErrorCodeUpstreamError:
		return true, false

	case llm.ErrorCodeRateLimited,
		llm.ErrorCodeInvalidRequest,
		llm.ErrorCodeAuthentication,
		llm.ErrorCodeCanceled:
		return false, code == llm.ErrorCodeCanceled

	default:
		return false, false
	}
}

// 编译期检查：确保 Breaker 实现 llm.Provider 接口
var _ llm.Provider = (*Breaker)(nil)
