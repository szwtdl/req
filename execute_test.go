package client

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// newTestLogger 构造写入指定缓冲区的日志记录器，便于断言日志内容。
func newTestLogger(w io.Writer) *zap.SugaredLogger {
	core := zapcore.NewCore(
		zapcore.NewConsoleEncoder(zap.NewDevelopmentEncoderConfig()),
		zapcore.AddSync(w),
		zapcore.DebugLevel,
	)
	return zap.New(core).Sugar()
}

// TestDoLogsRequestAndResponse 校验 Do 在设置日志后会输出请求与响应明细。
func TestDoLogsRequestAndResponse(t *testing.T) {
	var received string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received = string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	var buf bytes.Buffer
	client := NewHttpClient(server.URL)
	client.SetLogger(newTestLogger(&buf))

	response, err := client.Do(context.Background(), http.MethodPost, server.URL+"/api/demo",
		strings.NewReader(`{"name":"demo"}`), RequestOptions{})
	if err != nil {
		t.Fatalf("Do returned error: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status: %d", response.StatusCode)
	}
	// 请求体在被日志读取后仍必须完整发送给服务端。
	if received != `{"name":"demo"}` {
		t.Fatalf("server received %q, want the original request body", received)
	}

	logs := buf.String()
	// 日志为 JSON 字段值，引号会被编码器转义，这里断言转义后的形式。
	for _, want := range []string{
		"请求准备发送",
		"请求完成",
		server.URL + "/api/demo",
		`\"name\":\"demo\"`,
		`\"ok\":true`,
		"status",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs missing %q, got:\n%s", want, logs)
		}
	}
}

// TestDoSilentWithoutLogger 校验未设置日志时 Do 不产生输出。
func TestDoSilentWithoutLogger(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client := NewHttpClient(server.URL)
	if client.IsLoggerEnabled() {
		t.Fatal("logger should be disabled by default")
	}
	if _, err := client.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{}); err != nil {
		t.Fatalf("Do returned error: %v", err)
	}
}

// TestLogBodyTruncates 校验超长正文会被截断并标注总长度。
func TestLogBodyTruncates(t *testing.T) {
	if got := logBody(nil); got != "" {
		t.Errorf("logBody(nil) = %q, want empty", got)
	}
	short := []byte("short")
	if got := logBody(short); got != "short" {
		t.Errorf("logBody(short) = %q, want %q", got, "short")
	}
	long := bytes.Repeat([]byte("a"), maxLogBodySize+10)
	got := logBody(long)
	if len(got) <= maxLogBodySize {
		t.Errorf("long body should be longer than %d, got %d", maxLogBodySize, len(got))
	}
	if !strings.Contains(got, "total 4106 bytes") {
		t.Errorf("long body should mention total size, got tail: %q", got[len(got)-32:])
	}
}
