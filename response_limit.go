package client

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// ErrResponseTooLarge 表示响应的解压前或解压后正文超过请求级上限。
var ErrResponseTooLarge = errors.New("response body exceeds size limit")

// ResponseTooLargeError 保留上限与超限阶段，不包含响应正文。
type ResponseTooLargeError struct {
	Limit int64
	// Encoded 为 true 表示解压前正文；false 表示解压后正文。
	Encoded bool
}

// Error 返回不包含 URL、Header 或正文的超限说明。
func (e *ResponseTooLargeError) Error() string {
	stage := "decoded"
	if e.Encoded {
		stage = "encoded"
	}
	return fmt.Sprintf("%s response body exceeds %d bytes", stage, e.Limit)
}

// Unwrap 允许通过 errors.Is 识别 ErrResponseTooLarge。
func (e *ResponseTooLargeError) Unwrap() error { return ErrResponseTooLarge }

type responseLimitReader struct {
	ctx       context.Context
	reader    io.Reader
	limit     int64
	remaining int64
	encoded   bool
}

func limitResponseReader(ctx context.Context, reader io.Reader, limit int64, encoded bool) io.Reader {
	return &responseLimitReader{ctx: ctx, reader: reader, limit: limit, remaining: limit, encoded: encoded}
}

func (r *responseLimitReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.limit == 0 {
		return r.reader.Read(p)
	}
	if r.remaining == 0 {
		// 额外读取一个字节区分“恰好上限”和“超过上限”，避免 limit+1 的整数溢出。
		var probe [1]byte
		n, err := r.reader.Read(probe[:])
		if n > 0 {
			return 0, &ResponseTooLargeError{Limit: r.limit, Encoded: r.encoded}
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	return n, err
}
