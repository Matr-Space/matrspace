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

package heartbeat

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := iamv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func getHeartbeat(t *testing.T, c client.Client) *iamv1alpha1.Revocation {
	t.Helper()
	var obj iamv1alpha1.Revocation
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: iamv1alpha1.IdentityNamespace, Name: Name}, &obj); err != nil {
		t.Fatalf("读心跳对象：%v", err)
	}
	return &obj
}

// 第一次写时创建心跳对象（Token 类、reason Heartbeat、spec.expiresAt = 现在 + 5 分钟），之后只改注解，
// spec 不动（spec 不可变）。
func TestBeatCreatesThenPatches(t *testing.T) {
	clk := &clock{t: time.Unix(1_797_000_000, 0)}
	c := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	w := &Writer{Client: c, Now: clk.Now}

	if err := w.Beat(t.Context()); err != nil {
		t.Fatalf("Beat() = %v", err)
	}
	obj := getHeartbeat(t, c)
	if obj.Spec.Type != iamv1alpha1.RevocationToken || obj.Spec.Subject != Name ||
		obj.Spec.Reason != iamv1alpha1.RevocationReasonHeartbeat || !obj.Spec.ExpiresAt.Equal(&metav1.Time{Time: clk.Now().Add(TTL)}) {
		t.Fatalf("心跳对象的 spec = %+v", obj.Spec)
	}
	if bt, ok := BeatTime(obj); !ok || !bt.Equal(clk.Now()) {
		t.Fatalf("BeatTime = %v, %v", bt, ok)
	}
	spec := obj.Spec
	rv := obj.ResourceVersion

	clk.Advance(Interval)
	if err := w.Beat(t.Context()); err != nil {
		t.Fatalf("第二次 Beat() = %v", err)
	}
	obj = getHeartbeat(t, c)
	if obj.ResourceVersion == rv {
		t.Fatal("第二次心跳应改动对象")
	}
	if obj.Spec != spec {
		t.Fatalf("心跳不应改 spec：%+v → %+v", spec, obj.Spec)
	}
	if bt, _ := BeatTime(obj); !bt.Equal(clk.Now()) {
		t.Fatalf("注解应是第二次心跳的时刻，得到 %v", bt)
	}
	if !w.LastSuccess().Equal(clk.Now()) {
		t.Fatalf("LastSuccess() = %v", w.LastSuccess())
	}
}

// 心跳对象被删后下一次心跳重建；与别的副本同时创建（AlreadyExists）时改注解即可。
func TestBeatRecreatesAndToleratesRace(t *testing.T) {
	clk := &clock{t: time.Unix(1_797_000_000, 0)}
	s := newScheme(t)
	var raced bool
	base := fake.NewClientBuilder().WithScheme(s).Build()
	c := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if !raced {
				raced = true
				// 别的副本抢先建了对象。
				other := obj.DeepCopyObject().(*iamv1alpha1.Revocation)
				other.Annotations = map[string]string{AnnotationBeat: "1"}
				if err := cl.Create(ctx, other); err != nil {
					return err
				}
				return apierrors.NewAlreadyExists(schema.GroupResource{Group: "iam.matrspace.com", Resource: "revocations"}, obj.GetName())
			}
			return cl.Create(ctx, obj, opts...)
		},
	})
	w := &Writer{Client: c, Now: clk.Now}
	if err := w.Beat(t.Context()); err != nil {
		t.Fatalf("AlreadyExists 时应改注解成功：%v", err)
	}
	if bt, _ := BeatTime(getHeartbeat(t, base)); !bt.Equal(clk.Now()) {
		t.Fatalf("抢先建的对象应被改上本次心跳，得到 %v", bt)
	}

	if err := base.Delete(t.Context(), getHeartbeat(t, base)); err != nil {
		t.Fatal(err)
	}
	clk.Advance(Interval)
	if err := w.Beat(t.Context()); err != nil {
		t.Fatalf("删后重建：%v", err)
	}
	if bt, _ := BeatTime(getHeartbeat(t, base)); !bt.Equal(clk.Now()) {
		t.Fatalf("重建的对象注解 = %v", bt)
	}
}

