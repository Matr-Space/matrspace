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

package tenantsync

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply"
	"matrspace.com/matrspace/internal/agent/apply/applytest"
	"matrspace.com/matrspace/internal/rbac/names"
)

func TestMain(m *testing.M) {
	code := m.Run()
	applytest.Stop()
	os.Exit(code)
}

const viewRole = "matr:role:project:ts-view"

type fixture struct {
	t   *testing.T
	env *applytest.Env
	ts  *Tenant
}

func newFixture(t *testing.T, adoptAlpha1 bool) *fixture {
	env := applytest.Setup(t)
	cr := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: viewRole},
		Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}}}
	if err := env.Admin.Create(t.Context(), cr); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	pfx := "ts-" + strings.ToLower(strings.NewReplacer("/", "-", "_", "-").Replace(t.Name()))
	if len(pfx) > 50 {
		pfx = pfx[:50]
	}
	a, err := apply.New(apply.Options{System: env.System, Tenant: env.Tenant,
		Inventory: apply.NewInventory(env.Admin, names.SystemNamespace, pfx, logr.Discard()), Log: logr.Discard()})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	ts, err := New(Options{Applier: a, Reader: env.Tenant, AdoptAlpha1Namespaces: adoptAlpha1, Log: logr.Discard()})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, env: env, ts: ts}
}

// env 描述内容里的一个环境命名空间。
type env struct {
	name, claim, projectUID string
	deletion                bool
	quota, policy           bool
	groups                  []string
}

func toU(t *testing.T, o runtime.Object, apiVersion, kind, owner string) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: m}
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	unstructured.RemoveNestedField(u.Object, "status")
	unstructured.RemoveNestedField(u.Object, "spec", "finalizers")
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	l := u.GetLabels()
	if l == nil {
		l = map[string]string{}
	}
	l[deliveryv1alpha1.LabelOwner] = owner
	u.SetLabels(l)
	return u
}

// shard 渲染一个企业空间分片的内容，写法与租户规格 §6.5 的成员产物一致。
func shard(t *testing.T, owner string, envs ...env) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for _, e := range envs {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: e.name, Labels: map[string]string{
			names.LabelNamespaceOwner:              e.claim,
			tenantv1alpha1.LabelProjectEnvironment: "true",
			"pod-security.kubernetes.io/enforce":   "baseline",
			"pod-security.kubernetes.io/warn":      "restricted",
			tenantv1alpha1.LabelWorkspace:          "ts",
			"app.kubernetes.io/managed-by":         "matrspace", // 不是平台的键，应用器去掉它
		}}}
		if e.projectUID != "" || e.deletion {
			ns.Annotations = map[string]string{}
			if e.projectUID != "" {
				ns.Annotations[tenantv1alpha1.AnnotationProjectUID] = e.projectUID
			}
			if e.deletion {
				ns.Annotations[names.AnnotationNamespaceDeletion] = names.NamespaceDeletionRequested
			}
		}
		out = append(out, toU(t, ns, "v1", "Namespace", owner))
		var subjects []rbacv1.Subject
		for _, g := range e.groups {
			subjects = append(subjects, rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: g})
		}
		out = append(out, toU(t, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: e.name, Name: "matr:project:viewer"},
			RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: viewRole}, Subjects: subjects},
			"rbac.authorization.k8s.io/v1", "RoleBinding", owner))
		if e.quota {
			out = append(out, toU(t, &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Namespace: e.name, Name: "matr-quota"},
				Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{"pods": resource.MustParse("10")}}}, "v1", "ResourceQuota", owner))
		}
		if e.policy {
			out = append(out, toU(t, &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: e.name, Name: "matr-default"},
				Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}}},
				"networking.k8s.io/v1", "NetworkPolicy", owner))
		}
	}
	return out
}

func bundle(uid, name string, gen int64, objs []*unstructured.Unstructured) apply.Bundle {
	return apply.Bundle{UID: types.UID(uid), Name: name, Class: deliveryv1alpha1.BundleClassTenant,
		Epoch: opsv1alpha1.EpochRef{Sequence: 1, ID: "e"}, Generation: gen, Digest: fmt.Sprintf("sha256:%064d", gen), Objects: objs}
}

func (f *fixture) apply(b apply.Bundle) apply.Result {
	f.t.Helper()
	r, err := f.ts.Apply(f.t.Context(), b)
	if err != nil {
		f.t.Fatalf("apply %s: %v", b.Name, err)
	}
	return r
}

