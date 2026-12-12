/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package longconn

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
)

// DeadlineBody 包住流（watch、跟随的日志）的响应体：ctx 结束时关闭下层 rc，正在阻塞的 Read 与之后的
// Read 都返回 io.EOF（此前已读到的字节照常返回）。
//
// 为什么不直接用 ctx 作出站请求的上下文：那样到期时 ReverseProxy 拷贝响应体出错，panic(http.ErrAbortHandler)
// 中止连接，客户端看到的是 unexpected EOF 而不是流结束（长连接规格 §2 第 6 条）。读到 io.EOF 时
// ReverseProxy 正常返回，net/http 写出分块编码的终止块（HTTP/2 是 END_STREAM），kubectl 与 client-go 按
// 流结束重新发起 watch，重新认证、签新的断言（RFC 0001 §6.9；决定 K-86）。
//
// 到期时若一个事件正写到一半，客户端读到的是半个事件之后的流结束：client-go 的 watch 解码器把
// io.ErrUnexpectedEOF 当作流结束处理。阻塞在等下一个事件的读（常见情形）在事件之间结束。
//
// ctx 是登记上下文（Admit 返回的或经 StreamContextFrom 取出的）时，读到的字节计入这条连接的 bytesOut。
// 返回值的 Close 关闭下层 rc 并停止监听 ctx，可以调多次。
func DeadlineBody(ctx context.Context, rc io.ReadCloser) io.ReadCloser {
	b := &deadlineBody{rc: rc}
	if e, ok := ctx.Value(entryKey{}).(*Entry); ok && e != nil && e.st != nil {
		b.counter = &e.st.bytesOut
	}
	b.stop = context.AfterFunc(ctx, func() {
		// 先置位再关：被关闭打断的 Read 看到 expired 就把错误换成 io.EOF。
		b.expired.Store(true)
		_ = b.closeOnce()
	})
	return b
}

type deadlineBody struct {
	rc      io.ReadCloser
	stop    func() bool
	expired atomic.Bool
	counter *atomic.Int64

	once     sync.Once
	closeErr error
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	if b.expired.Load() {
		return 0, io.EOF
	}
	n, err := b.rc.Read(p)
	if n > 0 && b.counter != nil {
		b.counter.Add(int64(n))
	}
	if err != nil && b.expired.Load() {
		err = io.EOF
	}
	return n, err
}

func (b *deadlineBody) Close() error {
	b.stop()
	return b.closeOnce()
}

func (b *deadlineBody) closeOnce() error {
	b.once.Do(func() { b.closeErr = b.rc.Close() })
	return b.closeErr
}

type streamKey struct{}

// WithStreamContext 把流的登记上下文 stream 挂在出站请求的上下文 ctx 上。出站请求本身仍用 ctx（请求
// 上下文）取消，不用 stream：stream 结束时由 ModifyResponse 里的 DeadlineBody 正常结束响应体。
func WithStreamContext(ctx, stream context.Context) context.Context {
	return context.WithValue(ctx, streamKey{}, stream)
}

// StreamContextFrom 取出 WithStreamContext 挂上的登记上下文。用法（ReverseProxy 的 ModifyResponse）：
//
//	if s, ok := longconn.StreamContextFrom(resp.Request.Context()); ok {
//		resp.Body = longconn.DeadlineBody(s, resp.Body)
//	}
func StreamContextFrom(ctx context.Context) (context.Context, bool) {
	s, ok := ctx.Value(streamKey{}).(context.Context)
	return s, ok && s != nil
}
