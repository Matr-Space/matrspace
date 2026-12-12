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

// Package tenantsync 是 agent 的租户同步：在应用器核心 internal/agent/apply 之上实现 RFC 0002 §6.5 的租户内容
// 应用语义——命名空间规则表（Decide）、内容里删掉的命名空间停用而不删除、显式删除的进度
// （status.namespaces.deleting/deleted），并为查询的过滤视图提供“平台组 → 有它的平台绑定的命名空间”的索引
// （决定 K-22；租户规格 T6 §8.3）。
//
// 拉取模块把每个 BundleDeployment 交给 Tenant：租户类经命名空间规则表再交给应用器，系统类直接交给应用器。
// 同一企业空间的分片由应用器按来源 tenant.ws.<企业空间 UID> 合并，只停用或清理不在任何一片里的对象。
//
// 设计依据：总体设计 4.3、4.4；RFC 0001 §10（RBAC 编译）、§10.5（命名空间归属）；RFC 0002 §6.5（租户内容）、
// §7.1（命名空间与身份）、§10.5（跨命名空间的候选）。
package tenantsync

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Name 是本模块的名字。
const Name = "tenantsync"

// Syncer 是租户同步模块。Start 一直运行到 ctx 取消。
type Syncer interface {
	// Name 返回模块名。
	Name() string
	// Start 运行同步循环，直到 ctx 取消。
	Start(ctx context.Context) error
	// NamespacesForGroups 返回断言里的企业空间组或项目组在其中有平台编译绑定的命名空间，
	// 供 /query 的过滤视图求候选（RFC 0001 §5.4 第 2 点、RFC 0002 §10.5）。
	NamespacesForGroups(groups []string) []string
}

// Noop 是空实现：不应用任何租户内容，索引为空。拉取模块接上 Tenant 之前，agent 的默认模块用它。
type Noop struct{}

var _ Syncer = Noop{}

// Name 实现 Syncer。
func (Noop) Name() string { return Name }

// Start 实现 Syncer。
func (Noop) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// NamespacesForGroups 实现 Syncer。空实现没有任何候选。
func (Noop) NamespacesForGroups([]string) []string { return nil }

// Options 是 Tenant 的组成部分。
type Options struct {
	// Applier 是应用器核心，已 Init。
	Applier *apply.Applier
	// Reader 读命名空间的现状。用 matr-applier-tenant 的客户端即可（租户上限有 namespaces 的 get）；不要用带
	// 缓存的读者：规则表要在写之前看到最新的归属标签。
	Reader client.Reader
	// AdoptAlpha1Namespaces 打开 alpha.1 的接管规则（租户规格 §8.6）。只有 hub 进程内的 agent 打开；v0.6 去掉。
	AdoptAlpha1Namespaces bool
	Log                   logr.Logger
}

// Tenant 是租户同步。方法可以并发调用（应用器按来源串行）。
type Tenant struct {
	opts  Options
	index atomic.Pointer[map[string][]string]
}

var _ Syncer = (*Tenant)(nil)

// New 返回租户同步。
func New(o Options) (*Tenant, error) {
	if o.Applier == nil || o.Reader == nil {
		return nil, errors.New("tenantsync: Applier and Reader are required")
	}
	t := &Tenant{opts: o}
	t.index.Store(&map[string][]string{})
	return t, nil
}

// Name 实现 Syncer。
func (t *Tenant) Name() string { return Name }

// Start 实现 Syncer：从本地清单建好索引，然后等到 ctx 取消。应用由拉取模块逐个调用 Apply、Delete、Replay。
func (t *Tenant) Start(ctx context.Context) error {
	t.rebuildIndex()
	<-ctx.Done()
	return nil
}

// Apply 应用一个 BundleDeployment。
func (t *Tenant) Apply(ctx context.Context, b apply.Bundle) (apply.Result, error) {
	return t.sync(ctx, apply.Request{Bundle: b})
}

// Delete 清理一个带删除时间戳的 BundleDeployment：租户分片被删除时，不在其余分片里的命名空间一律停用，不删除
// （RFC 0002 §6.5）。Result.Applied 为真时可以移除终结器。
func (t *Tenant) Delete(ctx context.Context, b apply.Bundle) (apply.Result, error) {
	return t.sync(ctx, apply.Request{Bundle: b, Deleting: true})
}

// Replay 按本地清单重放 uid 的最近一版内容（漂移修正，RFC 0002 §6.8、§6.9）。
func (t *Tenant) Replay(ctx context.Context, uid types.UID, mode apply.Mode) (apply.Result, error) {
	req, err := t.opts.Applier.ReplayRequest(uid, mode)
	if err != nil {
		return apply.Result{}, err
	}
	return t.sync(ctx, req)
}