func (f *fixture) ns(name string) *corev1.Namespace {
	f.t.Helper()
	var n corev1.Namespace
	err := f.env.Admin.Get(f.t.Context(), client.ObjectKey{Name: name}, &n)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return &n
}

func (f *fixture) has(o client.Object) bool {
	f.t.Helper()
	err := f.env.Admin.Get(f.t.Context(), client.ObjectKeyFromObject(o), o)
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return true
}

func (f *fixture) precreate(name string, labels, annotations map[string]string) {
	f.t.Helper()
	if err := f.env.Admin.Create(f.t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels, Annotations: annotations}}); err != nil {
		f.t.Fatal(err)
	}
}

func rb(ns string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "matr:project:viewer"}}
}

func conflictsOn(r apply.Result) []string {
	var out []string
	for _, c := range r.Conflicts {
		out = append(out, c.Object)
	}
	return out
}

// TestEnvtestNamespaceRuleTable 逐行验证 RFC 0002 §6.5 的命名空间规则表与“只管平台的键”。
func TestEnvtestNamespaceRuleTable(t *testing.T) {
	f := newFixture(t, false)
	const owner = "tenant.ws.ts1-uid"
	f.precreate("ts1-same", map[string]string{names.LabelNamespaceOwner: "c-same", "team": "blue"}, nil)
	f.precreate("ts1-other", map[string]string{names.LabelNamespaceOwner: "c-someone-else"}, nil)
	f.precreate("ts1-unowned", map[string]string{"team": "red"}, nil)
	f.precreate("ts1-alpha1", map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true"}, map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-1"})

	r := f.apply(bundle("ts1", "tenant.ws.ts1.0", 1, shard(t, owner,
		env{name: "ts1-new", claim: "c-new", quota: true, policy: true, groups: []string{"g-new"}},
		env{name: "ts1-same", claim: "c-same", groups: []string{"g-same"}},
		env{name: "ts1-other", claim: "c-mine", groups: []string{"g-other"}},
		env{name: "ts1-unowned", claim: "c-unowned", groups: []string{"g-unowned"}},
		env{name: "ts1-alpha1", claim: "c-alpha1", projectUID: "p-1", groups: []string{"g-alpha1"}},
	)))
	if !r.Applied || len(r.Failures) != 0 {
		t.Fatalf("result %+v", r)
	}
	want := []string{"core/Namespace ts1-alpha1", "core/Namespace ts1-other", "core/Namespace ts1-unowned"}
	if got := conflictsOn(r); !slices.Equal(got, want) {
		t.Fatalf("conflicts = %v, want %v (adoption is off on members)", got, want)
	}

	// 不存在 → 创建，带内容给出的归属值；不是平台的键没有写上。
	n := f.ns("ts1-new")
	if n == nil || n.Labels[names.LabelNamespaceOwner] != "c-new" || n.Labels[deliveryv1alpha1.LabelOwner] != owner ||
		n.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Fatalf("created namespace: %+v", n)
	}
	if _, ok := n.Labels["app.kubernetes.io/managed-by"]; ok {
		t.Fatal("a non-platform label was written onto the namespace")
	}
	if !f.has(rb("ts1-new")) || !f.has(&corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Namespace: "ts1-new", Name: "matr-quota"}}) {
		t.Fatal("namespace content missing")
	}

	// 已存在、归属相同 → 应用，用户的标签不动。
	n = f.ns("ts1-same")
	if n.Labels["team"] != "blue" || n.Labels[deliveryv1alpha1.LabelOwner] != owner || !f.has(rb("ts1-same")) {
		t.Fatalf("same-claim namespace: %+v", n.Labels)
	}

	// 归属不同、没有归属 → 不应用；命名空间与其中都不动。
	for _, name := range []string{"ts1-other", "ts1-unowned", "ts1-alpha1"} {
		n := f.ns(name)
		if _, ok := n.Labels[deliveryv1alpha1.LabelOwner]; ok || f.has(rb(name)) {
			t.Fatalf("%s was touched: %+v", name, n.Labels)
		}
	}
	if f.ns("ts1-other").Labels[names.LabelNamespaceOwner] != "c-someone-else" {
		t.Fatal("the other claim's owner label changed")
	}

	// 索引：组 → 有它的平台绑定的命名空间（取内容，挡下的也列为候选，访问检查另做）。
	if got := f.ts.NamespacesForGroups([]string{"g-new", "g-same", "nobody"}); !slices.Equal(got, []string{"ts1-new", "ts1-same"}) {
		t.Fatalf("index = %v", got)
	}
}

