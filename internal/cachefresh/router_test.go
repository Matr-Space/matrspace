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

package cachefresh

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	toolscache "k8s.io/client-go/tools/cache"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

// 真实的 client-go reflector 出错时，Router 按 reflector 的 TypeDescription 把错误分给登记了这一类对象的
// Tracker，别的类型不受影响。这一条钉住与 client-go 的约定：TypeDescription 的取法变了，测试就失败。
func TestRouterWithRealReflector(t *testing.T) {
	c := newClock()
	revocations, _ := newTracker(t, KindRevocation, Policy{WatchErrors: true}, c)
	workspaces, _ := newTracker(t, KindExpansion, Policy{WatchErrors: true}, c)
	revocations.MarkSynced()
	workspaces.MarkSynced()

	r := NewRouter()
	r.Track(&iamv1alpha1.Revocation{}, revocations)
	r.Track(&iamv1alpha1.Revocation{}, revocations) // 重复登记不重复记
	r.Track(&tenantv1alpha1.Workspace{}, workspaces)
	r.Track(nil, revocations)

	var lists atomic.Int32
	lw := &toolscache.ListWatch{
		ListWithContextFunc: func(context.Context, metav1.ListOptions) (runtime.Object, error) {
			lists.Add(1)
			return nil, errConnRefused
		},
		WatchFuncWithContext: func(context.Context, metav1.ListOptions) (watch.Interface, error) {
			return nil, errConnRefused
		},
	}
	// SharedIndexInformer 与 controller-runtime 的缓存一样，把错误处理器交给它内部的 reflector。
	inf := toolscache.NewSharedIndexInformer(lw, &iamv1alpha1.Revocation{}, 0, toolscache.Indexers{})
	if err := inf.SetWatchErrorHandlerWithContext(r.HandleWatchError); err != nil {
		t.Fatal(err)
	}
	refl := toolscache.NewReflectorWithOptions(lw, &iamv1alpha1.Revocation{},
		toolscache.NewStore(toolscache.MetaNamespaceKeyFunc), toolscache.ReflectorOptions{})
	if got, want := refl.TypeDescription(), TypeDescription(&iamv1alpha1.Revocation{}); got != want {
		t.Fatalf("reflector 的 TypeDescription = %q，TypeDescription() = %q", got, want)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { inf.RunWithContext(ctx); close(done) }()
	waitFor(t, func() bool { _, ok := revocations.WatchErrorSince(); return ok })
	cancel()
	<-done

	if _, ok := workspaces.WatchErrorSince(); ok {
		t.Fatal("别的类型的 Tracker 不应记到这个错误")
	}
	c.Advance(2 * time.Minute)
	if reasonOf(revocations.Check()) != ReasonWatchError {
		t.Fatal("reflector 的错误应记到 Revocation 的 Tracker 上")
	}
	if lists.Load() == 0 {
		t.Fatal("reflector 没有运行")
	}

	// 没有 reflector 时不崩溃。
	r.HandleWatchError(t.Context(), nil, errConnRefused)
}

// Unstructured 带 GVK 时取 GVK，其余取 reflect 的类型名，与 client-go 相同。
func TestTypeDescription(t *testing.T) {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(schema.GroupVersionKind{Group: "iam.matrspace.com", Version: "v1alpha1", Kind: "Revocation"})
	for _, tc := range []struct {
		obj  runtime.Object
		want string
	}{
		{&iamv1alpha1.Revocation{}, "*v1alpha1.Revocation"},
		{u, "iam.matrspace.com/v1alpha1, Kind=Revocation"},
		{&unstructured.Unstructured{}, "*unstructured.Unstructured"},
	} {
		if got := TypeDescription(tc.obj); got != tc.want {
			t.Errorf("TypeDescription(%T) = %q，期望 %q", tc.obj, got, tc.want)
		}
		store := toolscache.NewStore(toolscache.MetaNamespaceKeyFunc)
		refl := toolscache.NewReflectorWithOptions(&toolscache.ListWatch{}, tc.obj, store, toolscache.ReflectorOptions{})
		if got := refl.TypeDescription(); got != tc.want {
			t.Errorf("client-go 对 %T 的 TypeDescription = %q，期望 %q", tc.obj, got, tc.want)
		}
	}
}

type rvSource struct{ rv atomic.Value }

func (s *rvSource) LastSyncResourceVersion() string { v, _ := s.rv.Load().(string); return v }

// PollResourceVersion 在资源版本变化时清掉 watch 错误。
func TestPollResourceVersion(t *testing.T) {
	c := newClock()
	tr, _ := newTracker(t, KindExpansion, Policy{WatchErrors: true}, c)
	tr.MarkSynced()
	src := &rvSource{}
	src.rv.Store("10")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- PollResourceVersion(ctx, src, tr, time.Millisecond) }()
	waitFor(t, func() bool { tr.mu.Lock(); defer tr.mu.Unlock(); return tr.lastRV == "10" })
	tr.ObserveWatchError(errConnRefused)
	src.rv.Store("11")
	waitFor(t, func() bool { _, ok := tr.WatchErrorSince(); return !ok })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("PollResourceVersion() = %v", err)
	}
}
