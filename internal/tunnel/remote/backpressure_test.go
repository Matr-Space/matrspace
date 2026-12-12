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

package remote

// 反压的回归用例（复核意见：双向流永久停住）。remotedialer v0.6.2 的每条流只有一个 backPressure.paused，
// “本端接收缓冲超过 MaxBuffer、要求对端暂停”与“对端要求本端暂停”共用它，而写只看它：接收方的缓冲一过
// 2 MiB，接收方自己的写也停住。只在输出被读走时才读输入的应用（回显、cat、请求/响应式的端口转发、经 exec
// 的 rsync）因此再也读不到 256 KiB 的恢复线以下，两个方向永久停住，会话却一直在。third_party/remotedialer
// 是修正这处的补丁版（见那里的 MATRSPACE.md）。
//
// 用例：两个方向各送 16 MiB（每次写 32 KiB），读写并发，必须在时限内送完、内容不错。
//
//   - 回显在 agent 一侧（网关写、网关读）与在网关一侧（agent 一侧写、读）各一组，分别覆盖 agent 与网关的
//     接收缓冲越线；
//   - 每组再分“立即回显”与“回显方先停 500 毫秒”：后者让接收方的缓冲先越过 2 MiB，未修正的库在这里一个
//     字节也回不来（确定复现）；
//   - 本副本的会话与经 peer 链路（副本 B 经 A 拨号，链路两端的流同样有反压）两条路径。
//
// 停住时看门狗（bulkWatch）在 stallAfter 内没有进展就打印全部协程的栈、关掉连接并失败，不会一直挂到 CI 的
// 测试超时。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// bulkBytes 是每个方向的总量：远超 remotedialer 的 MaxBuffer（2 MiB）。
	bulkBytes = 16 << 20
	// bulkChunk 是每次写的大小（与 io.Copy 的缓冲相同）。
	bulkChunk = 32 << 10
	// bulkLimit 是一组用例的时限（-race 下单向 16 MiB 约 1 秒）；stallAfter 是看门狗判定停住的无进展时长。
	bulkLimit  = 60 * time.Second
	stallAfter = 15 * time.Second
)

// pattern 是位置 off 处的字节：周期 251 与写的边界错开，错位、丢段、重复都查得出来。
func pattern(off int) byte { return byte(off % 251) }

func fillPattern(b []byte, off int) {
	for i := range b {
		b[i] = pattern(off + i)
	}
}

// dumpGoroutines 把全部协程的栈写进测试日志（停住时定位卡在哪里）。
func dumpGoroutines(t testing.TB) {
	t.Helper()
	var buf bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&buf, 1)
	t.Logf("全部协程：\n%s", buf.String())
}

// progress 是看门狗看的进展计数。
type progress struct{ n atomic.Int64 }

func (p *progress) add(n int) { p.n.Add(int64(n)) }

// bulkWatch 等 done 关闭，至多 limit；其间 stallAfter 没有进展（p 不变）也算停住。停住或超时时打印全部
// 协程的栈、关掉 closers（让卡住的读写返回），再等 done 至多 5 秒，返回 false。
func bulkWatch(t testing.TB, done <-chan struct{}, p *progress, limit time.Duration, closers ...io.Closer) bool {
	t.Helper()
	tk := time.NewTicker(250 * time.Millisecond)
	defer tk.Stop()
	end := time.Now().Add(limit)
	last, lastAt := p.n.Load(), time.Now()
	for {
		select {
		case <-done:
			return true
		case now := <-tk.C:
			if n := p.n.Load(); n != last {
				last, lastAt = n, now
			}
			if now.Sub(lastAt) < stallAfter && now.Before(end) {
				continue
			}
			t.Errorf("流停住了：%s 没有进展（已传 %d 字节），或超过时限 %s", now.Sub(lastAt).Round(time.Millisecond), last, limit)
			dumpGoroutines(t)
			for _, c := range closers {
				_ = c.Close()
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			return false
		}
	}
}

// drive 是主动的一方：在 c 上写 total 字节（每次 chunk），同时读回 total 字节并核对内容；读完后关闭 c。
// 返回第一个错误。
func drive(c net.Conn, total, chunk int, p *progress) error {
	werr := make(chan error, 1)
	go func() {
		buf := make([]byte, chunk)
		for off := 0; off < total; off += chunk {
			n := min(chunk, total-off)
			fillPattern(buf[:n], off)
			if _, err := c.Write(buf[:n]); err != nil {
				werr <- fmt.Errorf("写到 %d 字节：%w", off, err)
				return
			}
			p.add(n)
		}
		werr <- nil
	}()
	buf := make([]byte, chunk)
	var rerr error
	for off := 0; off < total; {
		n, err := c.Read(buf[:min(len(buf), total-off)])
		for i := 0; i < n; i++ {
			if buf[i] != pattern(off+i) {
				rerr = fmt.Errorf("第 %d 字节内容不对", off+i)
				break
			}
		}
		off += n
		p.add(n)
		if rerr != nil {
			break
		}
		if err != nil {
			rerr = fmt.Errorf("读到 %d 字节：%w", off, err)
			break
		}
	}
	_ = c.Close()
	return errors.Join(rerr, <-werr)
}

// echoAfter 在 delay 之后把 c 读到的原样写回，直到读完或出错，然后关闭 c。
func echoAfter(c net.Conn, delay time.Duration, p *progress) {
	time.Sleep(delay)
	buf := make([]byte, bulkChunk)
	for {
		n, err := c.Read(buf)
		if n > 0 {
			if _, werr := c.Write(buf[:n]); werr != nil {
				break
			}
			p.add(n)
		}
		if err != nil {
			break
		}
	}
	_ = c.Close()
}

// delayedEchoListener 是 agent 一侧的本地目标：接受连接后等 delay 再回显。
func delayedEchoListener(t testing.TB, delay time.Duration, p *progress) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go echoAfter(c, delay, p)
		}
	}()
	return ln
}

