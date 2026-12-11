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

package requestid

import (
	"context"
	"encoding/hex"
	"strconv"
	"sync"
	"testing"
)

func TestNew(t *testing.T) {
	a, b := New(), New()
	if len(a) != 32 || a == b {
		t.Fatalf("New() = %q, %q，期望两个不同的 32 位十六进制串", a, b)
	}
	if _, err := hex.DecodeString(a); err != nil {
		t.Fatalf("New() = %q 不是十六进制：%v", a, err)
	}
}

func TestFromAndNext(t *testing.T) {
	if got := From(context.Background()); got != "" {
		t.Fatalf("没有入口请求 ID 时 From = %q", got)
	}
	ctx := With(context.Background(), "rid")
	if got := From(ctx); got != "rid" {
		t.Fatalf("From = %q", got)
	}
	for i := 1; i <= 3; i++ {
		rid, d := Next(ctx)
		if rid != "rid" || d != "rid."+strconv.Itoa(i) {
			t.Fatalf("第 %d 次 Next = %q, %q", i, rid, d)
		}
	}
	// 没有入口请求 ID 时每次另起一个。
	r1, d1 := Next(context.Background())
	r2, d2 := Next(context.Background())
	if r1 == r2 || d1 != r1+".1" || d2 != r2+".1" {
		t.Fatalf("没有入口请求 ID 时 Next = (%q, %q) (%q, %q)", r1, d1, r2, d2)
	}
}

// TestBindSeqSharesCounterWithNext：绑定的函数与 Next(ctx) 交替调用，序号连续、不重复。
func TestBindSeqSharesCounterWithNext(t *testing.T) {
	ctx := With(context.Background(), "rid")
	seq := BindSeq(ctx)
	other := BindSeq(ctx)
	steps := []func() (string, string){
		func() (string, string) { return Next(ctx) },
		seq,
		seq,
		func() (string, string) { return Next(ctx) },
		other,
	}
	for i, step := range steps {
		rid, d := step()
		if rid != "rid" || d != "rid."+strconv.Itoa(i+1) {
			t.Fatalf("第 %d 步 = %q, %q", i+1, rid, d)
		}
	}
}

// TestBindSeqWithoutRequestID：上下文里没有入口请求 ID 时新生成一个，之后每次调用都用它。
func TestBindSeqWithoutRequestID(t *testing.T) {
	seq := BindSeq(context.Background())
	r1, d1 := seq()
	r2, d2 := seq()
	if len(r1) != 32 || r1 != r2 || d1 != r1+".1" || d2 != r1+".2" {
		t.Fatalf("BindSeq = (%q, %q) (%q, %q)", r1, d1, r2, d2)
	}
	if r3, _ := BindSeq(context.Background())(); r3 == r1 {
		t.Fatal("不同的绑定应生成不同的入口请求 ID")
	}
}

func TestBindSeqConcurrent(t *testing.T) {
	ctx := With(context.Background(), "rid")
	seq := BindSeq(ctx)
	const workers, per = 8, 100
	var (
		mu   sync.Mutex
		seen = map[string]bool{}
		wg   sync.WaitGroup
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(useNext bool) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				var d string
				if useNext {
					_, d = Next(ctx)
				} else {
					_, d = seq()
				}
				mu.Lock()
				if seen[d] {
					t.Errorf("重复的下游请求 ID %q", d)
				}
				seen[d] = true
				mu.Unlock()
			}
		}(w%2 == 0)
	}
	wg.Wait()
	for i := 1; i <= workers*per; i++ {
		if !seen["rid."+strconv.Itoa(i)] {
			t.Fatalf("缺少 rid.%d", i)
		}
	}
}