// TestEnvtestAlpha1Adoption：hub 进程内的 agent 打开 alpha.1 的接管规则，同一项目的环境命名空间被接管。
func TestEnvtestAlpha1Adoption(t *testing.T) {
	f := newFixture(t, true)
	const owner = "tenant.ws.ts2-uid"
	f.precreate("ts2-alpha1", map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true", "team": "x"}, map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-2"})
	f.precreate("ts2-foreign", map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true"}, map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-other"})
	r := f.apply(bundle("ts2", "tenant.ws.ts2.0", 1, shard(t, owner,
		env{name: "ts2-alpha1", claim: "c-2", projectUID: "p-2", groups: []string{"g"}},
		env{name: "ts2-foreign", claim: "c-3", projectUID: "p-3", groups: []string{"g"}},
	)))
	if got := conflictsOn(r); !slices.Equal(got, []string{"core/Namespace ts2-foreign"}) {
		t.Fatalf("conflicts = %v", got)
	}
	n := f.ns("ts2-alpha1")
	if n.Labels[names.LabelNamespaceOwner] != "c-2" || n.Labels["team"] != "x" || !f.has(rb("ts2-alpha1")) {
		t.Fatalf("alpha.1 namespace not adopted: %+v", n.Labels)
	}
}

// TestEnvtestDisableInsteadOfDelete：内容里删掉的命名空间不删除：平台的绑定与配额删掉、标为停用、清掉归属标签，
// NetworkPolicy 与用户的标签留着；被别人认领了的不停用，每次都报冲突；整个分片删除时同样只停用，被别人认领
// 了的命名空间不动，但其中本分片的绑定与配额删掉（留下的同名绑定会被以后同名的组继承）。
func TestEnvtestDisableInsteadOfDelete(t *testing.T) {
	f := newFixture(t, false)
	ctx := t.Context()
	const owner = "tenant.ws.ts3-uid"
	a := env{name: "ts3-a", claim: "c-a", quota: true, policy: true, groups: []string{"g"}}
	b := env{name: "ts3-b", claim: "c-b", groups: []string{"g"}}
	c := env{name: "ts3-c", claim: "c-c", groups: []string{"g"}}
	if r := f.apply(bundle("ts3", "tenant.ws.ts3.0", 1, shard(t, owner, a, b, c))); !r.Applied || len(r.Conflicts) != 0 {
		t.Fatalf("%+v", r)
	}
	// 用户在 ts3-a 上打了自己的标签；ts3-b 被别人重新认领（模拟释放后被别的企业空间导入）。
	n := f.ns("ts3-a")
	n.Labels["team"] = "blue"
	if err := f.env.Admin.Update(ctx, n); err != nil {
		t.Fatal(err)
	}
	nb := f.ns("ts3-b")
	nb.Labels[names.LabelNamespaceOwner] = "c-someone-else"
	if err := f.env.Admin.Update(ctx, nb); err != nil {
		t.Fatal(err)
	}

	r := f.apply(bundle("ts3", "tenant.ws.ts3.0", 2, shard(t, owner, c)))
	if !r.Applied {
		t.Fatalf("%+v", r)
	}
	// ts3-b 已不在内容里，但还记在本分片的清单里：照样报冲突，不悄悄留着。
	if got := conflictsOn(r); !slices.Equal(got, []string{"core/Namespace ts3-b"}) {
		t.Fatalf("a held namespace removed from the content must be reported: conflicts %v", got)
	}
	n = f.ns("ts3-a")
	if n == nil {
		t.Fatal("a namespace removed from the content must not be deleted")
	}
	if n.Labels[names.LabelNamespaceState] != names.NamespaceStateDisabled || n.Labels["team"] != "blue" ||
		n.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Fatalf("disabled namespace labels: %+v", n.Labels)
	}
	for _, k := range []string{names.LabelNamespaceOwner, deliveryv1alpha1.LabelOwner, tenantv1alpha1.LabelProjectEnvironment} {
		if _, ok := n.Labels[k]; ok {
			t.Fatalf("label %s kept on the disabled namespace: %+v", k, n.Labels)
		}
	}
	if f.has(rb("ts3-a")) || f.has(&corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Namespace: "ts3-a", Name: "matr-quota"}}) {
		t.Fatal("platform bindings and quotas must be removed from a disabled namespace")
	}
	if !f.has(&networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: "ts3-a", Name: "matr-default"}}) {
		t.Fatal("the network policy must stay in the disabled namespace")
	}
	// 被别人认领的 ts3-b：不停用。
	nb = f.ns("ts3-b")
	if _, ok := nb.Labels[names.LabelNamespaceState]; ok || nb.Labels[names.LabelNamespaceOwner] != "c-someone-else" {
		t.Fatalf("a namespace claimed elsewhere was disabled: %+v", nb.Labels)
	}
	// 停用后同一内容再加回来：没有归属标签，按冲突处理（释放后只能走导入）。
	r = f.apply(bundle("ts3", "tenant.ws.ts3.0", 3, shard(t, owner, a, c)))
	if got := conflictsOn(r); !slices.Equal(got, []string{"core/Namespace ts3-a", "core/Namespace ts3-b"}) {
		t.Fatalf("re-adding a released namespace: conflicts %v", got)
	}
	if !f.has(rb("ts3-b")) {
		t.Fatal("the binding in a namespace claimed elsewhere is left alone while the shard lives")
	}

	// 整个分片删除：其余命名空间同样停用，记录去掉；被别人认领的 ts3-b 本身不动、报冲突，其中本分片的绑定删掉。
	r, err := f.ts.Delete(ctx, bundle("ts3", "tenant.ws.ts3.0", 4, nil))
	if err != nil || !r.Applied || !r.Complete {
		t.Fatalf("delete: %+v %v", r, err)
	}
	if got := conflictsOn(r); !slices.Equal(got, []string{"core/Namespace ts3-b"}) {
		t.Fatalf("delete: conflicts %v", got)
	}
	if f.ns("ts3-c").Labels[names.LabelNamespaceState] != names.NamespaceStateDisabled || f.has(rb("ts3-c")) {
		t.Fatal("deleting the shard must disable its namespaces")
	}
	if f.has(rb("ts3-b")) {
		t.Fatal("deleting the shard must not orphan its binding in a namespace claimed elsewhere")
	}
	if nb := f.ns("ts3-b"); nb.Labels[names.LabelNamespaceOwner] != "c-someone-else" || nb.Labels[names.LabelNamespaceState] != "" {
		t.Fatalf("the namespace claimed elsewhere was touched: %+v", nb.Labels)
	}
	if _, ok := f.ts.opts.Applier.Inventory().Get("ts3"); ok {
		t.Fatal("record kept after the shard was cleaned up")
	}
}

