package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func websocketTestURL(server *httptest.Server) string {
	return strings.Replace(server.URL, "http", "ws", 1)
}

// 本地真实升级握手和回显，所有网络操作设置超时，避免失败时挂起。
func websocketEchoHandler(t *testing.T, options *websocket.AcceptOptions) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, options)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(2 << 20)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if err := conn.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}
}

func websocketExchange(ctx context.Context, conn *WebSocketConn, typ WebSocketMessageType, payload []byte) error {
	if err := conn.Write(ctx, typ, payload); err != nil {
		return err
	}
	gotType, got, err := conn.Read(ctx)
	if err != nil {
		return err
	}
	if gotType != typ || !bytes.Equal(got, payload) {
		return fmt.Errorf("unexpected echo: type=%v payload=%q", gotType, got)
	}
	return nil
}

func TestWebSocketEcho(t *testing.T) {
	for _, tls := range []bool{false, true} {
		for _, compression := range []bool{false, true} {
			t.Run(fmt.Sprintf("tls=%v/compression=%v", tls, compression), func(t *testing.T) {
				handler := websocketEchoHandler(t, &websocket.AcceptOptions{Subprotocols: []string{"events"}, CompressionMode: websocket.CompressionNoContextTakeover})
				server := httptest.NewUnstartedServer(handler)
				if tls {
					server.StartTLS()
				} else {
					server.Start()
				}
				defer server.Close()
				c := NewHttpClient(server.URL)
				defer c.Close()
				if tls {
					c.transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				conn, response, err := c.DialWebSocket(ctx, websocketTestURL(server), WebSocketOptions{Subprotocols: []string{"events"}, EnableCompression: compression})
				if err != nil {
					t.Fatal(err)
				}
				defer conn.CloseNow()
				if response.StatusCode != http.StatusSwitchingProtocols || conn.Subprotocol() != "events" {
					t.Fatal("handshake/subprotocol mismatch")
				}
				negotiated := response.Header.Get("Sec-WebSocket-Extensions") != ""
				if negotiated != compression {
					t.Fatalf("compression negotiated=%v", negotiated)
				}
				for _, message := range []struct {
					typ  WebSocketMessageType
					data []byte
				}{
					{WebSocketMessageText, []byte("你好 websocket")},
					{WebSocketMessageBinary, []byte{0, 1, 255}},
					{WebSocketMessageText, nil},
				} {
					if err := websocketExchange(ctx, conn, message.typ, message.data); err != nil {
						t.Fatal(err)
					}
				}
				conn.CloseRead(ctx)
				if err := conn.Ping(ctx); err != nil {
					t.Fatal(err)
				}
				if err := conn.Close(WebSocketStatusNormalClosure, "done"); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestWebSocketInvalidArguments(t *testing.T) {
	cases := []struct {
		name, url string
		ctx       context.Context
		options   WebSocketOptions
	}{
		{name: "nil context", url: "ws://example.com"},
		{name: "empty", ctx: context.Background()},
		{name: "relative", url: "/events", ctx: context.Background()},
		{name: "http", url: "http://example.com", ctx: context.Background()},
		{name: "missing host", url: "ws:///events", ctx: context.Background()},
		{name: "malformed", url: "ws://%zz", ctx: context.Background()},
		{name: "credentials", url: "ws://user:secret@example.com", ctx: context.Background()},
		{name: "fragment", url: "ws://example.com/#fragment", ctx: context.Background()},
		{name: "negative timeout", url: "ws://example.com", ctx: context.Background(), options: WebSocketOptions{HandshakeTimeout: -1}},
		{name: "negative limit", url: "ws://example.com", ctx: context.Background(), options: WebSocketOptions{MaxMessageSize: -1}},
		{name: "host override", url: "ws://example.com", ctx: context.Background(), options: WebSocketOptions{Headers: http.Header{"Host": {"other.example.com"}}}},
	}
	c := NewHttpClient("")
	defer c.Close()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, response, err := c.DialWebSocket(tc.ctx, tc.url, tc.options)
			if err == nil || conn != nil || response != nil {
				t.Fatalf("invalid arguments accepted: %v", err)
			}
		})
	}
}

func TestWebSocketHandshakeFailures(t *testing.T) {
	for _, status := range []int{401, 403, 404, 429, 503, 200, 101, 302} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				if status == 302 {
					w.Header().Set("Location", "/redirected")
				}
				w.WriteHeader(status)
				if status != 101 {
					_, _ = io.WriteString(w, "handshake rejected")
				}
			}))
			defer server.Close()
			c := NewHttpClient(server.URL)
			defer c.Close()
			conn, response, err := c.DialWebSocket(context.Background(), websocketTestURL(server), WebSocketOptions{})
			if err == nil || conn != nil || response == nil || response.StatusCode != status {
				t.Fatalf("status=%d response=%v err=%v", status, response, err)
			}
			if attempts.Load() != 1 {
				t.Fatalf("unexpected retry/redirect: %d", attempts.Load())
			}
		})
	}
}

