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

package apply

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply/applytest"
	"matrspace.com/matrspace/internal/rbac/names"
)

// flakyPartGet 让读清单分片 Secret（不含目录）的前 left 次 GET 返回 503：apiserver 一时不可用。
type flakyPartGet struct {
	client.Client
	pfx string

	mu   sync.Mutex
	left int
}

func (c *flakyPartGet) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, ok := obj.(*corev1.Secret); ok && strings.HasPrefix(key.Name, c.pfx+"-") && key.Name != c.pfx+"-0" {
		c.mu.Lock()
		hit := c.left > 0
		if hit {
			c.left--
		}
		c.mu.Unlock()
		if hit {
			return apierrors.NewServiceUnavailable("injected: inventory part read")
		}
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

// lostHeadResponse 在 armed 为真时让下一次目录 UPDATE 照常写进去，但向调用方报告超时（响应丢了）。
type lostHeadResponse struct {
	client.Client
	head string

	mu    sync.Mutex
	armed bool
}

func (c *lostHeadResponse) arm() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.armed = true
}

func (c *lostHeadResponse) fired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.armed
}

func (c *lostHeadResponse) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	err := c.Client.Update(ctx, obj, opts...)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil && c.armed && obj.GetName() == c.head {
		c.armed = false
		obj.SetResourceVersion("") // 客户端没有看到新的 resourceVersion
		return apierrors.NewTimeoutError("injected: response lost", 1)
	}
	return err
}

// newApplier 返回一个以 inventoryClient 读写本测试清单的新应用器（还没 Init）。
func (f *fixture) newApplier(system, inventoryClient client.Client) *Applier {
	f.t.Helper()
	a, err := New(Options{System: system, Tenant: f.env.Tenant, Inventory: NewInventory(inventoryClient, names.SystemNamespace, f.pfx, logr.Discard()), Log: logr.Discard()})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func crbExists(f *fixture, name string) bool {
	return f.exists(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}})
}

func recordHas(rec Record, name string) bool {
	return slices.ContainsFunc(rec.Objects, func(r ObjectRef) bool { return r.Name == name })
}

