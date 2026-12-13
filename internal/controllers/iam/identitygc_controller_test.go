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

package iam

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver/revocation"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
	"matrspace.com/matrspace/internal/controllers"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/scheme"
)

const identityNS = iamv1alpha1.IdentityNamespace

var gcNow = time.Unix(1_797_000_000, 0)

func at(d time.Duration) metav1.Time { return metav1.NewTime(gcNow.Add(d)) }

// identityObjects 是每类各有“已到期”与“未到期”的一组对象（相对 gcNow）；名字以 expired- 开头的应被回收。
func identityObjects(namespace string) []client.Object { return identityObjectsAt(namespace, gcNow) }

func identityObjectsAt(namespace string, now time.Time) []client.Object {
	at := func(d time.Duration) metav1.Time { return metav1.NewTime(now.Add(d)) }
	meta := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: namespace} }
	code := func(name string, exp time.Duration, used bool) *iamv1alpha1.OAuthAuthorizationCode {
		return &iamv1alpha1.OAuthAuthorizationCode{ObjectMeta: meta(name), Spec: iamv1alpha1.OAuthAuthorizationCodeSpec{
			ClientID: "claude-code", Subject: "matr:user:alice", RequestID: "req-" + name, ExpiresAt: at(exp), Used: used, Request: "{}",
		}}
	}
	pkce := func(name string, exp time.Duration) *iamv1alpha1.OAuthPKCEChallenge {
		return &iamv1alpha1.OAuthPKCEChallenge{ObjectMeta: meta(name), Spec: iamv1alpha1.OAuthPKCEChallengeSpec{ClientID: "claude-code", ExpiresAt: at(exp)}}
	}
	grant := func(name string, idle, abs time.Duration) *iamv1alpha1.OAuthGrant {
		return &iamv1alpha1.OAuthGrant{ObjectMeta: meta(name), Spec: iamv1alpha1.OAuthGrantSpec{
			ClientID: "claude-code", Subject: "matr:user:alice", UserUID: "uid-1", Generation: 1,
			RotatedAt: metav1.NewMicroTime(now.Add(-time.Hour)), IdleExpiresAt: at(idle), AbsoluteExpiresAt: at(abs),
			Consent: iamv1alpha1.OAuthConsent{Scopes: []string{"mcp:read"}, GrantedAt: at(-time.Hour)},
		}}
	}
	rvk := func(name string, exp time.Duration) *iamv1alpha1.Revocation {
		return &iamv1alpha1.Revocation{ObjectMeta: meta(name), Spec: iamv1alpha1.RevocationSpec{
			Type: iamv1alpha1.RevocationToken, Subject: name, ExpiresAt: at(exp),
		}}
	}
	hb := rvk(heartbeat.Name, -time.Hour) // 心跳对象的 spec.expiresAt 早就过了，也不能删
	hb.Spec.Reason = iamv1alpha1.RevocationReasonHeartbeat
	return []client.Object{
		code("expired-code-unused", -time.Second, false),
		code("expired-code-used", -time.Second, true),
		code("live-code-used", 30*time.Second, true), // 已用而未到期：留到到期（重放要按它撤销族，H-6）
		pkce("expired-pkce", -time.Second),
		pkce("live-pkce", 30*time.Second),
		grant("expired-grant-idle", -time.Second, 30*24*time.Hour),
		grant("expired-grant-absolute", 7*24*time.Hour, -time.Second),
		grant("live-grant", 7*24*time.Hour, 30*24*time.Hour),
		rvk("expired-revocation", -RevocationRetentionGrace-time.Second), // 撤销条目过了到期还留 RevocationRetentionGrace
		rvk("live-revocation", time.Minute),
		rvk("live-revocation-boundary", -RevocationRetentionGrace), // 宽限正好用完的这一刻还不删（“已过”是严格的）
		hb,
	}
}

func newFakeGC(t *testing.T, objs ...client.Object) (*IdentityGC, client.Client, *prometheus.Registry) {
	t.Helper()
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
	reg := prometheus.NewRegistry()
	return &IdentityGC{Reader: c, Deleter: c, Now: func() time.Time { return gcNow }, Registerer: reg}, c, reg
}