// 写失败时 Beat 返回错误、不更新 LastSuccess；就绪检查在开始运行后超过 MaxAge 没有写成功时失败，
// 没有运行心跳的副本总是就绪。
func TestReadyCheck(t *testing.T) {
	clk := &clock{t: time.Unix(1_797_000_000, 0)}
	var failing atomic.Bool
	failing.Store(true)
	c := interceptor.NewClient(fake.NewClientBuilder().WithScheme(newScheme(t)).Build(), interceptor.Funcs{
		Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
			if failing.Load() {
				return apierrors.NewServiceUnavailable("etcd is down")
			}
			return cl.Patch(ctx, obj, p, opts...)
		},
	})
	w := &Writer{Client: c, Now: clk.Now, Interval: time.Hour}
	if err := w.ReadyCheck(nil); err != nil {
		t.Fatalf("没有运行心跳时应就绪：%v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Start(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for w.started.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Start 没有运行")
		}
		time.Sleep(time.Millisecond)
	}
	if err := w.ReadyCheck(nil); err != nil {
		t.Fatalf("刚开始运行时应就绪：%v", err)
	}
	clk.Advance(MaxAge + time.Second)
	if err := w.ReadyCheck(nil); err == nil {
		t.Fatal("超过 MaxAge 没写成功时应不就绪")
	}
	if !w.LastSuccess().IsZero() {
		t.Fatal("写失败时不应记成功")
	}
	err := w.Beat(t.Context())
	if !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("Beat() 应带出 apiserver 的错误，得到 %v", err)
	}

	failing.Store(false)
	if err := w.Beat(t.Context()); err != nil {
		t.Fatalf("恢复后 Beat() = %v", err)
	}
	if err := w.ReadyCheck(nil); err != nil {
		t.Fatalf("写成功后应就绪：%v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Start() = %v", err)
	}
	if !w.NeedLeaderElection() {
		t.Fatal("心跳只该在选主的持有者上写")
	}
}

// Start 按间隔反复写，ctx 取消即返回。
func TestStartBeatsPeriodically(t *testing.T) {
	var mu sync.Mutex
	var beats []string
	c := interceptor.NewClient(fake.NewClientBuilder().WithScheme(newScheme(t)).Build(), interceptor.Funcs{
		Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
			mu.Lock()
			beats = append(beats, obj.GetName())
			mu.Unlock()
			return cl.Patch(ctx, obj, p, opts...)
		},
	})
	var n int64
	w := &Writer{Client: c, Interval: time.Millisecond, Now: func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		n++
		return time.Unix(1_797_000_000+n, 0)
	}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Start(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		got := len(beats)
		mu.Unlock()
		if got >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("5 秒内只写了 %d 次心跳", got)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Start() = %v", err)
	}
}

func TestBeatTime(t *testing.T) {
	for _, tc := range []struct {
		ann  map[string]string
		want int64
		ok   bool
	}{
		{nil, 0, false},
		{map[string]string{AnnotationBeat: "1797000000"}, 1797000000, true},
		{map[string]string{AnnotationBeat: ""}, 0, false},
		{map[string]string{AnnotationBeat: "-5"}, 0, false},
		{map[string]string{AnnotationBeat: "1e9"}, 0, false},
		{map[string]string{AnnotationBeat: strconv.FormatInt(1<<40, 10)}, 1 << 40, true},
	} {
		got, ok := BeatTime(&metav1.ObjectMeta{Annotations: tc.ann})
		if ok != tc.ok || (ok && got.Unix() != tc.want) {
			t.Errorf("BeatTime(%v) = %v, %v，期望 %d, %v", tc.ann, got, ok, tc.want, tc.ok)
		}
	}
}