// TestEnvtestTransientInventoryReadKeepsRevocation（S9）：v2 收回一条 cluster-admin 绑定，删除碰上暂时性错误，
// 记录留着它待重试；agent 重启时读分片又碰上一次 503。装载失败、Init 重试，记录完好；重试 v2 删掉了这条绑定。
// 修复之前，这次 503 让记录被标成读不回来，下一次应用拿新记录取代它，这条绑定从此没有人记得，状态却报告就绪。
func TestEnvtestTransientInventoryReadKeepsRevocation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	ops := rbU(t, "", "matr:t11:ops", names.ClusterAdmin, "t11-ops")
	other := rbU(t, "", "matr:t11:other", names.ClusterAdmin, "t11-other")
	if r := f.mustApply(bundle("t11-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 1, withOwner("system.admin", ops.DeepCopy(), other.DeepCopy())...)); !r.Complete {
		t.Fatalf("v1: %+v", r)
	}
	v2 := bundle("t11-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 2, withOwner("system.admin", other.DeepCopy())...)

	faulty := applytest.NewFaulty(f.env.System)
	faulty.Inject(applytest.Fault{Op: "delete", Kind: "ClusterRoleBinding", Name: "matr:t11:ops"})
	a2 := f.newApplier(faulty, f.env.Admin)
	if err := a2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := a2.Sync(ctx, Request{Bundle: v2}); err != nil || r.Applied || faulty.Left() != 0 {
		t.Fatalf("v2 with a failing delete: %+v %v", r, err)
	}
	if rec, _ := a2.Inventory().Get("t11-admin"); !recordHas(rec, "matr:t11:ops") || !crbExists(f, "matr:t11:ops") {
		t.Fatalf("the binding that could not be deleted must stay recorded: %+v", rec.Objects)
	}

	// 重启：读分片时 503 一次。
	a3 := f.newApplier(f.env.System, &flakyPartGet{Client: f.env.Admin, pfx: f.pfx, left: 1})
	if err := a3.Init(ctx); err == nil {
		t.Fatal("a transient read error must fail Init instead of marking the record unreadable")
	}
	if err := a3.Init(ctx); err != nil {
		t.Fatalf("retried Init: %v", err)
	}
	rec, _ := a3.Inventory().Get("t11-admin")
	if rec.Corrupt || !recordHas(rec, "matr:t11:ops") {
		t.Fatalf("record after the retried Init: %+v", rec)
	}
	if r, err := a3.Sync(ctx, Request{Bundle: v2}); err != nil || !r.Complete {
		t.Fatalf("v2 retry: %+v %v", r, err)
	}
	if crbExists(f, "matr:t11:ops") {
		t.Fatal("the revoked cluster-admin binding survived")
	}
	f.a = f.restart()
	if rec, _ := f.a.Inventory().Get("t11-admin"); rec.Corrupt || recordHas(rec, "matr:t11:ops") || !recordHas(rec, "matr:t11:other") {
		t.Fatalf("record after a clean restart: %+v", rec)
	}
}

// TestEnvtestApplyOverUnreadableRecord（S9）：记录确定读不回来（分片被篡改）时，应用也不拿新记录取代它：
// 返回 ErrRecordUnreadable，集群里什么都不动，记录留着，重放同样拒绝。
func TestEnvtestApplyOverUnreadableRecord(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	ops := rbU(t, "", "matr:t12:ops", names.ClusterAdmin, "t12-ops")
	other := rbU(t, "", "matr:t12:other", names.ClusterAdmin, "t12-other")
	if r := f.mustApply(bundle("t12-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 1, withOwner("system.admin", ops.DeepCopy(), other.DeepCopy())...)); !r.Complete {
		t.Fatalf("v1: %+v", r)
	}
	part := f.a.Inventory().head.Records["t12-admin"].Parts[0]
	var s corev1.Secret
	if err := f.env.Admin.Get(ctx, client.ObjectKey{Namespace: names.SystemNamespace, Name: part}, &s); err != nil {
		t.Fatal(err)
	}
	s.Data[partDataKey][len(s.Data[partDataKey])-1] ^= 0xff
	if err := f.env.Admin.Update(ctx, &s); err != nil {
		t.Fatal(err)
	}
	f.a = f.restart()

	v2 := bundle("t12-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 2, withOwner("system.admin", other.DeepCopy())...)
	r, err := f.sync(ctx, Request{Bundle: v2})
	if !errors.Is(err, ErrRecordUnreadable) || r.Applied || r.Complete || len(r.Failures) != 1 {
		t.Fatalf("apply over an unreadable record: %+v %v", r, err)
	}
	if !crbExists(f, "matr:t12:ops") || !crbExists(f, "matr:t12:other") {
		t.Fatal("nothing may change while the record is unreadable")
	}
	if rec, ok := f.a.Inventory().Get("t12-admin"); !ok || !rec.Corrupt {
		t.Fatalf("the unreadable record must not be replaced: %+v %v", rec, ok)
	}
	if _, err := f.replay("t12-admin", ModeTightenOnly); !errors.Is(err, ErrRecordUnreadable) {
		t.Fatalf("replay of an unreadable record: %v", err)
	}
}

// TestEnvtestUnreadableRecordIsReread（S9）：装载时分片不在（另一个写入者正在换记录、恢复之前），记录标成读不
// 回来；分片回来之后，应用之前先重读，读得回来就照常应用，收回的绑定照样删掉。
func TestEnvtestUnreadableRecordIsReread(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	ops := rbU(t, "", "matr:t13:ops", names.ClusterAdmin, "t13-ops")
	other := rbU(t, "", "matr:t13:other", names.ClusterAdmin, "t13-other")
	if r := f.mustApply(bundle("t13-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 1, withOwner("system.admin", ops.DeepCopy(), other.DeepCopy())...)); !r.Complete {
		t.Fatalf("v1: %+v", r)
	}
	part := f.a.Inventory().head.Records["t13-admin"].Parts[0]
	var s corev1.Secret
	if err := f.env.Admin.Get(ctx, client.ObjectKey{Namespace: names.SystemNamespace, Name: part}, &s); err != nil {
		t.Fatal(err)
	}
	if err := f.env.Admin.Delete(ctx, &s); err != nil {
		t.Fatal(err)
	}
	f.a = f.restart()
	if rec, _ := f.a.Inventory().Get("t13-admin"); !rec.Corrupt {
		t.Fatalf("a record whose part is missing must load as unreadable: %+v", rec)
	}
	restored := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: s.Namespace, Name: s.Name, Labels: s.Labels}, Type: s.Type, Data: s.Data}
	if err := f.env.Admin.Create(ctx, restored); err != nil {
		t.Fatal(err)
	}
	r := f.mustApply(bundle("t13-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 2, withOwner("system.admin", other.DeepCopy())...))
	if !r.Complete || crbExists(f, "matr:t13:ops") {
		t.Fatalf("after the re-read the revocation must be applied: %+v", r)
	}
}

// TestEnvtestLostInventoryHeadResponse（S10）：目录写进去了，响应丢了。修复之前，Put 删掉了已提交的目录指向的
// 新分片、resourceVersion 停在旧值：之后每次应用都在先写意图时冲突，收回的 cluster-admin 绑定一直删不掉；重启
// 后记录读不回来，再按坏记录被取代，这条绑定就永远留下。修复之后重读目录认出写入已经提交，这次应用照常做完。
func TestEnvtestLostInventoryHeadResponse(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	keep := rbU(t, "", "matr:t14:keep", names.ClusterAdmin, "t14-keep")
	gone := rbU(t, "", "matr:t14:gone", names.ClusterAdmin, "t14-gone")
	if r := f.mustApply(bundle("t14-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 1, withOwner("system.admin", keep.DeepCopy(), gone.DeepCopy())...)); !r.Complete {
		t.Fatalf("v1: %+v", r)
	}
	lost := &lostHeadResponse{Client: f.env.Admin, head: f.pfx + "-0"}
	a := f.newApplier(f.env.System, lost)
	// 装载时的 fence 写入也可能丢响应：Init 失败，重试即可。
	lost.arm()
	if err := a.Init(ctx); err == nil || !lost.fired() {
		t.Fatalf("Init with a lost fence response: %v (fired %v)", err, lost.fired())
	}
	if err := a.Init(ctx); err != nil {
		t.Fatal(err)
	}
	// 先写意图的那次目录写入丢了响应。
	lost.arm()
	v2 := bundle("t14-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 2, withOwner("system.admin", keep.DeepCopy())...)
	r, err := a.Sync(ctx, Request{Bundle: v2})
	if err != nil || !r.Complete || !lost.fired() {
		t.Fatalf("v2 with a lost head response: %+v %v (fired %v)", r, err, lost.fired())
	}
	if crbExists(f, "matr:t14:gone") {
		t.Fatal("the revoked cluster-admin binding survived")
	}
	// 后面的写入不会卡在旧的 resourceVersion 上。
	v3 := bundle("t14-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 3, withOwner("system.admin", keep.DeepCopy())...)
	if r, err := a.Sync(ctx, Request{Bundle: v3}); err != nil || !r.Complete {
		t.Fatalf("v3: %+v %v", r, err)
	}
	f.a = f.restart()
	rec, _ := f.a.Inventory().Get("t14-admin")
	if rec.Corrupt || rec.AppliedGeneration != 3 || recordHas(rec, "matr:t14:gone") || !recordHas(rec, "matr:t14:keep") {
		t.Fatalf("record after a restart: %+v", rec)
	}
}