func TestWebSocketHeadersAndSessions(t *testing.T) {
	observed := make(chan http.Header, 3)
	echo := websocketEchoHandler(t, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed <- r.Header.Clone()
		http.SetCookie(w, &http.Cookie{Name: "received", Value: "yes", Path: "/"})
		echo(w, r)
	}))
	defer server.Close()
	c := NewHttpClient(server.URL)
	defer c.Close()
	c.SetHeader(map[string]string{"X-Priority": "default", "X-Delete": "remove"})
	c.SetCookies(map[string]string{"default": "must-not-leak"})
	var logs bytes.Buffer
	c.SetLogger(newTestLogger(&logs))
	for _, account := range []string{"alice", "bob", ""} {
		var session *Session
		if account != "" {
			session = NewSession()
			session.SetCookies(server.URL, map[string]string{"account": account})
			session.SetHeader("X-Priority", "session")
		}
		options := WebSocketOptions{Session: session, Headers: http.Header{
			"X-Priority": {"request"}, "X-Delete": nil, "Authorization": {"Bearer secret"},
			"Sec-Websocket-Key": {"invalid"}, "Sec-Websocket-Protocol": {"invalid"},
		}}
		conn, _, err := c.DialWebSocket(context.Background(), websocketTestURL(server)+"?token=secret", options)
		if err != nil {
			t.Fatal(err)
		}
		conn.CloseNow()
		headers := <-observed
		if headers.Get("X-Priority") != "request" || headers.Get("X-Delete") != "" || headers.Get("Content-Type") != "" {
			t.Fatalf("header merge: %v", headers)
		}
		if headers.Get("Sec-WebSocket-Key") == "invalid" || headers.Get("Sec-WebSocket-Protocol") != "" {
			t.Fatal("reserved headers leaked")
		}
		cookie := headers.Get("Cookie")
		if strings.Contains(cookie, "default=") || (account == "" && cookie != "") || (account != "" && cookie != "account="+account) {
			t.Fatalf("cookie isolation: %q", cookie)
		}
		if session != nil && session.GetCookieValue(server.URL, "received") != "yes" {
			t.Fatal("handshake cookie not saved")
		}
		if options.Headers.Get("Sec-WebSocket-Key") != "invalid" {
			t.Fatal("caller headers mutated")
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("unexpected websocket logs: %s", logs.String())
	}
	if c.GetHeaderValue("X-Priority") != "default" {
		t.Fatal("default headers mutated")
	}
}

func TestWebSocketHandshakeTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			c := NewHttpClient(server.URL, 50*time.Millisecond)
			defer c.Close()
			options := WebSocketOptions{}
			if explicit {
				options.HandshakeTimeout = 30 * time.Millisecond
			}
			conn, _, err := c.DialWebSocket(context.Background(), websocketTestURL(server), options)
			if conn != nil || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected deadline, got %v", err)
			}
		})
	}
}

