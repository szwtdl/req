package client

import (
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
)

func TestTransportWrapper_ChildOperations_InheritAndIsolate(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer s.Close()
	parent := NewHttpClient(s.URL)
	defer parent.Close()
	var count atomic.Int32
	parent.SetTransportWrapper(func(base http.RoundTripper) http.RoundTripper {
		count.Add(1)
		return base
	})
	child := parent.NewOperation(s.URL, nil)
	parent.SetTransportWrapper(nil)
	if parent.TransportWrapper() != nil || child.TransportWrapper() == nil {
		t.Fatal("子操作必须独立持有创建时的传输配置")
	}
	for i, run := range []func() (string, error){
		func() (string, error) { data, e := child.DoGet("/"); return string(data), e },
		func() (string, error) { data, e := child.DoGetWithSession(NewSession(), "/"); return string(data), e },
		func() (string, error) {
			resp, e := child.Do(t.Context(), "GET", s.URL, nil, RequestOptions{DisableLogging: true})
			if e != nil {
				return "", e
			}
			return string(resp.Body), nil
		},
		func() (string, error) { return child.DoGetRedirect("/redirect") },
	} {
		got, err := run()
		want := "ok"
		if i == 3 {
			want = "/next"
		}
		if err != nil || got != want || count.Load() != int32(i+1) {
			t.Fatalf("调用%d期望%s并装饰一次，实际 %q count=%d err=%v", i, want, got, count.Load(), err)
		}
	}
}

// syntheticTransport 只返回合成响应，防止测试访问真实服务。
type syntheticTransport func(*http.Request) (*http.Response, error)

func (f syntheticTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportWrapper_FailureAndCancellation_PreservesCause(t *testing.T) {
	cause := errors.New("synthetic transport unavailable")
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("canceled=%v", canceled), func(t *testing.T) {
			c := NewHttpClient("https://synthetic.invalid")
			defer c.Close()
			var calls atomic.Int32
			c.SetTransportWrapper(func(http.RoundTripper) http.RoundTripper {
				return syntheticTransport(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, cause })
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want, wantCalls := cause, int32(1)
			if canceled {
				cancel()
				want = context.Canceled
				wantCalls = 0
			}
			resp, err := c.Do(ctx, "GET", "https://synthetic.invalid/", nil, RequestOptions{DisableLogging: true})
			if !errors.Is(err, want) || resp != nil || calls.Load() != wantCalls {
				t.Fatalf("取消=%v，期望 cause=%v calls=%d nil响应；实际 err=%v calls=%d resp=%#v", canceled, want, wantCalls, err, calls.Load(), resp)
			}
		})
	}
}

func TestTransportWrapper_ConcurrentSnapshots_KeepChildIndependent(t *testing.T) {
	c := NewHttpClient("https://synthetic.invalid")
	defer c.Close()
	wrap := func(http.RoundTripper) http.RoundTripper {
		return syntheticTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("synthetic")), Request: r}, nil
		})
	}
	c.SetTransportWrapper(wrap)
	child := c.NewOperation(c.GetDomain(), nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); c.SetTransportWrapper(nil); c.SetTransportWrapper(wrap) }()
		go func() {
			defer wg.Done()
			_ = c.TransportWrapper()
			op := c.NewOperation(c.GetDomain(), nil)
			if op.TransportWrapper() != nil {
				op.SetTransportWrapper(nil)
			}
		}()
	}
	wg.Wait()
	resp, err := child.Do(t.Context(), "GET", "https://synthetic.invalid/", nil, RequestOptions{DisableLogging: true})
	if err != nil || resp == nil {
		t.Fatalf("独立子请求失败: resp=%#v err=%v", resp, err)
	}
	if resp.StatusCode != 200 || string(resp.Body) != "synthetic" {
		t.Fatalf("期望200/synthetic，实际%d/%q", resp.StatusCode, resp.Body)
	}
}