func remaining(t *testing.T, c client.Client, namespace string) []string {
	t.Helper()
	var names []string
	for _, list := range []client.ObjectList{
		&iamv1alpha1.OAuthAuthorizationCodeList{}, &iamv1alpha1.OAuthPKCEChallengeList{},
		&iamv1alpha1.OAuthGrantList{}, &iamv1alpha1.RevocationList{},
	} {
		if err := c.List(t.Context(), list, client.InNamespace(namespace)); err != nil {
			t.Fatal(err)
		}
		switch l := list.(type) {
		case *iamv1alpha1.OAuthAuthorizationCodeList:
			for _, o := range l.Items {
				names = append(names, o.Name)
			}
		case *iamv1alpha1.OAuthPKCEChallengeList:
			for _, o := range l.Items {
				names = append(names, o.Name)
			}
		case *iamv1alpha1.OAuthGrantList:
			for _, o := range l.Items {
				names = append(names, o.Name)
			}
		case *iamv1alpha1.RevocationList:
			for _, o := range l.Items {
				names = append(names, o.Name)
			}
		}
	}
	slices.Sort(names)
	return names
}

// 一轮回收按 MCP 规格 10.4 的四条删掉到期的对象：授权码无论是否已用、PKCE 记录、空闲或绝对到期的授权记录、
// 到期的撤销条目；心跳对象、未到期的、别的命名空间里的都不动。
func TestSweepDeletesExpiredIdentityState(t *testing.T) {
	objs := append(identityObjects(identityNS), identityObjects("default")...)
	gc, c, reg := newFakeGC(t, objs...)
	swept, err := gc.Sweep(t.Context())
	if err != nil {
		t.Fatalf("Sweep() = %v", err)
	}
	if want := (Swept{AuthorizationCodes: 2, PKCEChallenges: 1, Grants: 2, Revocations: 1}); swept != want {
		t.Fatalf("Sweep() = %+v，期望 %+v", swept, want)
	}
	got := remaining(t, c, identityNS)
	want := []string{heartbeat.Name, "live-code-used", "live-grant", "live-pkce", "live-revocation", "live-revocation-boundary"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("剩下 %v，期望 %v", got, want)
	}
	if n := len(remaining(t, c, "default")); n != len(identityObjects("default")) {
		t.Fatalf("别的命名空间里的对象不应回收，剩 %d 个", n)
	}
	for kind, want := range map[string]float64{gcKindCodes: 2, gcKindPKCE: 1, gcKindGrants: 2, gcKindRevocations: 1} {
		if v := testutil.ToFloat64(gcMetricsFor(reg).deleted.WithLabelValues(kind)); v != want {
			t.Errorf("matr_identity_gc_deleted_total{kind=%s} = %v，期望 %v", kind, v, want)
		}
	}
	// 再来一轮：没有可删的。
	if swept, err := gc.Sweep(t.Context()); err != nil || swept != (Swept{}) {
		t.Fatalf("第二轮 Sweep() = %+v, %v", swept, err)
	}
}

// 回收与网关的时钟不必一致（决定 K-40 的心跳也不依赖它）：撤销条目的 spec.expiresAt 是凭据的自然到期，
// 回收再多留 RevocationRetentionGrace。controller-manager 的时钟比网关快、或验证方对 exp 留了宽限时，凭据
// 刚过 exp 的那段时间里回收不删它的撤销条目（否则登出的会话、用过的一次性凭据又能用）；过了宽限才删。
// 条目由网关的写入方写出（撤销与一次性标记），与线上一致。
func TestSweepKeepsRevocationsForRetentionGrace(t *testing.T) {
	if RevocationRetentionGrace != revocation.RetentionGrace {
		t.Fatalf("回收的宽限 %v 应与写入方的 revocation.RetentionGrace %v 相同", RevocationRetentionGrace, revocation.RetentionGrace)
	}
	if RevocationRetentionGrace < revocation.MaxVerifierLeeway+revocation.MaxClockSkew {
		t.Fatalf("宽限 %v 应不小于验证方的宽限加时钟偏差", RevocationRetentionGrace)
	}
	gc, c, _ := newFakeGC(t)
	w := &revocation.Writer{Client: c, Now: func() time.Time { return gcNow }, Registerer: prometheus.NewRegistry()}
	exp := gcNow.Add(10 * time.Minute) // 一枚访问令牌的自然到期
	if err := w.RevokeRequest(t.Context(), revocation.Request{Type: iamv1alpha1.RevocationToken, Subject: "jti-1", ExpiresAt: exp,
		Reason: iamv1alpha1.RevocationReasonClientRevoked}); err != nil {
		t.Fatal(err)
	}
	if err := w.MarkUsed(t.Context(), "reauth-1", exp); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		at   time.Time
		kept bool
	}{
		{"凭据刚到期", exp, true},
		{"验证方的宽限之内", exp.Add(revocation.MaxVerifierLeeway), true},
		{"宽限的最后一刻", exp.Add(RevocationRetentionGrace), true},
		{"过了宽限", exp.Add(RevocationRetentionGrace + time.Second), false},
	} {
		gc.Now = func() time.Time { return tc.at }
		if _, err := gc.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := 0
		if tc.kept {
			want = 2
		}
		if got := remaining(t, c, identityNS); len(got) != want {
			t.Fatalf("%s：剩 %v，期望 %d 条", tc.name, got, want)
		}
	}
}