// TestEnvtestExplicitDeletion：带 matrspace.com/deletion: Requested 的命名空间先打上注解再删除，删除中与删除完成
// 分别报告；从没建出来的不创建，直接报告已删除；归属不同的不删除。
func TestEnvtestExplicitDeletion(t *testing.T) {
	f := newFixture(t, false)
	ctx := t.Context()
	const owner = "tenant.ws.ts4-uid"
	keep := env{name: "ts4-keep", claim: "c-keep", groups: []string{"g"}}
	del := env{name: "ts4-del", claim: "c-del", groups: []string{"g"}, policy: true}
	if r := f.apply(bundle("ts4", "tenant.ws.ts4.0", 1, shard(t, owner, keep, del))); !r.Applied {
		t.Fatalf("%+v", r)
	}
	del.deletion = true
	never := env{name: "ts4-never", claim: "c-never", deletion: true, groups: []string{"g"}}
	r := f.apply(bundle("ts4", "tenant.ws.ts4.0", 2, shard(t, owner, keep, del, never)))
	if !r.Applied || !slices.Equal(r.NamespacesDeleting, []string{"ts4-del"}) || !slices.Equal(r.NamespacesDeleted, []string{"ts4-never"}) {
		t.Fatalf("progress: deleting %v deleted %v (%+v)", r.NamespacesDeleting, r.NamespacesDeleted, r)
	}
	n := f.ns("ts4-del")
	if n == nil || n.DeletionTimestamp == nil || n.Annotations[names.AnnotationNamespaceDeletion] != names.NamespaceDeletionRequested {
		t.Fatalf("namespace not being deleted with the annotation: %+v", n)
	}
	if f.has(rb("ts4-del")) {
		t.Fatal("bindings must be deleted before the namespace (step 1)")
	}
	if f.ns("ts4-never") != nil {
		t.Fatal("a namespace requested for deletion must never be created")
	}
	// envtest 没有命名空间控制器：替它 finalize。
	n.Spec.Finalizers = nil
	if _, err := f.env.Kube.CoreV1().Namespaces().Finalize(ctx, n, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 50*time.Millisecond, 10*time.Second, true, func(context.Context) (bool, error) {
		return f.ns("ts4-del") == nil, nil
	}); err != nil {
		t.Fatal("namespace never went away")
	}
	r = f.apply(bundle("ts4", "tenant.ws.ts4.0", 2, shard(t, owner, keep, del, never)))
	if !slices.Equal(r.NamespacesDeleted, []string{"ts4-del", "ts4-never"}) || len(r.NamespacesDeleting) != 0 {
		t.Fatalf("after the namespace went away: deleting %v deleted %v", r.NamespacesDeleting, r.NamespacesDeleted)
	}
	if f.ns("ts4-keep") == nil {
		t.Fatal("the other namespace was touched")
	}

	// 归属不同的命名空间即使带删除注解也不删除。
	f.precreate("ts4-foreign", map[string]string{names.LabelNamespaceOwner: "c-someone-else"}, nil)
	foreign := env{name: "ts4-foreign", claim: "c-foreign", deletion: true, groups: []string{"g"}}
	r = f.apply(bundle("ts4", "tenant.ws.ts4.0", 3, shard(t, owner, keep, foreign)))
	if got := conflictsOn(r); !slices.Equal(got, []string{"core/Namespace ts4-foreign"}) || slices.Contains(r.NamespacesDeleting, "ts4-foreign") {
		t.Fatalf("foreign namespace: conflicts %v, deleting %v", got, r.NamespacesDeleting)
	}
	if n := f.ns("ts4-foreign"); n == nil || n.DeletionTimestamp != nil {
		t.Fatal("a namespace owned by another claim was deleted")
	}
}

