package client

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// logBody 返回完整请求或响应正文，用于开启 HTTP 调试日志后的报文排查。
func logBody(data []byte) string {
	return string(data)
}

// RequestOptions 是单次请求配置；调用期间不要修改 Headers。
// Session 为空时不自动携带或保存 Cookie。NoRedirect 禁止自动跟随跳转。
type RequestOptions struct {
	Headers    http.Header
	Session    *Session
	NoRedirect bool
	// ResponseChecker 非 nil 时覆盖客户端默认检查器。
	ResponseChecker ResponseChecker
	// SkipResponseCheck 跳过所有响应检查，优先于 ResponseChecker。
	SkipResponseCheck bool
	// MaxResponseBytes 限制解压后正文大小，0 保持不限制；负值无效。
	MaxResponseBytes int64
	// MaxEncodedResponseBytes 限制解压前正文大小，0 保持不限制；负值无效。
	// 启用时由 Do 显式处理 gzip，避免 Transport 的透明解压绕过此限制。
	MaxEncodedResponseBytes int64
	// DisableLogging 禁用本次请求的原始 HTTP 日志，不修改客户端日志配置。
	DisableLogging bool
}

// Response 保留真实 HTTP 状态、响应头和响应体，业务检查不会改写状态码。
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Do 使用完整 HTTP(S) URL 执行请求，不修改默认域名、Header 或 Cookie。
// 不自动重试，避免重复提交；ctx 覆盖排队、连接及响应读取阶段。
// Transport、代理、JA3 和默认超时必须在并发请求开始前配置完成。
// 默认不检查 HTTP/业务状态；配置检查器后，检查失败同时返回完整 Response 和 error。
// 网络/解码/读取失败时不运行检查器；读取失败可能返回包含部分正文的 Response。
func (h *HttpClient) Do(ctx context.Context, method, rawURL string, body io.Reader, options RequestOptions) (*Response, error) {
	if ctx == nil {
		return nil, fmt.Errorf("request context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.MaxResponseBytes < 0 || options.MaxEncodedResponseBytes < 0 {
		return nil, fmt.Errorf("response size limits must not be negative")
	}
	logging := !options.DisableLogging && h.IsLoggerEnabled()
	h.mu.RLock()
	checker := h.responseChecker
	h.mu.RUnlock()
	if options.ResponseChecker != nil {
		checker = options.ResponseChecker
	}
	if options.SkipResponseCheck {
		checker = nil
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse request URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("request requires an absolute HTTP(S) URL without credentials")
	}
	// 开启日志时先读出请求体：既用于日志，也保证请求体可被重复读取。
	var requestBody []byte
	if body != nil && logging {
		requestBody, err = io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("read request body: %w", err)
		}
		body = io.NopCloser(bytes.NewReader(requestBody))
	}
	request, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	for name, value := range h.GetHeader() {
		request.Header.Set(name, value)
	}
	c := &http.Client{Transport: h.roundTripper(), Timeout: h.client.Timeout}
	if options.Session != nil {
		for name, value := range options.Session.getHeaders() {
			request.Header.Set(name, value)
		}
		c.Jar = options.Session.getJar()
	}
	for name, values := range options.Headers {
		request.Header.Del(name)
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	automaticGzip := options.MaxEncodedResponseBytes > 0 && request.Header.Get("Accept-Encoding") == "" &&
		request.Header.Get("Range") == "" && method != http.MethodHead
	if automaticGzip {
		request.Header.Set("Accept-Encoding", "gzip")
	}
	if options.NoRedirect {
		c.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	}
	if logging {
		h.LogInfo("请求准备发送",
			"method", method,
			"url", rawURL,
			"headers", request.Header,
			"body", logBody(requestBody),
		)
	}
	start := time.Now()
	if h.semaphore != nil {
		select {
		case h.semaphore <- struct{}{}:
			defer func() { <-h.semaphore }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	response, err := c.Do(request)
	if err != nil {
		if logging {
			h.LogInfo("请求失败",
				"error", err,
				"method", method,
				"url", rawURL,
				"duration", time.Since(start).String(),
			)
		}
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer response.Body.Close()
	result := &Response{StatusCode: response.StatusCode, Header: response.Header.Clone()}
	if method != http.MethodHead && options.MaxEncodedResponseBytes > 0 && response.ContentLength > options.MaxEncodedResponseBytes {
		return result, &ResponseTooLargeError{Limit: options.MaxEncodedResponseBytes, Encoded: true}
	}
	var reader io.Reader = response.Body
	reader = limitResponseReader(ctx, reader, options.MaxEncodedResponseBytes, true)
	if strings.EqualFold(strings.TrimSpace(response.Header.Get("Content-Encoding")), "gzip") && method != http.MethodHead {
		decoded, err := gzip.NewReader(reader)
		if err != nil {
			if logging {
				h.LogInfo("解压 gzip 失败", "error", err, "url", rawURL)
			}
			return result, fmt.Errorf("decode response: %w", err)
		}
		defer decoded.Close()
		reader = decoded
		if automaticGzip {
			// 保持 net/http 透明解压时的响应头语义；显式请求 gzip 时仍保留原始头。
			result.Header.Del("Content-Encoding")
			result.Header.Del("Content-Length")
		}
	}
	reader = limitResponseReader(ctx, reader, options.MaxResponseBytes, false)
	data, err := io.ReadAll(reader)
	result.Body = data
	if err != nil {
		if errors.Is(err, ErrResponseTooLarge) {
			result.Body = nil // 不允许将超限的截断内容当成完整响应使用。
		}
		if logging {
			h.LogInfo("读取响应失败", "error", err, "method", method, "url", rawURL)
		}
		return result, fmt.Errorf("read response: %w", err)
	}
	if logging {
		h.LogInfo("请求完成",
			"status", response.StatusCode,
			"method", method,
			"url", rawURL,
			"request_headers", request.Header,
			"request_body", logBody(requestBody),
			"response_headers", response.Header,
			"response_body", logBody(data),
			"duration", time.Since(start).String(),
		)
	}
	if checker != nil {
		if err := checker(result); err != nil {
			return result, fmt.Errorf("check response: %w", err)
		}
	}
	return result, nil
}
