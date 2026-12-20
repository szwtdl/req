package client

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// HttpClient 封装了 http.Client，提供连接池、代理、JA3 指纹、并发限制等功能。
type HttpClient struct {
	transportWrapper func(http.RoundTripper) http.RoundTripper
	client           *http.Client
	transport        *http.Transport
	jar              http.CookieJar
	session          *Session // 显式业务会话；初始化后不更换指针
	logger           *zap.SugaredLogger
	responseChecker  ResponseChecker
	domain           string
	headers          map[string]string
	mu               sync.RWMutex  // 保护 headers、domain、logger 和 responseChecker
	semaphore        chan struct{} // 并发限速，nil 表示不限
}

// NewHttpClient 使用默认传输配置创建 HttpClient。
func NewHttpClient(domain string, timeout ...time.Duration) *HttpClient {
	return NewHttpClientWithTransport(domain, nil, timeout...)
}

// NewHttpClientWithTransport 使用自定义传输配置创建 HttpClient。
func NewHttpClientWithTransport(domain string, tc *TransportConfig, timeout ...time.Duration) *HttpClient {
	defaultTimeout := 30 * time.Second
	if len(timeout) > 0 && timeout[0] > 0 {
		defaultTimeout = timeout[0]
	}

	maxIdleConns := 10000
	maxIdleConnsPerHost := 10000
	maxConnsPerHost := 10000
	idleConnTimeout := defaultTimeout

	if tc != nil {
		if tc.MaxIdleConns > 0 {
			maxIdleConns = tc.MaxIdleConns
		}
		if tc.MaxIdleConnsPerHost > 0 {
			maxIdleConnsPerHost = tc.MaxIdleConnsPerHost
		}
		if tc.MaxConnsPerHost > 0 {
			maxConnsPerHost = tc.MaxConnsPerHost
		}
		if tc.IdleConnTimeout > 0 {
			idleConnTimeout = tc.IdleConnTimeout
		}
	}

	transport := &http.Transport{
		MaxIdleConns:        maxIdleConns,
		MaxIdleConnsPerHost: maxIdleConnsPerHost,
		MaxConnsPerHost:     maxConnsPerHost,
		DisableKeepAlives:   false,
		IdleConnTimeout:     idleConnTimeout,
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		panic(fmt.Errorf("failed to create cookie jar: %v", err))
	}

	var semaphore chan struct{}
	if tc != nil && tc.MaxConcurrency > 0 {
		semaphore = make(chan struct{}, tc.MaxConcurrency)
	}

	return &HttpClient{
		client: &http.Client{
			Transport: transport,
			Timeout:   defaultTimeout,
			Jar:       jar,
		},
		transport: transport,
		domain:    domain,
		headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"User-Agent":   "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/58.0.3029.110 Safari/537.3",
		},
		jar:       jar,
		semaphore: semaphore,
	}
}

// SetDomain 设置默认域名。
func (h *HttpClient) SetDomain(domain string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.domain = domain
}

// GetDomain 返回当前默认域名。
func (h *HttpClient) GetDomain() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.domain
}

// SetLogger 设置日志记录器。
func (h *HttpClient) SetLogger(logger *zap.SugaredLogger) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logger = logger
}

// GetLogger 返回日志记录器的线程安全快照，供独立子客户端继承；未启用日志时返回 nil。
// 返回的 Logger 可并发使用，调用方不得关闭其底层输出资源。
func (h *HttpClient) GetLogger() *zap.SugaredLogger {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.logger
}

// IsLoggerEnabled 返回是否已设置日志记录器。
func (h *HttpClient) IsLoggerEnabled() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.logger != nil
}

// LogInfo 输出 Info 级别日志。
func (h *HttpClient) LogInfo(msg string, fields ...interface{}) {
	h.mu.RLock()
	logger := h.logger
	h.mu.RUnlock()
	if logger != nil {
		logger.Infow(msg, fields...)
	}
}

// LogError 输出 Error 级别日志。
func (h *HttpClient) LogError(msg string, err error) {
	h.mu.RLock()
	logger := h.logger
	h.mu.RUnlock()
	if logger != nil {
		logger.Errorw(msg, "error", err)
	}
}

// Close 关闭所有空闲连接。
func (h *HttpClient) Close() {
	if h.transport != nil {
		h.transport.CloseIdleConnections()
	}
}

// buildFullURL 将相对路径拼接为完整 URL；若已是绝对 URL 则直接返回。
func (h *HttpClient) buildFullURL(path string) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	h.mu.RLock()
	domain := strings.TrimRight(h.domain, "/")
	h.mu.RUnlock()
	path = strings.TrimLeft(path, "/")
	return fmt.Sprintf("%s/%s", domain, path)
}

// SetTransportWrapper 在发送请求前设置当前客户端的传输装饰器，nil 表示关闭。
// 子操作继承设置。装饰器必须并发安全，不能修改原传输配置或重放请求。
func (h *HttpClient) SetTransportWrapper(wrap func(http.RoundTripper) http.RoundTripper) {
	h.mu.Lock()
	h.transportWrapper = wrap
	h.mu.Unlock()
}

// TransportWrapper 返回装饰器快照，供独立连接池的子客户端继承。
func (h *HttpClient) TransportWrapper() func(http.RoundTripper) http.RoundTripper {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.transportWrapper
}

func (h *HttpClient) roundTripper() http.RoundTripper {
	if wrap := h.TransportWrapper(); wrap != nil {
		return wrap(h.transport)
	}
	return h.transport
}