// TestEnvtestWorkspaceBuckets：同一企业空间的两个桶合并成一个来源：一个桶的变化不清理另一个桶里的对象。
func TestEnvtestWorkspaceBuckets(t *testing.T) {
	f := newFixture(t, false)
	const owner = "tenant.ws.ts5-uid"
	a := env{name: "ts5-a", claim: "c-a", groups: []string{"g"}}
	b := env{name: "ts5-b", claim: "c-b", groups: []string{"g"}}
	if r := f.apply(bundle("ts5-0", "tenant.ws.ts5.0", 1, shard(t, owner, a))); !r.Applied {
		t.Fatalf("%+v", r)
	}
	if r := f.apply(bundle("ts5-1", "tenant.ws.ts5.1", 1, shard(t, owner, b))); !r.Applied {
		t.Fatalf("%+v", r)
	}
	// 桶 0 变空：只停用它自己的命名空间。
	if r := f.apply(bundle("ts5-0", "tenant.ws.ts5.0", 2, nil)); !r.Applied {
		t.Fatalf("%+v", r)
	}
	if f.ns("ts5-a").Labels[names.LabelNamespaceState] != names.NamespaceStateDisabled {
		t.Fatal("bucket 0's namespace not disabled")
	}
	if nb := f.ns("ts5-b"); nb.Labels[names.LabelNamespaceOwner] != "c-b" || !f.has(rb("ts5-b")) {
		t.Fatal("bucket 1's namespace was touched by a change in bucket 0")
	}
	// 一个分片在两个桶里同时列着同一个命名空间（翻倍搬家的中间状态）：不冲突，删掉一边不停用它。
	if r := f.apply(bundle("ts5-0", "tenant.ws.ts5.0", 3, shard(t, owner, b))); !r.Applied || len(r.Conflicts) != 0 {
		t.Fatalf("%+v", r)
	}
	if r := f.apply(bundle("ts5-1", "tenant.ws.ts5.1", 2, nil)); !r.Applied {
		t.Fatalf("%+v", r)
	}
	if nb := f.ns("ts5-b"); nb.Labels[names.LabelNamespaceOwner] != "c-b" || !f.has(rb("ts5-b")) {
		t.Fatalf("a namespace still listed by the other bucket was disabled: %+v", nb.Labels)
	}
}

// TestEnvtestSystemPassThrough：系统类直接交给应用器（不经命名空间规则表）。
func TestEnvtestSystemPassThrough(t *testing.T) {
	f := newFixture(t, false)
	cr := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
		"metadata": map[string]any{"name": "matr:ts6:x"}, "rules": []any{}}}
	r, err := f.ts.Apply(t.Context(), apply.Bundle{UID: "ts6", Name: "system.about", Class: deliveryv1alpha1.BundleClassSystem,
		Epoch: opsv1alpha1.EpochRef{Sequence: 1, ID: "e"}, Generation: 1, Objects: []*unstructured.Unstructured{cr}})
	if err != nil || !r.Applied {
		t.Fatalf("%+v %v", r, err)
	}
	if !f.has(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr:ts6:x"}}) {
		t.Fatal("system content not applied")
	}
	if r, err := f.ts.Replay(t.Context(), "ts6", apply.ModeNormal); err != nil || !r.Applied {
		t.Fatalf("replay: %+v %v", r, err)
	}
}
