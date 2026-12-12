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
	"reflect"
	"slices"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	toolscache "k8s.io/client-go/tools/cache"
)

// Router 把 reflector 的 watch 错误按对象类型分给登记过的 Tracker。它的 HandleWatchError 挂在
// controller-runtime 缓存的 cache.Options.DefaultWatchErrorHandler 上（网关的共用缓存在
// cmd/matr-apiserver/hub.go 构造）；同时照常调用 client-go 的 DefaultWatchErrorHandler，日志不变。
//
// 对象类型按 reflector 的 TypeDescription 匹配。controller-runtime 给带类型的对象建 informer 时不设
// ObjectDescription，client-go 取 reflect.TypeOf(对象).String()，形如 "*v1alpha1.Revocation"：不带包路径，
// 不同 API 组里同名的类型会撞在一起。撞上时错误分给所有同名的 Tracker（多报落后，失败方向是关闭）。
type Router struct {
	mu     sync.RWMutex
	byType map[string][]*Tracker
}

// NewRouter 返回一个空的 Router。
func NewRouter() *Router { return &Router{byType: map[string][]*Tracker{}} }

// Track 登记：obj 这一类对象的 watch 错误记到 t 上。obj 是 informer 的对象类型（例如
// &iamv1alpha1.Revocation{}）；同一类可以登记几个 Tracker。
func (r *Router) Track(obj runtime.Object, t *Tracker) {
	if obj == nil || t == nil {
		return
	}
	key := TypeDescription(obj)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.byType[key], t) {
		r.byType[key] = append(r.byType[key], t)
	}
}

// HandleWatchError 是 toolscache.WatchErrorHandlerWithContext。
func (r *Router) HandleWatchError(ctx context.Context, refl *toolscache.Reflector, err error) {
	if refl == nil {
		return
	}
	r.mu.RLock()
	trackers := slices.Clone(r.byType[refl.TypeDescription()])
	r.mu.RUnlock()
	for _, t := range trackers {
		t.ObserveWatchError(err)
	}
	toolscache.DefaultWatchErrorHandler(ctx, refl, err)
}

// TypeDescription 返回 client-go 的 reflector 对 obj 这一类对象的 TypeDescription（没有设
// ObjectDescription 时的取法：带 GVK 的 Unstructured 取 GVK，其余取 reflect 的类型名）。
func TypeDescription(obj runtime.Object) string {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		if gvk := u.GroupVersionKind(); !gvk.Empty() {
			return gvk.String()
		}
	}
	return reflect.TypeOf(obj).String()
}

// ResourceVersionSource 是带 LastSyncResourceVersion 的 informer（client-go 的 SharedInformer；
// controller-runtime 缓存给出的 informer 底下就是它，可以类型断言取到）。
type ResourceVersionSource interface {
	LastSyncResourceVersion() string
}

// PollResourceVersion 每隔 every 读一次 src 的 LastSyncResourceVersion 交给 t.ObserveResourceVersion，
// 直到 ctx 取消：值变了说明 reflector 出错之后又成功 list 过或收到过事件、书签（见包注释“信号的局限”）。
// 返回 nil。
func PollResourceVersion(ctx context.Context, src ResourceVersionSource, t *Tracker, every time.Duration) error {
	if every <= 0 {
		every = DefaultCheckInterval
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		t.ObserveResourceVersion(src.LastSyncResourceVersion())
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
