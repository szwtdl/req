package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// WebSocketConn 支持 Context 读写、Ping、Subprotocol 和关闭握手。
// 调用方负责关闭连接；读写 Context 超时或取消会关闭连接。
type WebSocketConn = websocket.Conn

type WebSocketMessageType = websocket.MessageType
type WebSocketStatusCode = websocket.StatusCode

const (
	WebSocketMessageText         = websocket.MessageText
	WebSocketMessageBinary       = websocket.MessageBinary
	WebSocketStatusNormalClosure = websocket.StatusNormalClosure
	WebSocketStatusGoingAway     = websocket.StatusGoingAway
)

// WebSocketCloseStatus 提取关闭码，非关闭错误返回 -1。
func WebSocketCloseStatus(err error) WebSocketStatusCode {
	return websocket.CloseStatus(err)
}

// WebSocketOptions 是单次连接配置，调用期间不要修改 Headers 或 Subprotocols。
// Session 为空时不自动携带或保存 Cookie；仍可显式指定 Cookie Header。
type WebSocketOptions struct {
	Headers           http.Header
	Session           *Session
	Subprotocols      []string
	HandshakeTimeout  time.Duration // 0 使用客户端默认超时；包含并发排队时间
	MaxMessageSize    int64         // 0 使用默认 1 MiB；必须非负
	EnableCompression bool          // 默认关闭；启用时不使用压缩上下文复用
}

// DialWebSocket 使用完整 ws/wss URL 建立连接，共享 HTTP Transport 和代理配置。
// Header 优先级：公共默认值 < Session < 当前连接；空值列表删除同名项。
// 不自动重试或跟随重定向。ctx 只限制握手，连接存活不受握手超时影响。
// 返回的响应供检查握手状态与 Header，调用方无需关闭其 Body。
// HttpClient.Close 不关闭此连接，调用方应调用 Close 或 CloseNow。
func (h *HttpClient) DialWebSocket(ctx context.Context, rawURL string, options WebSocketOptions) (*WebSocketConn, *http.Response, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("websocket context is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid websocket URL")
	}
	if (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, nil, fmt.Errorf("websocket requires an absolute WS(S) URL without credentials or fragment")
	}
	if options.HandshakeTimeout < 0 || options.MaxMessageSize < 0 {
		return nil, nil, fmt.Errorf("websocket timeout and message size must be non-negative")
	}
	timeout := options.HandshakeTimeout
	if timeout == 0 {
		timeout = h.GetTimeout()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	headers := make(http.Header)
	for name, value := range h.GetHeader() {
		headers.Set(name, value)
	}
	c := &http.Client{
		Transport: h.transport,
		// 握手由 ctx 限时，避免 Client.Timeout 影响升级后的连接。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if options.Session != nil {
		c.Jar = options.Session.getJar()
		for name, value := range options.Session.getHeaders() {
			headers.Set(name, value)
		}
	}
	for name, values := range options.Headers {
		headers.Del(name)
		for _, value := range values {
			headers.Add(name, value)
		}
	}
	// 协议握手字段必须由 WebSocket 实现生成，不能沿用普通 HTTP 默认值。
	for name := range headers {
		if strings.HasPrefix(strings.ToLower(name), "sec-websocket-") {
			headers.Del(name)
		}
	}
	for _, name := range []string{"Connection", "Upgrade", "Content-Type", "Content-Length", "Transfer-Encoding", "Accept-Encoding"} {
		headers.Del(name)
	}
	if headers.Get("Host") != "" {
		return nil, nil, fmt.Errorf("websocket Host override is not supported")
	}
	if h.semaphore != nil {
		select {
		case h.semaphore <- struct{}{}:
			defer func() { <-h.semaphore }()
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	compression := websocket.CompressionDisabled
	if options.EnableCompression {
		compression = websocket.CompressionNoContextTakeover
	}
	conn, response, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPClient:      c,
		HTTPHeader:      headers,
		Subprotocols:    append([]string(nil), options.Subprotocols...),
		CompressionMode: compression,
	})
	if err != nil {
		return nil, response, fmt.Errorf("websocket handshake: %w", err)
	}
	limit := options.MaxMessageSize
	if limit == 0 {
		limit = 1 << 20
	}
	conn.SetReadLimit(limit)
	return conn, response, nil
}