func TestWebSocketConcurrencyAndQueueCancellation(t *testing.T) {
	server := httptest.NewServer(websocketEchoHandler(t, nil))
	defer server.Close()
	c := NewHttpClientWithTransport(server.URL, &TransportConfig{MaxConcurrency: 1})
	defer c.Close()
	// 确定性占满握手槽，验证排队取消，随后验证活跃连接不会占用槽。
	c.semaphore <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	_, _, err := c.DialWebSocket(ctx, websocketTestURL(server), WebSocketOptions{})
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queue cancellation: %v", err)
	}
	<-c.semaphore
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if _, _, err := c.DialWebSocket(canceled, websocketTestURL(server), WebSocketOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
	conn, _, err := c.DialWebSocket(context.Background(), websocketTestURL(server), WebSocketOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			other, _, err := c.DialWebSocket(ctx, websocketTestURL(server), WebSocketOptions{})
			if err != nil {
				t.Error(err)
				return
			}
			defer other.CloseNow()
			if err := websocketExchange(ctx, other, WebSocketMessageText, []byte(fmt.Sprint(i))); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if len(c.semaphore) != 0 {
		t.Fatal("handshake slot leaked")
	}
}

func TestWebSocketMessageLimit(t *testing.T) {
	server := httptest.NewServer(websocketEchoHandler(t, nil))
	defer server.Close()
	c := NewHttpClient(server.URL)
	defer c.Close()
	for _, limit := range []int64{8, 0} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			conn, _, err := c.DialWebSocket(context.Background(), websocketTestURL(server), WebSocketOptions{MaxMessageSize: limit})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			actual := limit
			if actual == 0 {
				actual = 1 << 20
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := websocketExchange(ctx, conn, WebSocketMessageBinary, make([]byte, actual)); err != nil {
				t.Fatalf("exact limit: %v", err)
			}
			if err := conn.Write(ctx, WebSocketMessageBinary, make([]byte, actual+1)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.Read(ctx); !errors.Is(err, websocket.ErrMessageTooBig) {
				t.Fatalf("expected size error, got %v", err)
			}
		})
	}
}

func TestWebSocketLifetimeAndReadCancellation(t *testing.T) {
	server := httptest.NewServer(websocketEchoHandler(t, nil))
	defer server.Close()
	c := NewHttpClient(server.URL, 20*time.Millisecond)
	defer c.Close()
	handshake, cancel := context.WithCancel(context.Background())
	conn, _, err := c.DialWebSocket(handshake, websocketTestURL(server), WebSocketOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	cancel()
	c.Close()
	time.Sleep(40 * time.Millisecond)
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := websocketExchange(ctx, conn, WebSocketMessageText, []byte("still alive")); err != nil {
		t.Fatal(err)
	}
	readCtx, readCancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer readCancel()
	if _, _, err := conn.Read(readCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read cancellation: %v", err)
	}
	if err := conn.Write(ctx, WebSocketMessageText, []byte("closed")); err == nil {
		t.Fatal("read timeout should close connection")
	}
	if WebSocketCloseStatus(fmt.Errorf("ordinary error")) != -1 {
		t.Fatal("ordinary error has close status")
	}
	if WebSocketCloseStatus(websocket.CloseError{Code: websocket.StatusPolicyViolation}) != websocket.StatusPolicyViolation {
		t.Fatal("close status lost")
	}
}

func TestWebSocketHTTPProxy(t *testing.T) {
	observed := make(chan string, 1)
	echo := websocketEchoHandler(t, nil)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed <- r.URL.String()
		if r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwYXNz" {
			t.Error("proxy authentication missing")
		}
		echo(w, r)
	}))
	defer proxy.Close()
	c := NewHttpClient("")
	defer c.Close()
	if err := c.SetProxy(&ProxyConfig{Type: "http", Address: strings.TrimPrefix(proxy.URL, "http://"), Username: "user", Password: "pass"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, _, err := c.DialWebSocket(ctx, "ws://websocket.invalid/events", WebSocketOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if got := <-observed; got != "http://websocket.invalid/events" {
		t.Fatalf("proxy target: %q", got)
	}
	if err := websocketExchange(ctx, conn, WebSocketMessageText, []byte("through proxy")); err != nil {
		t.Fatal(err)
	}
}

func TestWebSocketConcurrentWrites(t *testing.T) {
	server := httptest.NewServer(websocketEchoHandler(t, nil))
	defer server.Close()
	c := NewHttpClient(server.URL)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := c.DialWebSocket(ctx, websocketTestURL(server), WebSocketOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	const count = 16
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := conn.Write(ctx, WebSocketMessageText, []byte(fmt.Sprint(i))); err != nil {
				t.Error(err)
			}
		}(i)
	}
	received := make(map[string]bool)
	for i := 0; i < count; i++ {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != WebSocketMessageText || received[string(data)] {
			t.Fatalf("invalid/duplicate message %q", data)
		}
		received[string(data)] = true
	}
	wg.Wait()
	for i := 0; i < count; i++ {
		if !received[fmt.Sprint(i)] {
			t.Errorf("missing message %d", i)
		}
	}
}