// 删除带 UID 与 resourceVersion 的前置条件；冲突（缓存里的对象已被改过）与对象已不在都跳过、不算错误；
// 别的错误计入错误指标并返回，不影响同一轮里其余的对象。
func TestSweepPreconditionsAndErrors(t *testing.T) {
	gc, c, reg := newFakeGC(t, identityObjects(identityNS)...)
	var seen atomic.Int32
	gc.Deleter = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{
		Delete: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			seen.Add(1)
			do := &client.DeleteOptions{}
			do.ApplyOptions(opts)
			if do.Preconditions == nil || do.Preconditions.UID == nil || do.Preconditions.ResourceVersion == nil ||
				*do.Preconditions.ResourceVersion != obj.GetResourceVersion() {
				return fmt.Errorf("delete of %s without UID and resourceVersion preconditions", obj.GetName())
			}
			gr := schema.GroupResource{Group: "iam.matrspace.com"}
			switch obj.GetName() {
			case "expired-code-used":
				return apierrors.NewConflict(gr, obj.GetName(), errors.New("the object has been modified"))
			case "expired-pkce":
				return apierrors.NewNotFound(gr, obj.GetName())
			case "expired-grant-idle":
				return apierrors.NewInternalError(errors.New("etcd timeout"))
			}
			return cl.Delete(ctx, obj, opts...)
		},
	})
	swept, err := gc.Sweep(t.Context())
	if err == nil || !strings.Contains(err.Error(), "expired-grant-idle") || !strings.Contains(err.Error(), "etcd timeout") {
		t.Fatalf("Sweep() 应返回删除 expired-grant-idle 的错误，得到 %v", err)
	}
	if want := (Swept{AuthorizationCodes: 1, Grants: 1, Revocations: 1}); swept != want {
		t.Fatalf("Sweep() = %+v，期望 %+v", swept, want)
	}
	if seen.Load() != 6 {
		t.Fatalf("应尝试删除 6 个到期对象，实际 %d 个", seen.Load())
	}
	if v := testutil.ToFloat64(gcMetricsFor(reg).errors.WithLabelValues(gcKindGrants)); v != 1 {
		t.Fatalf("matr_identity_gc_errors_total{kind=oauthgrants} = %v", v)
	}
	if v := testutil.ToFloat64(gcMetricsFor(reg).errors.WithLabelValues(gcKindCodes)); v != 0 {
		t.Fatalf("冲突不算错误：%v", v)
	}
}

// 列出失败的那一类报错，别的几类照常回收。
func TestSweepListErrorIsolated(t *testing.T) {
	gc, c, _ := newFakeGC(t, identityObjects(identityNS)...)
	gc.Reader = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*iamv1alpha1.OAuthGrantList); ok {
				return apierrors.NewServiceUnavailable("apiserver unavailable")
			}
			return cl.List(ctx, list, opts...)
		},
	})
	swept, err := gc.Sweep(t.Context())
	if err == nil || !strings.Contains(err.Error(), "list grants") {
		t.Fatalf("Sweep() = %v，期望列授权记录的错误", err)
	}
	if want := (Swept{AuthorizationCodes: 2, PKCEChallenges: 1, Revocations: 1}); swept != want {
		t.Fatalf("Sweep() = %+v，期望 %+v", swept, want)
	}
}

