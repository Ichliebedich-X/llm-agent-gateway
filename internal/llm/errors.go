package llm

import "errors"

// ErrorCode 表示 Provider 错误的统一分类
type ErrorCode string

const (
	ErrorCodeInvalidRequest ErrorCode = "invalid_request" //请求参数无效
	ErrorCodeAuthentication ErrorCode = "authentication"  //鉴权失败
	ErrorCodeRateLimited    ErrorCode = "rate_limited"    //上游限流
	ErrorCodeTimeout        ErrorCode = "timeout"         //请求超时
	ErrorCodeUnavailable    ErrorCode = "unavailable"     //模型服务不可用
	ErrorCodeUpstreamError  ErrorCode = "upstream_error"  //上游服务或响应错误
	ErrorCodeCanceled       ErrorCode = "canceled"        //服务被取消
	ErrorCodeCircuitOpen    ErrorCode = "circuit_open"    //熔断器已打开，快速拒绝请求
)

// ProviderError 表示模型 Provider 调用过程中发生的错误
type ProviderError struct {
	Code      ErrorCode //错误分类
	Message   string    //给程序提供的错误描述
	Err       error     //原始底层错误
	Retryable bool      //给 Gateway 标记是否考虑重新调用 Provider
}

// Error 实现 error 接口，返回适合内部使用的错误描述
func (e *ProviderError) Error() string {
	if e == nil {
		return ""
	}

	if e.Message != "" {
		return e.Message
	}

	return string(e.Code)
}

// Unwrap 返回底层错误，支持 errors.Is 和 errors.As
func (e *ProviderError) Unwrap() error {
	if e == nil {
		return nil
	}

	return e.Err
}

// NewProviderError 创建一个默认不可重试的 Provider 错误
func NewProviderError(code ErrorCode, message string, err error) *ProviderError {
	return &ProviderError{
		Code:      code,
		Message:   message,
		Err:       err,
		Retryable: false, // Gateway 不重新调用 Provider
	}
}

// NewRetryableProviderError 创建一个允许重试的 Provider 错误
/*
注意：Retryable = true 不代表马上就会重试，它仅作为标记

Gateway 还要再检查以下几个方面，全部满足才允许重试：
1、当前错误是否允许重试
2、是否还有剩余尝试次数
3、请求总时间还够不够
4、客户端是否已经取消请求
*/
func NewRetryableProviderError(code ErrorCode, message string, err error) *ProviderError {
	return &ProviderError{
		Code:      code,
		Message:   message,
		Err:       err,
		Retryable: true, // Gateway 考虑再次调用 Provider
	}
}

// ErrorCodeOf 读取错误中的统一 Provider 错误码
// 返回值中的 bool 表示该错误是否属于 ProviderError
func ErrorCodeOf(err error) (ErrorCode, bool) {
	var providerErr *ProviderError

	//使用 errors.As，即使 Provider 错误被其他错误包装过，仍然可以提取出原来的错误类别
	if !errors.As(err, &providerErr) || providerErr == nil {
		return "", false
	}
	return providerErr.Code, true
}
