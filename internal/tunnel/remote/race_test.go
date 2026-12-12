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

// 本文件是 (a) 的“自带并发与断连压测”在单元测试里的部分（总体设计 11.1 第 3 项；RFC 0002 §9.2 第 3 条：
// 库内部的竞争在包装层规避、并有回归用例）。用 go test -race 运行；检测到数据竞争时测试失败。
//
//   - TestConnectorCancelNoRace：上游 issue #269（Session.pingCancel）在包装层的规避的回归用例。上游的复现
//     做法是连接建立后很快取消传给 ConnectToProxy 的上下文；Connector 用同样的时序取消，必须没有竞争报告。
//   - ping、pong 处理函数的写超时竞争（第三处）的回归用例在 pingpong_test.go。
//   - TestStressConcurrentDisconnect：多个会话、复用与独占两种连接、并发请求，同时从 agent 一侧与网关一侧
//     随机断开会话、取消并重启 agent；核对不串集群。时长默认 5 秒（-race 下 10 秒），
//     MATR_TUNNEL_STRESS_DURATION 改写（验证 3 用的是 60 秒）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/tunnel"
)

// TestConnectorCancelNoRace 用上游 issue #269 的时序（连接建立后 0–3 毫秒取消）反复启停 Connector。
func TestConnectorCancelNoRace(t *testing.T) {
	f := newFixture(t)
	id := clusterID(1)
	for i := 0; i < 60; i++ {
		c := f.connector(t, id)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = c.Serve(ctx, agentHandler(id))
		}()
		// 等到会话建立（或最多 1 秒），再在 0–3 毫秒内取消。
		deadline := time.Now().Add(time.Second)
		for !c.Connected() && time.Now().Before(deadline) {
			time.Sleep(200 * time.Microsecond)
		}
		time.Sleep(time.Duration(rand.IntN(3000)) * time.Microsecond)
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("第 %d 轮：取消后 Serve 没有返回", i)
		}
		// 等网关一侧移除会话，下一轮才不会被当作重复会话拒绝。
		waitFor(t, "网关移除会话", func() bool { return !f.srv.Connected(id) })
	}
}

// TestStressConcurrentDisconnect 是包装层加上游库的并发与断连压测（RFC 0002 §9.2 第 2、3 条的单元测试版）。
func TestStressConcurrentDisconnect(t *testing.T) {
	const n = 16
	const workers = 8
	f := newFixture(t)
	def := 5 * time.Second
	if raceEnabled {
		def = 10 * time.Second
	}
	dur := envDuration("MATR_TUNNEL_STRESS_DURATION", def)
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()

	type agentRun struct {
		mu     sync.Mutex
		c      *Connector
		cancel context.CancelFunc
		done   chan struct{}
	}
	start := func(ar *agentRun, id tunnel.ClusterID) {
		c := f.connector(t, id)
		actx, acancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = c.Serve(actx, agentHandler(id))
		}()
		ar.mu.Lock()
		ar.c, ar.cancel, ar.done = c, acancel, done
		ar.mu.Unlock()
	}
	runs := make([]*agentRun, n)
	for i := range runs {
		runs[i] = &agentRun{}
		start(runs[i], clusterID(i+1))
	}

	var ok, fail, cross, chaos atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		id := clusterID(i + 1)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for ctx.Err() == nil {
					rt := f.pool.Transport(id)
					if rand.IntN(4) == 0 {
						rt = f.pool.FreshTransport(id)
					}
					rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
					path := "/echo?size=2048"
					if rand.IntN(5) == 0 {
						path = "/watch?interval=100ms&dur=1s"
					}
					resp, err := get(rctx, rt, id, path)
					if err != nil {
						rcancel()
						fail.Add(1)
						time.Sleep(time.Millisecond)
						continue
					}
					body, err := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					rcancel()
					if resp.Header.Get("X-Cluster") != string(id) {
						cross.Add(1)
						continue
					}
					if strings.HasPrefix(path, "/echo") && err == nil {
						var m struct{ Cluster string }
						if json.Unmarshal(body, &m) != nil || m.Cluster != string(id) {
							cross.Add(1)
							continue
						}
					}
					if err != nil {
						fail.Add(1)
						continue
					}
					ok.Add(1)
				}
			}()
		}
	}
	// 故障注入：agent 一侧断开、网关一侧关闭会话、取消并重启 agent，三者随机。
	wg.Add(1)
	go func() {
		defer wg.Done()
		tk := time.NewTicker(envDuration("MATR_TUNNEL_STRESS_CHAOS_EVERY", 300*time.Millisecond))
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			i := rand.IntN(n)
			ar := runs[i]
			switch rand.IntN(3) {
			case 0:
				ar.mu.Lock()
				ar.c.Disconnect()
				ar.mu.Unlock()
			case 1:
				f.srv.CloseSession(clusterID(i + 1))
			case 2:
				ar.mu.Lock()
				ar.cancel()
				done := ar.done
				ar.mu.Unlock()
				<-done
				start(ar, clusterID(i+1))
			}
			chaos.Add(1)
		}
	}()
	wg.Wait()
	for _, ar := range runs {
		ar.mu.Lock()
		ar.cancel()
		done := ar.done
		ar.mu.Unlock()
		<-done
	}
	t.Logf("ok=%d fail=%d cross=%d chaos=%d dur=%s", ok.Load(), fail.Load(), cross.Load(), chaos.Load(), dur)
	if cross.Load() != 0 {
		t.Fatalf("串集群的响应 %d 个", cross.Load())
	}
	if ok.Load() == 0 {
		t.Fatal("没有成功的请求")
	}
	if os.Getenv("MATR_TUNNEL_STRESS_REPORT") != "" {
		_, _ = fmt.Fprintf(os.Stderr, "MATR_TUNNEL_STRESS ok=%d fail=%d cross=%d chaos=%d\n", ok.Load(), fail.Load(), cross.Load(), chaos.Load())
	}
}
