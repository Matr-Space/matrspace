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

package revocation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
	"matrspace.com/matrspace/internal/cachefresh"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/scheme"
)

func startEnvtest(t *testing.T) (*rest.Config, client.Client) {
	t.Helper()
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
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}
	return cfg, c
}

// 在真实的 kube-apiserver 上走一遍网关一侧的撤销列表：写入方写的每类条目都被 CRD 接受（含 User 条目名字
// 与 notBefore 的 CEL 核对，决定 K-104）；同一用户先后两次撤销是两个对象，索引取较晚的 notBefore；索引经
// 网关同款的 controller-runtime 缓存（只缓存 matr-identity）收到条目；controller-manager 的心跳让它新鲜，
// 心跳停了 60 秒以上就落后（503），心跳恢复即新鲜。
func TestRevocationListOnEnvtest(t *testing.T) {
	cfg, c := startEnvtest(t)
	ctx := t.Context()

	idxClock := newClock()
	idxClock.t = time.Now()
	ix := NewIndex(IndexOptions{Now: idxClock.Now, Registerer: prometheus.NewRegistry()})
	s, _ := scheme.New()
	cc, err := cache.New(cfg, cache.Options{Scheme: s, ByObject: map[client.Object]cache.ByObject{
		&iamv1alpha1.Revocation{}: {Namespaces: map[string]cache.Config{ns: {}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	inf, err := cc.GetInformer(ctx, &iamv1alpha1.Revocation{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Attach(inf); err != nil {
		t.Fatal(err)
	}
	cacheCtx, stopCache := context.WithCancel(ctx)
	defer stopCache()
	go func() { _ = cc.Start(cacheCtx) }()
	if !cc.WaitForCacheSync(ctx) {
		t.Fatal("缓存没有同步")
	}
	waitFor(t, ix.Freshness().Synced)
	if _, err := ix.IsRevoked(Claims{SessionID: "nobody"}); !errors.Is(err, identity.ErrUnavailable) || reasonOf(err) != cachefresh.ReasonNoHeartbeat {
		t.Fatalf("还没有心跳时应 503，得到 %v", err)
	}

	// controller-manager 一侧写心跳（时刻各不相同，注解每次都变）。
	beatClock := newClock()
	beatClock.t = time.Now()
	hb := &heartbeat.Writer{Client: c, Now: beatClock.Now}
	beat := func() {
		t.Helper()
		beatClock.Advance(heartbeat.Interval)
		if err := hb.Beat(ctx); err != nil {
			t.Fatalf("写心跳：%v", err)
		}
	}
	beat()
	waitFor(t, func() bool { _, err := ix.IsRevoked(Claims{}); return err == nil })

	// 写入方写的条目都被 CRD 接受，并经 informer 进入索引。
	w := &Writer{Client: c, Count: ix.Len, Registerer: prometheus.NewRegistry()}
	now := time.Now()
	exp := now.Add(time.Hour)
	for _, req := range []Request{
		{Type: iamv1alpha1.RevocationSession, Subject: "sid-1", UserUID: "uid-1", ExpiresAt: exp, Reason: iamv1alpha1.RevocationReasonLogout},
		{Type: iamv1alpha1.RevocationGrant, Subject: "gid-1", ExpiresAt: exp, Reason: iamv1alpha1.RevocationReasonReplayDetected},
		{Type: iamv1alpha1.RevocationToken, Subject: "jti-1", ExpiresAt: exp},
		{Type: iamv1alpha1.RevocationUser, Subject: "uid-2", NotBefore: now.Add(-time.Hour).Add(300 * time.Millisecond), ExpiresAt: exp},
		{Type: iamv1alpha1.RevocationUser, Subject: "uid-2", NotBefore: now.Add(700 * time.Millisecond), ExpiresAt: exp},
	} {
		if err := w.RevokeRequest(ctx, req); err != nil {
			t.Fatalf("RevokeRequest(%+v) = %v", req, err)
		}
	}
	if err := w.MarkUsed(ctx, "reauth-1", exp); err != nil {
		t.Fatal(err)
	}
	if err := w.MarkUsed(ctx, "reauth-1", exp); !errors.Is(err, ErrAlreadyUsed) {
		t.Fatalf("第二次使用一次性凭据应 ErrAlreadyUsed，得到 %v", err)
	}
	waitFor(t, func() bool { return ix.Len() == 6 })
	ceilNow := ceilSecond(now.Add(700 * time.Millisecond))
	for _, tc := range []struct {
		c    Claims
		want bool
	}{
		{Claims{SessionID: "sid-1"}, true},
		{Claims{GrantID: "gid-1"}, true},
		{Claims{TokenID: "jti-1"}, true},
		{Claims{TokenID: "reauth-1"}, true},
		{Claims{UserUID: "uid-2", IssuedAt: ceilNow.Add(-time.Second)}, true},
		{Claims{UserUID: "uid-2", IssuedAt: ceilNow}, false},
		{Claims{SessionID: "sid-2", UserUID: "uid-1", IssuedAt: now}, false},
	} {
		got, err := ix.IsRevoked(tc.c)
		if err != nil || got != tc.want {
			t.Errorf("IsRevoked(%+v) = %v, %v，期望 %v", tc.c, got, err, tc.want)
		}
	}
	if nb, ok := ix.UserNotBefore("uid-2"); !ok || !nb.Equal(ceilNow) {
		t.Errorf("同一用户两条 User 条目，应取较晚的 notBefore %v，得到 %v", ceilNow, nb)
	}

	// 名字不带时刻的 User 条目被 CRD 拒绝（写入方误用会得到 Invalid，而不是悄悄的 AlreadyExists）。
	bad := &iamv1alpha1.Revocation{
		ObjectMeta: metav1.ObjectMeta{Name: iamv1alpha1.RevocationName(iamv1alpha1.RevocationUser, "uid-3"), Namespace: ns},
		Spec: iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationUser, Subject: "uid-3",
			NotBefore: &metav1.Time{Time: now}, ExpiresAt: metav1.NewTime(exp)},
	}
	if err := c.Create(ctx, bad); !apierrors.IsInvalid(err) {
		t.Fatalf("不带时刻的 User 条目名应被拒绝，得到 %v", err)
	}

	// 心跳停了：超过 60 秒即落后（索引用自己的时钟，不必真等一分钟）；已撤销的照常判撤销。
	idxClock.Advance(heartbeat.MaxAge + time.Second)
	if _, err := ix.IsRevoked(Claims{SessionID: "sid-9"}); reasonOf(err) != cachefresh.ReasonHeartbeatTooOld {
		t.Fatalf("心跳停了 60 秒以上应落后，得到 %v", err)
	}
	if revoked, err := ix.IsRevoked(Claims{SessionID: "sid-1"}); !revoked || err != nil {
		t.Fatalf("落后时已撤销的仍判撤销：%v, %v", revoked, err)
	}
	beat()
	waitFor(t, func() bool { _, err := ix.IsRevoked(Claims{SessionID: "sid-9"}); return err == nil })
}

// 真实的 ResourceQuota 准入（envtest 没有配额控制器，测试替它写 status）：配额满时单点撤销升级为 User
// 条目也写不进，写入方返回 ErrListFull、拒绝签发；配额腾出之后，软线上的撤销升级成功并合并该用户的单点条目。
// 这一条钉住 quotaExceeded 认得 kube-apiserver 实际返回的错误。
func TestQuotaOnEnvtest(t *testing.T) {
	_, c := startEnvtest(t)
	ctx := t.Context()
	const quotaName = "matr-identity-objects"
	countKey := corev1.ResourceName("count/revocations.iam.matrspace.com")
	setQuota := func(hard, used int64) {
		t.Helper()
		var q corev1.ResourceQuota
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: quotaName}, &q); err != nil {
			t.Fatal(err)
		}
		q.Status.Hard = corev1.ResourceList{countKey: *resource.NewQuantity(hard, resource.DecimalSI)}
		q.Status.Used = corev1.ResourceList{countKey: *resource.NewQuantity(used, resource.DecimalSI)}
		if err := c.Status().Update(ctx, &q); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Create(ctx, &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: quotaName, Namespace: ns},
		Spec:       corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{countKey: resource.MustParse("3")}},
	}); err != nil {
		t.Fatal(err)
	}
	setQuota(3, 0)

	count := 0
	w := &Writer{Client: c, SoftLimit: 3, Count: func() int { return count }, Registerer: prometheus.NewRegistry()}
	exp := time.Now().Add(time.Hour)
	for _, sid := range []string{"sid-1", "sid-2", "sid-3"} {
		if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: sid, UserUID: "uid-1", ExpiresAt: exp}); err != nil {
			t.Fatalf("配额内的撤销：%v", err)
		}
	}
	err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-4", UserUID: "uid-1", ExpiresAt: exp})
	if !errors.Is(err, ErrListFull) || !w.Full() || w.IssuanceAllowed() == nil {
		t.Fatalf("配额满时应 ErrListFull 并拒绝签发，得到 %v", err)
	}

	// 配额控制器的替身：按实际对象数改 used，腾出一格；软线上的撤销升级为 User 条目并合并掉单点条目。合并
	// 只删 creationTimestamp（apiserver 的时钟）早于 notBefore 1 秒加时钟偏差的条目，所以把写入方的时钟拨到
	// 两分钟后，相当于这些条目是两分钟前写的。
	setQuota(3, 3-1)
	count = 3
	w.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if err := c.Delete(ctx, &iamv1alpha1.Revocation{ObjectMeta: metav1.ObjectMeta{
		Name: iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-3"), Namespace: ns}}); err != nil {
		t.Fatal(err)
	}
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-4", UserUID: "uid-1", ExpiresAt: exp}); err != nil {
		t.Fatalf("软线上的撤销应升级成功：%v", err)
	}
	if w.Full() {
		t.Fatal("升级成功后不再算满")
	}
	var list iamv1alpha1.RevocationList
	if err := c.List(ctx, &list, client.InNamespace(ns)); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Spec.Type != iamv1alpha1.RevocationUser || list.Items[0].Spec.Subject != "uid-1" {
		t.Fatalf("应只剩 uid-1 的 User 条目，得到 %+v", list.Items)
	}
}
