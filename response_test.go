package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestResponseCheckerOptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Trace-ID", "trace")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":2019}`))
	}))
	defer server.Close()
	c := NewHttpClient(server.URL)
	defer c.Close()
	resp, err := c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{})
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("default behavior changed: %+v, %v", resp, err)
	}
	c.SetResponseChecker(func(*Response) error {
		return &BusinessError{Code: "2019", Message: "expired", Cause: ErrSessionExpired}
	})
	resp, err = c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{})
	var businessErr *BusinessError
	if !errors.Is(err, ErrSessionExpired) || !errors.As(err, &businessErr) || businessErr.Code != "2019" {
		t.Fatalf("error chain lost: %v", err)
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("X-Trace-ID") != "trace" || string(resp.Body) != `{"code":2019}` {
		t.Fatalf("original response lost: %+v", resp)
	}
	_, err = c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{ResponseChecker: CheckHTTPStatus})
	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusUnauthorized || errors.Is(err, ErrSessionExpired) {
		t.Fatalf("override failed: %v", err)
	}
	_, err = c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{ResponseChecker: CheckHTTPStatus, SkipResponseCheck: true})
	if err != nil {
		t.Fatalf("skip failed: %v", err)
	}
	op := c.NewOperation(server.URL, nil)
	c.SetResponseChecker(nil)
	_, err = op.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{})
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("operation inheritance failed: %v", err)
	}
	_, err = c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{})
	if err != nil {
		t.Fatalf("clearing checker failed: %v", err)
	}
}

func TestResponseCheckerNotCalledOnReadFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	}))
	defer server.Close()
	c := NewHttpClient(server.URL)
	defer c.Close()
	called := false
	resp, err := c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{ResponseChecker: func(*Response) error { called = true; return nil }})
	if err == nil || called || resp == nil || string(resp.Body) != "short" {
		t.Fatalf("read failure handling: response=%+v err=%v called=%v", resp, err, called)
	}
}

func TestResponseCheckerConcurrentConfiguration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	c := NewHttpClient(server.URL)
	defer c.Close()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.SetResponseChecker(CheckHTTPStatus)
			_, err := c.Do(context.Background(), http.MethodGet, server.URL, nil, RequestOptions{})
			if err != nil {
				t.Error(err)
			}
			c.SetResponseChecker(nil)
		}()
	}
	wg.Wait()
}
