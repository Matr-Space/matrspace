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
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// recordingBody 记录 Close 的次数。
type recordingBody struct {
	io.Reader
	closed atomic.Int32
}

func (b *recordingBody) Close() error { b.closed.Add(1); return nil }

func TestDeadlineBodyInterruptsBlockedRead(t *testing.T) {
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	b := DeadlineBody(ctx, pr)

	go func() { _, _ = pw.Write([]byte("event-1\n")) }()
	buf := make([]byte, 64)
	n, err := b.Read(buf)
	if err != nil || string(buf[:n]) != "event-1\n" {
		t.Fatalf("到期之前照常读：%q %v", buf[:n], err)
	}
	type res struct {
		n   int
		err error
	}
	done := make(chan res, 1)
	go func() {
		n, err := b.Read(buf) // 阻塞在等下一个事件
		done <- res{n, err}
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case r := <-done:
		if r.n != 0 || !errors.Is(r.err, io.EOF) {
			t.Fatalf("到期时阻塞的 Read 应返回 (0, io.EOF)：%d %v", r.n, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("到期没有打断阻塞的 Read")
	}
	if n, err := b.Read(buf); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("之后的 Read：%d %v", n, err)
	}
	// 下层已被关闭：写端看到 ErrClosedPipe。
	if _, err := pw.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("下层没有被关闭：%v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDeadlineBodyErrorsAndClose(t *testing.T) {
	// 未到期时下层的错误原样返回。
	boom := errors.New("boom")
	b := DeadlineBody(context.Background(), io.NopCloser(&failingReader{err: boom}))
	if _, err := b.Read(make([]byte, 1)); !errors.Is(err, boom) {
		t.Fatalf("下层错误应原样返回：%v", err)
	}
	// Close 关下层一次，之后到期不再关第二次。
	rb := &recordingBody{Reader: strings.NewReader("abc")}
	ctx, cancel := context.WithCancel(context.Background())
	b = DeadlineBody(ctx, rb)
	_ = b.Close()
	_ = b.Close()
	cancel()
	time.Sleep(10 * time.Millisecond)
	if got := rb.closed.Load(); got != 1 {
		t.Fatalf("下层关闭了 %d 次", got)
	}
	// 上下文已经结束：第一次 Read 就是 EOF。
	done, cancel2 := context.WithCancel(context.Background())
	cancel2()
	rb2 := &recordingBody{Reader: strings.NewReader("abc")}
	b = DeadlineBody(done, rb2)
	waitClosed(t, rb2)
	if n, err := b.Read(make([]byte, 8)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("已结束的上下文：%d %v", n, err)
	}
}

func waitClosed(t *testing.T, rb *recordingBody) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for rb.closed.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("下层没有被关闭")
		}
		time.Sleep(time.Millisecond)
	}
}

type failingReader struct{ err error }

func (r *failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestDeadlineBodyCountsBytes(t *testing.T) {
	sink, logger := newLogSink()
	reg, _ := testRegistry(t, Options{Log: logger})
	e := execEntry(ClusterHub, "w")
	e.Kind = KindWatch
	ctx, release, err := reg.Admit(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	b := DeadlineBody(ctx, io.NopCloser(strings.NewReader("0123456789")))
	if _, err := io.ReadAll(b); err != nil {
		t.Fatal(err)
	}
	release()
	if out := sink.find("longconn end")[0]["bytesOut"]; out != float64(10) {
		t.Fatalf("bytesOut = %v", out)
	}
}

// eventBackend 每 20ms 写一个 watch 事件并刷出，直到客户端离开（与 apiserver 的分块 watch 流相同）。
func eventBackend() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		rc := http.NewResponseController(w)
		for i := 0; ; i++ {
			if _, err := fmt.Fprintf(w, "{\"type\":\"ADDED\",\"n\":%d}\n", i); err != nil {
				return
			}
			_ = rc.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
}

// watch 到期时客户端读到完整的分块响应、以 EOF 结束，而不是 unexpected EOF（决定 K-86）。
func TestStreamEndsCleanlyAtMaxAge(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	e := execEntry("c1", "w")
	e.Kind, e.MaxAge = KindWatch, 200*time.Millisecond
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, eventBackend()), entry: fixedEntry(e)})

	start := time.Now()
	resp, err := http.Get(gw.URL + "/api/v1/namespaces/a/pods?watch=true")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("流应正常结束：%v（已读 %d 字节）", err, len(body))
	}
	if el := time.Since(start); el < 200*time.Millisecond {
		t.Fatalf("提前结束：%v", el)
	}
	if !strings.Contains(string(body), `"n":0`) || len(resp.TransferEncoding) == 0 || resp.TransferEncoding[0] != "chunked" {
		t.Fatalf("应是分块的事件流：%v %q", resp.TransferEncoding, body)
	}
	waitFor(t, func() bool { return closedValue(reg, KindWatch, "max_age") == 1 }, "closed{watch,max_age}")
}

// 撤销同样以流结束收场：客户端重连时重新认证，得到 401。
func TestStreamEndsCleanlyOnRevoke(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	e := execEntry("c1", "w")
	e.Kind = KindLog
	gw := newGateway(t, reg, gatewayOpts{backend: serve(t, eventBackend()), entry: fixedEntry(e)})
	resp, err := http.Get(gw.URL + "/api/v1/namespaces/a/pods/p/log?follow=true")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	go func() {
		time.Sleep(100 * time.Millisecond)
		reg.CloseWhere(ErrSessionRevoked, func(e *Entry) bool { return e.Kind == KindLog })
	}()
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatalf("撤销时流应正常结束：%v", err)
	}
	waitFor(t, func() bool { return closedValue(reg, KindLog, "session_revoked") == 1 }, "closed{log,session_revoked}")
}

// 对照：直接用登记上下文作出站请求的上下文（不用 DeadlineBody），到期时 ReverseProxy 中止连接，客户端读到
// 的是 unexpected EOF。这条用例锁住“为什么需要 DeadlineBody”。
func TestStreamWithoutDeadlineBodyAborts(t *testing.T) {
	reg, _ := testRegistry(t, Options{})
	backend := serve(t, eventBackend())
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := execEntry("c1", "w")
		e.Kind, e.MaxAge = KindWatch, 150*time.Millisecond
		ctx, release, err := reg.Admit(r.Context(), e)
		if err != nil {
			t.Error(err)
			return
		}
		defer release()
		rp := &httputil.ReverseProxy{
			Rewrite:       func(pr *httputil.ProxyRequest) { pr.SetURL(backend) },
			FlushInterval: -1,
			ErrorLog:      log.New(io.Discard, "", 0),
		}
		rp.ServeHTTP(w, r.WithContext(ctx))
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/namespaces/a/pods?watch=true")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("对照组应读到 unexpected EOF：%v", err)
	}
}

func TestStreamContext(t *testing.T) {
	if _, ok := StreamContextFrom(context.Background()); ok {
		t.Fatal("没有挂登记上下文")
	}
	s, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := WithStreamContext(context.Background(), s)
	got, ok := StreamContextFrom(ctx)
	if !ok || got != s {
		t.Fatal("取不回挂上的登记上下文")
	}
	cancel()
	if ctx.Err() != nil {
		t.Fatal("出站请求的上下文不应随登记上下文取消")
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("等不到 %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