func (t *Tenant) sync(ctx context.Context, req apply.Request) (apply.Result, error) {
	if req.Bundle.Class != deliveryv1alpha1.BundleClassTenant {
		return t.opts.Applier.Sync(ctx, req)
	}
	var decisions map[string]Decision
	req.Admit = func(ctx context.Context, v apply.View) (map[string]string, error) {
		var err error
		decisions, err = t.admit(ctx, v)
		if err != nil {
			return nil, err
		}
		hold := map[string]string{}
		for ns, d := range decisions {
			if d.Hold {
				hold[ns] = d.Message
			}
		}
		return hold, nil
	}
	res, err := t.opts.Applier.Sync(ctx, req)
	defer t.rebuildIndex()
	if err != nil {
		return res, err
	}

	// 只报告本分片内容里的命名空间：其余分片的由它们自己的状态报告。
	own := map[string]*unstructured.Unstructured{}
	if !req.Deleting {
		for _, u := range req.Bundle.Objects {
			if u.GetKind() == "Namespace" && u.GroupVersionKind().Group == "" {
				own[u.GetName()] = u
			}
		}
	}
	for _, ns := range sortedKeys(own) {
		d := decisions[ns]
		if d.Hold {
			res.Conflicts = append(res.Conflicts, apply.Failure{Object: "core/Namespace " + ns, Message: d.Reason + ": " + d.Message})
			res.Failed++
			continue
		}
		if own[ns].GetAnnotations()[names.AnnotationNamespaceDeletion] != names.NamespaceDeletionRequested {
			continue
		}
		gone, err := t.absent(ctx, ns)
		switch {
		case err != nil:
			return res, err
		case gone:
			res.NamespacesDeleted = append(res.NamespacesDeleted, ns)
		default:
			res.NamespacesDeleting = append(res.NamespacesDeleting, ns)
		}
	}
	slices.SortFunc(res.Conflicts, func(a, b apply.Failure) int { return strings.Compare(a.Object, b.Object) })
	return res, nil
}

// admit 读内容里与清单里每个命名空间的现状，按规则表判断。
func (t *Tenant) admit(ctx context.Context, v apply.View) (map[string]Decision, error) {
	desired := namespaces(v.Desired)
	previous := namespaces(v.Previous)
	check := map[string]bool{}
	for ns := range desired {
		check[ns] = true
	}
	for _, r := range v.Recorded {
		if r.Group == "" && r.Kind == "Namespace" {
			check[r.Name] = true
		}
	}
	out := map[string]Decision{}
	for _, ns := range sortedKeys(check) {
		live, err := t.namespace(ctx, ns)
		if err != nil {
			return nil, err
		}
		d := Decide(live, desired[ns], previous[ns], t.opts.AdoptAlpha1Namespaces)
		if d.Adopt {
			t.opts.Log.Info("adopting alpha.1 environment namespace", "namespace", ns, "source", v.Source.Owner)
		}
		out[ns] = d
	}
	return out, nil
}

// namespace 读命名空间的元数据；不存在时返回 nil。
func (t *Tenant) namespace(ctx context.Context, name string) (*metav1.ObjectMeta, error) {
	m := &metav1.PartialObjectMetadata{}
	m.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	err := t.opts.Reader.Get(ctx, client.ObjectKey{Name: name}, m)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m.ObjectMeta, nil
}

func (t *Tenant) absent(ctx context.Context, name string) (bool, error) {
	m, err := t.namespace(ctx, name)
	return m == nil, err
}

// NamespacesForGroups 实现 Syncer：断言里的组在其中有平台下发的 RoleBinding 的命名空间，排好序。索引取自本地
// 清单里各企业空间分片的最近一版内容（不是逐个核对过的集群现状）：它只给 /query 的过滤视图提供候选，每个候选
// 仍要经访问检查，多出来的候选不会多给权限。要删除的命名空间不列。
func (t *Tenant) NamespacesForGroups(groups []string) []string {
	idx := *t.index.Load()
	var out []string
	for _, g := range groups {
		out = append(out, idx[g]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// rebuildIndex 从本地清单重建组 → 命名空间的索引。
func (t *Tenant) rebuildIndex() {
	sets := map[string]map[string]bool{}
	for _, r := range t.opts.Applier.Inventory().Records() {
		if r.Class != deliveryv1alpha1.BundleClassTenant || r.Corrupt || !strings.HasPrefix(r.Source, deliveryv1alpha1.TenantWorkspacePrefix) {
			continue
		}
		objs, err := r.ContentObjects()
		if err != nil {
			t.opts.Log.Error(err, "cannot index inventory record", "bundleDeployment", r.Name)
			continue
		}
		deleting := map[string]bool{}
		for ns, u := range namespaces(objs) {
			deleting[ns] = u.GetAnnotations()[names.AnnotationNamespaceDeletion] == names.NamespaceDeletionRequested
		}
		for _, u := range objs {
			gvk := u.GroupVersionKind()
			if gvk.Group != rbacv1.GroupName || gvk.Kind != "RoleBinding" || deleting[u.GetNamespace()] {
				continue
			}
			var rb rbacv1.RoleBinding
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &rb); err != nil {
				continue
			}
			for _, s := range rb.Subjects {
				if s.Kind != rbacv1.GroupKind {
					continue
				}
				if sets[s.Name] == nil {
					sets[s.Name] = map[string]bool{}
				}
				sets[s.Name][rb.Namespace] = true
			}
		}
	}
	idx := make(map[string][]string, len(sets))
	for g, set := range sets {
		idx[g] = sortedKeys(set)
	}
	t.index.Store(&idx)
}

func namespaces(objs []*unstructured.Unstructured) map[string]*unstructured.Unstructured {
	out := map[string]*unstructured.Unstructured{}
	for _, u := range objs {
		if u.GetKind() == "Namespace" && u.GroupVersionKind().Group == "" {
			out[u.GetName()] = u
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
