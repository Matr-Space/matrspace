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

package query

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// 记着的用户数有上限，超出时淘汰最久没有请求的；被淘汰的用户回来时拿到满桶。
func TestUserLimitersEviction(t *testing.T) {
	u := newUserLimiters(1, 1, 2)
	now := testNow
	if !u.allow("a", now) || !u.allow("b", now) {
		t.Fatal("新用户的第一个请求应通过")
	}
	if u.allow("a", now) {
		t.Fatal("a 的桶已空")
	}
	// c 进来，淘汰最久没用的 b（a 刚用过）。
	if !u.allow("c", now) {
		t.Fatal("c 的第一个请求应通过")
	}
	if len(u.byKey) != 2 || u.order.Len() != 2 {
		t.Fatalf("记着的用户数应为 2，得到 %d/%d", len(u.byKey), u.order.Len())
	}
	if _, ok := u.byKey["b"]; ok {
		t.Fatal("b 应被淘汰")
	}
	if u.allow("a", now) {
		t.Fatal("a 没有被淘汰，桶仍是空的")
	}
	if !u.allow("b", now) {
		t.Fatal("b 被淘汰后回来应拿到满桶")
	}
}

// 同一用户的并发请求共用一个桶：突发之外的请求都被拒。
func TestUserLimitersConcurrent(t *testing.T) {
	u := newUserLimiters(0.001, 10, 100)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok := u.allow("same", testNow)
			_ = u.allow(fmt.Sprintf("other-%d", i), testNow)
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 10 {
		t.Fatalf("突发是 10，放行了 %d 个", allowed)
	}
}

func TestSemaphore(t *testing.T) {
	s := newSemaphore(1, 10*time.Millisecond)
	if !s.acquire(context.Background()) {
		t.Fatal("空闲时应占到位置")
	}
	start := time.Now()
	if s.acquire(context.Background()) {
		t.Fatal("位置占满时不应占到")
	}
	if waited := time.Since(start); waited < 10*time.Millisecond {
		t.Fatalf("应等满 10ms 才放弃，只等了 %v", waited)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s.acquire(ctx) {
		t.Fatal("请求取消后不应占到位置")
	}
	go func() { time.Sleep(2 * time.Millisecond); s.release() }()
	s2 := &semaphore{slots: s.slots, wait: time.Second}
	if !s2.acquire(context.Background()) {
		t.Fatal("位置还回之后，排队的请求应占到")
	}
}