// Start 立即回收一轮、之后按间隔回收，ctx 取消即返回 nil；缓存同步失败时（ctx 未取消）报错。
func TestStartLoop(t *testing.T) {
	gc, c, _ := newFakeGC(t, identityObjects(identityNS)...)
	gc.Interval = time.Millisecond
	var syncCalls atomic.Int32
	gc.synced = func(context.Context) bool { syncCalls.Add(1); return true }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- gc.Start(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for len(remaining(t, c, identityNS)) != 6 {
		if time.Now().After(deadline) {
			t.Fatalf("没有回收：%v", remaining(t, c, identityNS))
		}
		time.Sleep(time.Millisecond)
	}
	// 之后新到期的对象由后面的轮次回收。
	if err := c.Create(t.Context(), &iamv1alpha1.OAuthPKCEChallenge{
		ObjectMeta: metav1.ObjectMeta{Name: "expired-later", Namespace: identityNS},
		Spec:       iamv1alpha1.OAuthPKCEChallengeSpec{ClientID: "x", ExpiresAt: at(-time.Second)},
	}); err != nil {
		t.Fatal(err)
	}
	for len(remaining(t, c, identityNS)) != 6 {
		if time.Now().After(deadline) {
			t.Fatal("后面的轮次没有回收新到期的对象")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Start() = %v", err)
	}
	if syncCalls.Load() != 1 {
		t.Fatalf("应先等一次缓存同步，实际 %d 次", syncCalls.Load())
	}
	if !gc.NeedLeaderElection() {
		t.Fatal("回收只该在选主的持有者上运行")
	}

	gc.synced = func(context.Context) bool { return false }
	if err := gc.Start(t.Context()); err == nil {
		t.Fatal("缓存同步失败时 Start 应报错")
	}
}

// 回收器与心跳登记在 controller-manager 的登记表里。
func TestIdentityGCRegistered(t *testing.T) {
	if !slices.Contains(controllers.Registered(), IdentityGCControllerName) {
		t.Fatalf("%s 没有登记：%v", IdentityGCControllerName, controllers.Registered())
	}
}

// 在真实的 kube-apiserver 上按 controller-manager 的装法（setupIdentityGC：自己的缓存与客户端、心跳、就绪
// 检查）跑一遍：启动后第一轮就删掉到期的对象（含带前置条件的删除），心跳对象被建出来并带注解，就绪检查
// /readyz/revocation-heartbeat 通过；授权码在回收器的缓存里不带 spec.request。
func TestIdentityGCOnEnvtest(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: envtestutil.Assets(t),
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: identityNS}}); err != nil {
		t.Fatal(err)
	}
	// 以真实时间为准。
	for _, o := range identityObjectsAt(identityNS, time.Now()) {
		if o.GetName() == heartbeat.Name || o.GetName() == "live-revocation-boundary" {
			continue // 心跳对象由心跳写出来；“正好到期”的边界在单元测试里测
		}
		if err := c.Create(ctx, o); err != nil {
			t.Fatalf("创建 %s：%v", o.GetName(), err)
		}
	}

	probe := freeAddr(t)
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: s, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: probe,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := setupIdentityGC(mgr, controllers.DefaultOptions()); err != nil {
		t.Fatalf("setupIdentityGC() = %v", err)
	}
	mctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- mgr.Start(mctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Manager 退出时返回错误：%v", err)
		}
	})

	want := []string{heartbeat.Name, "live-code-used", "live-grant", "live-pkce", "live-revocation"}
	slices.Sort(want)
	deadline := time.Now().Add(30 * time.Second)
	for {
		got := remaining(t, c, identityNS)
		if slices.Equal(got, want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("30 秒内没有回收到期对象或没有写心跳：剩 %v，期望 %v", got, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
	var hb iamv1alpha1.Revocation
	if err := c.Get(ctx, client.ObjectKey{Namespace: identityNS, Name: heartbeat.Name}, &hb); err != nil {
		t.Fatal(err)
	}
	if _, ok := heartbeat.BeatTime(&hb); !ok || hb.Spec.Reason != iamv1alpha1.RevocationReasonHeartbeat {
		t.Fatalf("心跳对象 = %+v", hb)
	}

	resp, err := http.Get("http://" + probe + "/readyz/" + heartbeatReadyCheck)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/readyz/%s = %d", heartbeatReadyCheck, resp.StatusCode)
	}

	// 回收器自己的缓存里授权码不带 spec.request（它不在 Manager 的缓存里，这里直接验证变换函数）。
	code := &iamv1alpha1.OAuthAuthorizationCode{Spec: iamv1alpha1.OAuthAuthorizationCodeSpec{Request: strings.Repeat("x", 100)}}
	code.ManagedFields = []metav1.ManagedFieldsEntry{{Manager: "m"}}
	if out, _ := stripAuthorizationCodeRequest(code); out.(*iamv1alpha1.OAuthAuthorizationCode).Spec.Request != "" || code.ManagedFields != nil {
		t.Fatal("变换函数应去掉 spec.request 与 managedFields")
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}