// driverListener 是 agent 一侧的本地目标：接受连接后作为主动的一方运行 drive，结果送进返回的通道。
func driverListener(t testing.TB, p *progress) (net.Listener, <-chan error, *sync.Map) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	results := make(chan error, 4)
	var conns sync.Map // 停住时由看门狗关闭
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Store(c, struct{}{})
			go func() { results <- drive(c, bulkBytes, bulkChunk, p) }()
		}
	}()
	return ln, results, &conns
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// TestBidirectionalBulkEcho 见文件注释。
func TestBidirectionalBulkEcho(t *testing.T) {
	for _, viaPeer := range []bool{false, true} {
		for _, echoAt := range []string{"agent", "gateway"} {
			for _, delay := range []time.Duration{0, 500 * time.Millisecond} {
				name := fmt.Sprintf("peer=%t/echo=%s/delay=%s", viaPeer, echoAt, delay)
				t.Run(name, func(t *testing.T) {
					// dialer 是拨号的副本：本副本的会话，或副本 B 经 peer 链路拨到 A 上的会话。
					var f *fixture
					var dialer *Server
					id := clusterID(1)
					if viaPeer {
						pp := newPeerPair(t)
						f, dialer = pp.a, pp.b
					} else {
						f = newFixture(t)
						dialer = f.srv
					}
					a := f.connector(t, id)
					var p progress
					var target net.Listener
					var results <-chan error
					var agentConns *sync.Map
					if echoAt == "agent" {
						target = delayedEchoListener(t, delay, &p)
					} else {
						target, results, agentConns = driverListener(t, &p)
					}
					localTo(a, target)
					run(t, a, http.NotFoundHandler())
					waitFor(t, "会话", func() bool { return a.Connected() && dialer.Connected(id) })
					connects := a.connects.Load()

					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					c, err := dialer.Dial(ctx, id)
					cancel()
					if err != nil {
						t.Fatal(err)
					}
					start := time.Now()
					done := make(chan struct{})
					var derr error
					closeAll := closerFunc(func() error {
						_ = c.Close()
						if agentConns != nil {
							agentConns.Range(func(k, _ any) bool { _ = k.(net.Conn).Close(); return true })
						}
						return nil
					})
					if echoAt == "agent" {
						go func() { defer close(done); derr = drive(c, bulkBytes, bulkChunk, &p) }()
					} else {
						go echoAfter(c, delay, &p)
						go func() {
							defer close(done)
							select {
							case derr = <-results:
							case <-time.After(bulkLimit + 10*time.Second):
								derr = errors.New("agent 一侧的主动方没有结束")
							}
						}()
					}
					if !bulkWatch(t, done, &p, bulkLimit, closeAll) {
						t.FailNow()
					}
					if derr != nil {
						t.Fatal(derr)
					}
					t.Logf("两个方向各 %d MiB，用时 %s", bulkBytes>>20, time.Since(start).Round(time.Millisecond))
					if a.connects.Load() != connects || !a.Connected() {
						t.Fatalf("测试期间会话断开或重连了（%d → %d）", connects, a.connects.Load())
					}
				})
			}
		}
	}
}
