package client

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrSessionExpired 表示业务认证已失效，由业务响应检查器显式标记。
// 本库不会根据某个业务码或 HTTP 401 自动认定会话失效。
var ErrSessionExpired = errors.New("session expired")

// ResponseChecker 检查已完整读取的最终响应（NoRedirect 时为当前跳转响应）。
// 返回 nil 表示通过；检查器不得修改响应，并应支持并发调用。
// 检查器仅由 Do 调用，不影响旧 DoGet/DoPost 等方法。
type ResponseChecker func(*Response) error

// BusinessError 保留远端业务码和消息；Cause 可用于标记 ErrSessionExpired 等错误类别。
// 错误中不要放入 Token、Cookie 或包含授权码的 URL；Message 来自远端，记录前需自行脱敏。
type BusinessError struct {
	Code    string
	Message string
	Cause   error
}

func (e *BusinessError) Error() string {
	return fmt.Sprintf("business error %s: %s", e.Code, e.Message)
}

func (e *BusinessError) Unwrap() error {
	return e.Cause
}

// HTTPStatusError 表示未通过 HTTP 状态检查，不包含可能泄露凭证的正文和 URL。
// 原始响应仍通过 Do 的第一个返回值获取。
type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP status %d: %s", e.StatusCode, http.StatusText(e.StatusCode))
}

// CheckHTTPStatus 是可选的响应检查器，仅接受 2xx。
// NoRedirect 下需要处理 3xx 的调用方应提供自己的检查器。
func CheckHTTPStatus(response *Response) error {
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return &HTTPStatusError{StatusCode: response.StatusCode}
	}
	return nil
}

// SetResponseChecker 设置 Do 的默认响应检查器；nil 清除配置。
// 并发安全，已开始的请求继续使用开始时的检查器快照。
// NewOperation 会继承创建操作时的配置，之后两者独立。
func (h *HttpClient) SetResponseChecker(checker ResponseChecker) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.responseChecker = checker
}
