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

package applytest

import (
	"context"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Fault 是一次注入：Op 是 "apply" 或 "delete"，Kind、Namespace、Name 为空时匹配任意值。Do 为空时这次请求不发出、
// 返回 503（暂时性错误，应用器按失败处理、下次重试），模拟一次网络抖动或 apiserver 的短暂不可用；Do 不为空时
// 先调用 Do、再照常发出请求，模拟在这之前一刻别人做了什么（例如抢先建了同名的命名空间）。
type Fault struct {
	Op, Kind, Namespace, Name string
	Do                        func()
}

// Faulty 包一个客户端，按注入的 Fault 改变匹配的 Apply 或 Delete。每条 Fault 只生效一次。
type Faulty struct {
	client.Client

	mu     sync.Mutex
	faults []Fault
	hits   int
}

// NewFaulty 返回包着 c 的 Faulty。
func NewFaulty(c client.Client) *Faulty { return &Faulty{Client: c} }

// Inject 加上几条一次性的失败。
func (f *Faulty) Inject(fs ...Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = append(f.faults, fs...)
}

// Left 返回还没有触发的失败条数。
func (f *Faulty) Left() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.faults)
}

// Hits 返回已经触发的失败条数。
func (f *Faulty) Hits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

type named interface {
	GetName() string
	GetNamespace() string
}

func (f *Faulty) trip(op, kind string, o named) error {
	f.mu.Lock()
	var hit *Fault
	for i, ft := range f.faults {
		if ft.Op == op && (ft.Kind == "" || ft.Kind == kind) && (ft.Namespace == "" || ft.Namespace == o.GetNamespace()) &&
			(ft.Name == "" || ft.Name == o.GetName()) {
			f.faults = append(f.faults[:i], f.faults[i+1:]...)
			f.hits++
			hit = &ft
			break
		}
	}
	f.mu.Unlock()
	switch {
	case hit == nil:
		return nil
	case hit.Do != nil:
		hit.Do()
		return nil
	}
	return apierrors.NewServiceUnavailable("injected fault: " + op + " " + kind + " " + o.GetNamespace() + "/" + o.GetName())
}

// Apply 实现 client.Client。
func (f *Faulty) Apply(ctx context.Context, ac runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	if o, ok := ac.(interface {
		named
		GetKind() string
	}); ok {
		if err := f.trip("apply", o.GetKind(), o); err != nil {
			return err
		}
	}
	return f.Client.Apply(ctx, ac, opts...)
}

// Delete 实现 client.Client。
func (f *Faulty) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if err := f.trip("delete", obj.GetObjectKind().GroupVersionKind().Kind, obj); err != nil {
		return err
	}
	return f.Client.Delete(ctx, obj, opts...)
}
