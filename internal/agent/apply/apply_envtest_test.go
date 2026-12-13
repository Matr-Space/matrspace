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
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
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
	"matrspace.com/matrspace/internal/agent/apply/applytest"
	"matrspace.com/matrspace/internal/rbac/names"
)

func TestMain(m *testing.M) {
	code := m.Run()
	applytest.Stop()
	os.Exit(code)
}

// fixture 是一个测试自己的应用器：清单前缀按测试名区分，测试之间互不干扰。
type fixture struct {
	t   *testing.T
	env *applytest.Env
	a   *Applier
	pfx string
	// tenant 不为空时代替 env.Tenant 作租户应用身份的客户端（注入失败用）。
	tenant client.Client
}

func newFixture(t *testing.T) *fixture {
	env := applytest.Setup(t)
	pfx := "inv-" + strings.ToLower(strings.NewReplacer("/", "-", "_", "-").Replace(t.Name()))
	if len(pfx) > 50 {
		pfx = pfx[:50]
	}
	f := &fixture{t: t, env: env, pfx: pfx}
	// 绑定引用的角色要先存在：租户应用身份建绑定要过 RBAC 的防提权检查。
	for _, name := range []string{"matr:role:project:x", "matr:role:project:t3-view"} {
		cr := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: []rbacv1.PolicyRule{podsGet}}
		if err := env.Admin.Create(t.Context(), cr); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	}
	f.a = f.restart()
	return f
}

// restart 换一个新的应用器（同一份清单），模拟 agent 重启。
func (f *fixture) restart() *Applier {
	f.t.Helper()
	tenant := f.tenant
	if tenant == nil {
		tenant = f.env.Tenant
	}
	a, err := New(Options{System: f.env.System, Tenant: tenant, Inventory: NewInventory(f.env.Admin, names.SystemNamespace, f.pfx, logr.Discard()), Log: logr.Discard()})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := a.Init(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	return a
}

func bundle(uid, name string, class deliveryv1alpha1.BundleClass, gen int64, us ...*unstructured.Unstructured) Bundle {
	return Bundle{UID: types.UID(uid), Name: name, Class: class, Epoch: opsv1alpha1.EpochRef{Sequence: 1, ID: "e"}, Generation: gen,
		Digest: fmt.Sprintf("sha256:%064d", gen), Objects: us}
}

// withOwner 把对象的归属标签改成 owner（为空时去掉），与渲染器的写法一致。
func withOwner(owner string, us ...*unstructured.Unstructured) []*unstructured.Unstructured {
	for _, u := range us {
		l := u.GetLabels()
		if l == nil {
			l = map[string]string{}
		}
		delete(l, deliveryv1alpha1.LabelOwner)
		if owner != "" {
			l[deliveryv1alpha1.LabelOwner] = owner
		}
		u.SetLabels(l)
	}
	return us
}

// admitAll 是测试用的命名空间规则表：不挡任何命名空间。规则表本身（tenantsync）有自己的测试；这里测应用器。
func admitAll(context.Context, View) (map[string]string, error) { return nil, nil }

// sync 应用 req；租户类没有带 Admit 时用 admitAll。
func (f *fixture) sync(ctx context.Context, req Request) (Result, error) {
	if req.Bundle.Class == deliveryv1alpha1.BundleClassTenant && req.Admit == nil {
		req.Admit = admitAll
	}
	return f.a.Sync(ctx, req)
}

func (f *fixture) replay(uid types.UID, mode Mode) (Result, error) {
	req, err := f.a.ReplayRequest(uid, mode)
	if err != nil {
		return Result{}, err
	}
	return f.sync(f.t.Context(), req)
}

func (f *fixture) mustApply(b Bundle) Result {
	f.t.Helper()
	r, err := f.sync(f.t.Context(), Request{Bundle: b})
	if err != nil {
		f.t.Fatalf("apply %s: %v", b.Name, err)
	}
	return r
}

func (f *fixture) exists(u client.Object) bool {
	f.t.Helper()
	err := f.env.Admin.Get(f.t.Context(), client.ObjectKeyFromObject(u), u)
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return true
}

// perms 读集群里本测试的全部 ClusterRole、ClusterRoleBinding、RoleBinding（按名字前缀），算出每个组在每个探测
// 请求上是否被允许。
type probe struct{ ns, verb, resource string }

func (f *fixture) perms(prefix string, grps []string, probes []probe) map[string]bool {
	f.t.Helper()
	m := rbacModel{}
	for _, l := range []client.ObjectList{&rbacv1.ClusterRoleList{}, &rbacv1.ClusterRoleBindingList{}, &rbacv1.RoleBindingList{}} {
		if err := f.env.Admin.List(f.t.Context(), l); err != nil {
			f.t.Fatal(err)
		}
		items, err := metaItems(l)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, it := range items {
			if strings.HasPrefix(it.GetName(), prefix) {
				m[keyOf(it)] = it
			}
		}
	}
	out := map[string]bool{}
	for _, g := range grps {
		for _, p := range probes {
			out[g+" "+p.ns+" "+p.verb+" "+p.resource] = m.allows(f.t, g, p.ns, p.verb, p.resource)
		}
	}
	return out
}

func metaItems(l client.ObjectList) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	add := func(gvk string, o any) error {
		u, err := toUnstructuredAny(o)
		if err != nil {
			return err
		}
		gv, kind, _ := strings.Cut(gvk, "|")
		u.SetAPIVersion(gv)
		u.SetKind(kind)
		out = append(out, u)
		return nil
	}
	switch x := l.(type) {
	case *rbacv1.ClusterRoleList:
		for i := range x.Items {
			if err := add("rbac.authorization.k8s.io/v1|ClusterRole", &x.Items[i]); err != nil {
				return nil, err
			}
		}
	case *rbacv1.ClusterRoleBindingList:
		for i := range x.Items {
			if err := add("rbac.authorization.k8s.io/v1|ClusterRoleBinding", &x.Items[i]); err != nil {
				return nil, err
			}
		}
	case *rbacv1.RoleBindingList:
		for i := range x.Items {
			if err := add("rbac.authorization.k8s.io/v1|RoleBinding", &x.Items[i]); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func toUnstructuredAny(o any) (*unstructured.Unstructured, error) {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		return nil, err
	}
	return &unstructured.Unstructured{Object: m}, nil
}

// checkSubset 断言 mid 里允许的每个请求，old 与 next 都允许。
func checkSubset(t *testing.T, when string, mid, old, next map[string]bool) {
	t.Helper()
	for k, ok := range mid {
		if ok && (!old[k] || !next[k]) {
			t.Errorf("%s: %q is allowed, but old=%v new=%v", when, k, old[k], next[k])
		}
	}
}

// sar 用真实的授权器核对一个组的请求（RBAC 授权器经 informer 看到写入，要等一会）。
func (f *fixture) waitSAR(group string, p probe, want bool) {
	f.t.Helper()
	err := wait.PollUntilContextTimeout(f.t.Context(), 50*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		r, err := f.env.Kube.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{Spec: authorizationv1.SubjectAccessReviewSpec{
			User: "probe", Groups: []string{group},
			ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: p.ns, Verb: p.verb, Resource: p.resource},
		}}, metav1.CreateOptions{})
		if err != nil {
			return false, err
		}
		return r.Status.Allowed == want, nil
	})
	if err != nil {
		f.t.Fatalf("SubjectAccessReview %s %+v never became %v: %v", group, p, want, err)
	}
}

// TestEnvtestNarrowThenWidenWithinOneBundle：一个 BundleDeployment 里既删又加绑定、角色规则既收又放时，两步
// 之间集群里的权限不比新旧任一版宽；第二步之后与新版一致，真实授权器的结论相同。
func TestEnvtestNarrowThenWidenWithinOneBundle(t *testing.T) {
	f := newFixture(t)
	const role = "matr:t1:role"
	oldContent := withOwner("system.admin",
		crU(t, role, podsGet, secretsGet),
		rbU(t, "", "matr:t1:crb", role, "t1-g1", "t1-g2"),
		rbU(t, "", "matr:t1:gone", role, "t1-g4"),
	)
	newContent := withOwner("system.admin",
		crU(t, role, podsGet, servicesGet),
		rbU(t, "", "matr:t1:crb", role, "t1-g2", "t1-g3"),
		rbU(t, "", "matr:t1:added", role, "t1-g5"),
	)
	grps := []string{"t1-g1", "t1-g2", "t1-g3", "t1-g4", "t1-g5"}
	probes := []probe{{"default", "get", "pods"}, {"default", "get", "secrets"}, {"default", "get", "services"}, {"default", "list", "pods"}}

	if r := f.mustApply(bundle("t1-sys", "system.admin", deliveryv1alpha1.BundleClassSystem, 1, oldContent...)); !r.Applied {
		t.Fatalf("first apply: %+v", r)
	}
	old := f.perms("matr:t1:", grps, probes)
	if !old["t1-g1 default get secrets"] || !old["t1-g4 default get pods"] {
		t.Fatalf("old content not in effect: %v", old)
	}
	next := map[string]bool{}
	for _, g := range grps {
		for _, p := range probes {
			k := g + " " + p.ns + " " + p.verb + " " + p.resource
			next[k] = (g == "t1-g2" || g == "t1-g3" || g == "t1-g5") && p.verb == "get" && (p.resource == "pods" || p.resource == "services")
		}
	}
	steps := 0
	f.a.afterNarrow = func() {
		steps++
		mid := f.perms("matr:t1:", grps, probes)
		checkSubset(t, "between the steps", mid, old, next)
		if mid["t1-g2 default get pods"] != true {
			t.Errorf("the common grant must survive step 1: %v", mid)
		}
	}
	r := f.mustApply(bundle("t1-sys", "system.admin", deliveryv1alpha1.BundleClassSystem, 2, newContent...))
	if !r.Applied || steps != 1 {
		t.Fatalf("second apply: %+v (steps %d)", r, steps)
	}
	final := f.perms("matr:t1:", grps, probes)
	for k, want := range next {
		if final[k] != want {
			t.Errorf("after step 2 %q = %v, want %v", k, final[k], want)
		}
	}
	// 真实授权器给出同样的结论。
	f.waitSAR("t1-g1", probe{"default", "get", "pods"}, false)
	f.waitSAR("t1-g3", probe{"default", "get", "services"}, true)
	f.waitSAR("t1-g2", probe{"default", "get", "secrets"}, false)
	f.waitSAR("t1-g4", probe{"default", "get", "pods"}, false)
}

// TestEnvtestNarrowAcrossBundles：角色在 tenant.roles 放宽、绑定在企业空间分片收窄时，单个 BundleDeployment 的
// 两步挡不住跨 BundleDeployment 的中间状态；拉取模块先对一轮里的每个 BundleDeployment 做 ModeTightenOnly，再
// 逐个做完整应用，就得到全局的先收窄后新增。
func TestEnvtestNarrowAcrossBundles(t *testing.T) {
	f := newFixture(t)
	const owner = "tenant.ws.t2-ws-uid"
	dev := "matr:role:project:t2-dev"
	ns := nsU(t, "t2-a", map[string]string{labelPSAEnforce: "baseline"}, nil)
	roles := func(gen int64, rules ...rbacv1.PolicyRule) Bundle {
		return bundle("t2-roles", "tenant.roles", deliveryv1alpha1.BundleClassTenant, gen, withOwner("tenant.roles", crU(t, dev, rules...))...)
	}
	shard := func(gen int64, gs ...string) Bundle {
		return bundle("t2-shard", "tenant.ws.t2.0", deliveryv1alpha1.BundleClassTenant, gen,
			withOwner(owner, ns.DeepCopy(), rbU(t, "t2-a", "matr:project:t2-dev", dev, gs...))...)
	}
	for _, b := range []Bundle{roles(1, podsGet, secretsGet), shard(1, "t2-g1", "t2-g2")} {
		if r := f.mustApply(b); !r.Applied {
			t.Fatalf("apply %s: %+v", b.Name, r)
		}
	}
	grps := []string{"t2-g1", "t2-g2", "t2-g3"}
	probes := []probe{{"t2-a", "get", "pods"}, {"t2-a", "get", "secrets"}, {"t2-a", "get", "services"}}
	old := f.perms("matr:", grps, probes)
	next := map[string]bool{
		"t2-g2 t2-a get pods": true, "t2-g2 t2-a get services": true,
		"t2-g3 t2-a get pods": true, "t2-g3 t2-a get services": true,
	}
	round := []Bundle{roles(2, podsGet, servicesGet), shard(2, "t2-g2", "t2-g3")}
	for _, b := range round {
		if _, err := f.sync(t.Context(), Request{Bundle: b, Mode: ModeTightenOnly}); err != nil {
			t.Fatal(err)
		}
		// 收紧阶段只朝收窄走：任何时候都不比旧版宽。
		checkSubset(t, "after tightening "+b.Name, f.perms("matr:", grps, probes), old, old)
	}
	checkSubset(t, "after the tightening phase", f.perms("matr:", grps, probes), old, next)
	for _, b := range round {
		if r := f.mustApply(b); !r.Applied {
			t.Fatalf("apply %s: %+v", b.Name, r)
		}
		// 放宽阶段只朝新版走：任何时候都不比新版宽。
		checkSubset(t, "after widening "+b.Name, f.perms("matr:", grps, probes), next, next)
	}
	final := f.perms("matr:", grps, probes)
	for _, g := range grps {
		for _, p := range probes {
			k := g + " " + p.ns + " " + p.verb + " " + p.resource
			if final[k] != next[k] {
				t.Errorf("final %q = %v, want %v", k, final[k], next[k])
			}
		}
	}
}

// TestEnvtestGuardDenialDoesNotResurrect：护栏拒绝新的 RoleBinding 时第二步失败；第一步删掉的绑定在重试时不会
// 被重建，第二步只重试第二步。
func TestEnvtestGuardDenialDoesNotResurrect(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	const owner = "tenant.ws.t3-ws-uid"
	ns := nsU(t, "t3-a", nil, nil)
	role := "matr:role:project:t3-view"
	content := func(gen int64, rbs ...string) Bundle {
		us := []*unstructured.Unstructured{ns.DeepCopy()}
		for _, n := range rbs {
			us = append(us, rbU(t, "t3-a", n, role, "t3-g"))
		}
		return bundle("t3-shard", "tenant.ws.t3.0", deliveryv1alpha1.BundleClassTenant, gen, withOwner(owner, us...)...)
	}
	if r := f.mustApply(content(1, "matr:project:t3-old")); !r.Applied {
		t.Fatalf("%+v", r)
	}

	vap := &admissionv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "t3-deny-blocked"},
		Spec: admissionv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: ptr(admissionv1.Fail),
			MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{{RuleWithOperations: admissionv1.RuleWithOperations{
				Operations: []admissionv1.OperationType{admissionv1.Create, admissionv1.Update},
				Rule:       admissionv1.Rule{APIGroups: []string{rbacv1.GroupName}, APIVersions: []string{"*"}, Resources: []string{"rolebindings"}},
			}}}},
			MatchConditions: []admissionv1.MatchCondition{{Name: "tenant-applier",
				Expression: fmt.Sprintf("request.userInfo.username == '%s'", applytest.ServiceAccountUser(names.SystemNamespace, names.ServiceAccountApplierTenant))}},
			Validations: []admissionv1.Validation{{Expression: "object.metadata.name != 'matr:project:t3-blocked'", Reason: ptr(metav1.StatusReasonForbidden)}},
		},
	}
	binding := &admissionv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "t3-deny-blocked"},
		Spec:       admissionv1.ValidatingAdmissionPolicyBindingSpec{PolicyName: vap.Name, ValidationActions: []admissionv1.ValidationAction{admissionv1.Deny}},
	}
	for _, o := range []client.Object{vap, binding} {
		if err := f.env.Admin.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = f.env.Admin.Delete(context.Background(), binding)
		_ = f.env.Admin.Delete(context.Background(), vap)
	})
	// 等策略生效：以租户身份试建被拦的绑定（dry run）。
	err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		probe := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t3-a", Name: "matr:project:t3-blocked"},
			RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}}
		err := f.env.Tenant.Create(ctx, probe, client.DryRunAll)
		return err != nil && strings.Contains(err.Error(), vap.Name), nil
	})
	if err != nil {
		t.Fatal("policy never took effect")
	}

	oldRB := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t3-a", Name: "matr:project:t3-old"}}
	blocked := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t3-a", Name: "matr:project:t3-blocked"}}
	for attempt := range 2 {
		r := f.mustApply(content(2, "matr:project:t3-blocked"))
		if r.Applied || len(r.Failures) != 1 || !strings.Contains(r.Failures[0].Object, "t3-blocked") {
			t.Fatalf("attempt %d: want exactly the blocked binding to fail, got %+v", attempt, r)
		}
		if f.exists(oldRB.DeepCopy()) {
			t.Fatalf("attempt %d: the binding removed in step 1 came back", attempt)
		}
		if f.exists(blocked.DeepCopy()) {
			t.Fatalf("attempt %d: blocked binding exists", attempt)
		}
	}
	rec, _ := f.a.Inventory().Get("t3-shard")
	if rec.AppliedGeneration != 1 || rec.Generation != 2 {
		t.Fatalf("a failed apply must not move the applied generation: %+v", rec)
	}
	if err := f.env.Admin.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		r, err := f.sync(ctx, Request{Bundle: content(2, "matr:project:t3-blocked")})
		return err == nil && r.Applied, nil
	})
	if err != nil || !f.exists(blocked.DeepCopy()) || f.exists(oldRB.DeepCopy()) {
		t.Fatalf("after lifting the guard: err=%v", err)
	}
}

// TestEnvtestForceAndConflict：系统类强制接管别人写的字段；租户类不接管：别的来源的对象、命名空间里的用户抢先
// 建的同名对象一律报冲突、不改；本来源的对象上被平台之外的管理者改掉的字段是漂移，写回。装着完整档的
// system.guards（S11：修复之前，抢注的对象被强制写、护栏 1 拒绝，那次拒绝按失败算，挡住整个来源的第二步）。
func TestEnvtestForceAndConflict(t *testing.T) {
	f := newFixture(t)
	applytest.InstallGuards(t, f.env, applytest.SystemGuards(t))
	ctx := t.Context()
	intruder := func(manager string, u *unstructured.Unstructured) {
		t.Helper()
		u = u.DeepCopy()
		withOwner("", u)
		if err := f.env.Admin.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(manager), client.ForceOwnership); err != nil {
			t.Fatal(err)
		}
	}
	// 系统类。
	intruder(names.AgentFieldManager("system.other"), crU(t, "matr:t4:sys", secretsGet))
	r := f.mustApply(bundle("t4-sys", "system.about", deliveryv1alpha1.BundleClassSystem, 1, withOwner("system.about", crU(t, "matr:t4:sys", podsGet))...))
	if !r.Applied || len(r.Conflicts) != 0 {
		t.Fatalf("system apply: %+v", r)
	}
	var cr rbacv1.ClusterRole
	if err := f.env.Admin.Get(ctx, client.ObjectKey{Name: "matr:t4:sys"}, &cr); err != nil {
		t.Fatal(err)
	}
	if !RulesEqual(cr.Rules, []rbacv1.PolicyRule{podsGet}) || cr.Labels[deliveryv1alpha1.LabelOwner] != "system.about" {
		t.Fatalf("system content must take the object over: %+v", cr)
	}

	// 租户类。
	const owner = "tenant.ws.t4-ws-uid"
	ns := nsU(t, "t4-a", map[string]string{labelPSAEnforce: "baseline"}, nil)
	quota := func(pods string) *unstructured.Unstructured {
		return rqU(t, "t4-a", "matr-quota", corev1.ResourceList{"pods": resource.MustParse(pods)})
	}
	if r := f.mustApply(bundle("t4-shard", "tenant.ws.t4.0", deliveryv1alpha1.BundleClassTenant, 1, withOwner(owner, ns.DeepCopy(), quota("10"))...)); !r.Complete {
		t.Fatalf("%+v", r)
	}
	content := func(gen int64) Bundle {
		return bundle("t4-shard", "tenant.ws.t4.0", deliveryv1alpha1.BundleClassTenant, gen,
			withOwner(owner, ns.DeepCopy(), quota("10"), rbU(t, "t4-a", "matr:project:t4", "matr:role:project:x", "matr:t4:g"))...)
	}
	binding := func() rbacv1.RoleBinding {
		t.Helper()
		var rb rbacv1.RoleBinding
		if err := f.env.Admin.Get(ctx, client.ObjectKey{Namespace: "t4-a", Name: "matr:project:t4"}, &rb); err != nil {
			t.Fatal(err)
		}
		return rb
	}

	// 另一个来源（别的企业空间）的对象：报冲突，不强写。
	other := withOwner("tenant.ws.other-uid", rbU(t, "t4-a", "matr:project:t4", "matr:role:project:x", "matr:t4:intruder"))[0]
	if err := f.env.Tenant.Apply(ctx, client.ApplyConfigurationFromUnstructured(other), client.FieldOwner(names.AgentFieldManager("tenant.ws.other-uid"))); err != nil {
		t.Fatal(err)
	}
	r = f.mustApply(content(2))
	if !r.Applied || len(r.Failures) != 0 || len(r.Conflicts) != 1 || !strings.Contains(r.Conflicts[0].Object, "matr:project:t4") ||
		!strings.Contains(r.Conflicts[0].Message, "tenant.ws.other-uid") {
		t.Fatalf("tenant apply must report one conflict naming the other source: %+v", r)
	}
	if rb := binding(); len(rb.Subjects) != 1 || rb.Subjects[0].Name != "matr:t4:intruder" || rb.Labels[deliveryv1alpha1.LabelOwner] != "tenant.ws.other-uid" {
		t.Fatalf("tenant content must not force over another source: %+v", rb)
	}

	// 命名空间里的用户（平台之外的管理者）抢先建了同名的绑定，不带来源标记：不接管，报冲突；对象原样留着。
	// 修复之前这里强制写，护栏 1 拒绝、按失败算，整个来源的第二步从此不做。
	gone := rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t4-a", Name: "matr:project:t4"}}
	if err := f.env.Tenant.Delete(ctx, &gone); err != nil {
		t.Fatal(err)
	}
	intruder("kubectl-edit", rbU(t, "t4-a", "matr:project:t4", "matr:role:project:x", "matr:t4:squatter"))
	r = f.mustApply(content(3))
	if !r.Applied || len(r.Failures) != 0 || len(r.Conflicts) != 1 || !strings.Contains(r.Conflicts[0].Message, "kubectl-edit") {
		t.Fatalf("a squatted object must be one conflict, nothing else: %+v", r)
	}
	if rb := binding(); len(rb.Subjects) != 1 || rb.Subjects[0].Name != "matr:t4:squatter" || rb.Labels[deliveryv1alpha1.LabelOwner] != "" {
		t.Fatalf("the squatted binding was taken over: %+v", rb)
	}

	// 本来源的对象被平台之外的管理者改宽（kubectl edit 改了配额）：那是漂移，写回。
	widened := quota("100")
	withOwner("", widened)
	if err := f.env.Admin.Apply(ctx, client.ApplyConfigurationFromUnstructured(widened), client.FieldOwner("kubectl-edit"), client.ForceOwnership); err != nil {
		t.Fatal(err)
	}
	r = f.mustApply(content(4))
	if !r.Applied || len(r.Conflicts) != 1 {
		t.Fatalf("drift on an object of this source must be corrected (the squatted binding stays the only conflict): %+v", r)
	}
	var q corev1.ResourceQuota
	if err := f.env.Admin.Get(ctx, client.ObjectKey{Namespace: "t4-a", Name: "matr-quota"}, &q); err != nil {
		t.Fatal(err)
	}
	if got := q.Spec.Hard["pods"]; got.String() != "10" || q.Labels[deliveryv1alpha1.LabelOwner] != owner {
		t.Fatalf("quota not taken back: %v %v", q.Spec.Hard, q.Labels)
	}
}

// TestEnvtestReplay：漂移修正按清单里的内容重放；只收紧时补回 NetworkPolicy、去掉多出来的主体，但不重建被删的
// 绑定；完整重放再重建。
func TestEnvtestReplay(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	const owner = "tenant.ws.t5-ws-uid"
	content := withOwner(owner, nsU(t, "t5-a", nil, nil),
		rbU(t, "t5-a", "matr:project:t5-a", "matr:role:project:x", "t5-g"),
		rbU(t, "t5-a", "matr:project:t5-b", "matr:role:project:x", "t5-g"),
		npU(t, "t5-a", "matr-default", false))
	if r := f.mustApply(bundle("t5-shard", "tenant.ws.t5.0", deliveryv1alpha1.BundleClassTenant, 1, content...)); !r.Applied {
		t.Fatalf("%+v", r)
	}
	rbA := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t5-a", Name: "matr:project:t5-a"}}
	np := &unstructured.Unstructured{}
	np.SetAPIVersion("networking.k8s.io/v1")
	np.SetKind("NetworkPolicy")
	np.SetNamespace("t5-a")
	np.SetName("matr-default")
	for _, o := range []client.Object{rbA.DeepCopy(), np.DeepCopy()} {
		if err := f.env.Admin.Delete(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	var rbB rbacv1.RoleBinding
	if err := f.env.Admin.Get(ctx, client.ObjectKey{Namespace: "t5-a", Name: "matr:project:t5-b"}, &rbB); err != nil {
		t.Fatal(err)
	}
	rbB.Subjects = append(rbB.Subjects, rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "t5-widened"})
	if err := f.env.Admin.Update(ctx, &rbB); err != nil {
		t.Fatal(err)
	}

	if r, err := f.replay("t5-shard", ModeTightenOnly); err != nil || !r.Applied || r.Complete {
		t.Fatalf("tighten-only replay: %+v %v (step 1 done, not complete)", r, err)
	}
	if !f.exists(np.DeepCopy()) {
		t.Fatal("tighten-only replay must recreate the deleted network policy")
	}
	if f.exists(rbA.DeepCopy()) {
		t.Fatal("tighten-only replay must not recreate a deleted binding")
	}
	if err := f.env.Admin.Get(ctx, client.ObjectKeyFromObject(&rbB), &rbB); err != nil {
		t.Fatal(err)
	}
	if len(rbB.Subjects) != 1 {
		t.Fatalf("widened subjects not removed: %+v", rbB.Subjects)
	}
	if r, err := f.replay("t5-shard", ModeNormal); err != nil || !r.Applied {
		t.Fatalf("full replay: %+v %v", r, err)
	}
	if !f.exists(rbA.DeepCopy()) {
		t.Fatal("full replay must recreate the binding")
	}
}

// TestEnvtestRestartImpersonationGroupsAndDelete：清单跨重启保留；重启后的应用器能清理重启前应用出、之后从内容
// 里删掉的对象，组清单随之收窄；删除 BundleDeployment 清理全部对象并去掉记录。
func TestEnvtestRestartImpersonationGroupsAndDelete(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	shard := func(name string, gs ...string) *unstructured.Unstructured {
		return crU(t, names.GroupShard(names.SideMember, names.ChannelConsole, name),
			rule(ss("authentication.k8s.io"), ss("groups"), ss(verbImpersonateUserInfo), gs...))
	}
	b1 := bundle("t6-imp", deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.BundleClassSystem, 1,
		withOwner(deliveryv1alpha1.SystemImpersonation, shard("platform", "matr:authenticated"), shard("ws:t6", "matr:workspace:t6:admin"))...)
	if r := f.mustApply(b1); !r.Applied {
		t.Fatalf("%+v", r)
	}
	if g, ok := f.a.AppliedImpersonationGroups(names.ChannelConsole); !ok || !g.Has("matr:workspace:t6:admin") {
		t.Fatalf("groups after apply: %v", g.List())
	}

	f.a = f.restart()
	if g, ok := f.a.AppliedImpersonationGroups(names.ChannelConsole); !ok || !slices.Equal(g.List(), []string{"matr:authenticated", "matr:workspace:t6:admin"}) {
		t.Fatalf("groups after restart: %v (known %v)", g.List(), ok)
	}
	b2 := bundle("t6-imp", deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.BundleClassSystem, 2,
		withOwner(deliveryv1alpha1.SystemImpersonation, shard("platform", "matr:authenticated"))...)
	if r := f.mustApply(b2); !r.Applied {
		t.Fatalf("%+v", r)
	}
	gone := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: names.GroupShard(names.SideMember, names.ChannelConsole, "ws:t6")}}
	if f.exists(gone) {
		t.Fatal("the shard removed after the restart was not cleaned up")
	}
	if g, _ := f.a.AppliedImpersonationGroups(names.ChannelConsole); g.Has("matr:workspace:t6:admin") {
		t.Fatal("groups not narrowed")
	}

	// 一个不带本来源标记、清单里也没有的同类对象不会被清理波及。
	foreign := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr:t6:foreign"}}
	if err := f.env.Admin.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	r, err := f.a.Delete(ctx, bundle("t6-imp", deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.BundleClassSystem, 3))
	if err != nil || !r.Applied {
		t.Fatalf("delete: %+v %v", r, err)
	}
	platform := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: names.GroupShard(names.SideMember, names.ChannelConsole, "platform")}}
	if f.exists(platform) {
		t.Fatal("delete left an object behind")
	}
	if !f.exists(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr:t6:foreign"}}) {
		t.Fatal("an unrelated object was deleted")
	}
	if _, ok := f.a.Inventory().Get("t6-imp"); ok {
		t.Fatal("record not removed after cleanup")
	}
	var secrets corev1.SecretList
	if err := f.env.Admin.List(ctx, &secrets, client.InNamespace(names.SystemNamespace), client.MatchingLabels{LabelInventory: f.pfx}); err != nil {
		t.Fatal(err)
	}
	if len(secrets.Items) != 1 {
		t.Fatalf("only the inventory head should remain, got %d secrets", len(secrets.Items))
	}
}

// TestEnvtestRejectsSourceTakeover：一个企业空间的分片不能冒用另一个企业空间的来源，借合并删掉对方的对象。
func TestEnvtestRejectsSourceTakeover(t *testing.T) {
	f := newFixture(t)
	const owner = "tenant.ws.t7-ws-uid"
	if r := f.mustApply(bundle("t7-a", "tenant.ws.t7a.0", deliveryv1alpha1.BundleClassTenant, 1, withOwner(owner, nsU(t, "t7-a", nil, nil))...)); !r.Applied {
		t.Fatalf("%+v", r)
	}
	_, err := f.sync(t.Context(), Request{Bundle: bundle("t7-b", "tenant.ws.t7b.0", deliveryv1alpha1.BundleClassTenant, 1, withOwner(owner, nsU(t, "t7-b", nil, nil))...)})
	if err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("err = %v", err)
	}
	if !f.exists(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "t7-a"}}) {
		t.Fatal("the other workspace's namespace was touched")
	}
}

// TestEnvtestDeleteWithUnreadableRecord：删除时记录读不回来，不能报告清理完成：对象留着、记录留着、返回
// ErrRecordUnreadable，拉取模块因此不移除终结器（RFC 0002 §6.9“读不到不等于没有”）。
func TestEnvtestDeleteWithUnreadableRecord(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	crb := rbU(t, "", "matr:t9:admin", names.ClusterAdmin, "t9-admins")
	if r := f.mustApply(bundle("t9-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 1, withOwner("system.admin", crb)...)); !r.Applied {
		t.Fatalf("%+v", r)
	}
	// 篡改记录的分片，再重启：记录读回来是 Corrupt。
	part := f.a.Inventory().head.Records["t9-admin"].Parts[0]
	var s corev1.Secret
	if err := f.env.Admin.Get(ctx, client.ObjectKey{Namespace: names.SystemNamespace, Name: part}, &s); err != nil {
		t.Fatal(err)
	}
	s.Data[partDataKey][len(s.Data[partDataKey])-1] ^= 0xff
	if err := f.env.Admin.Update(ctx, &s); err != nil {
		t.Fatal(err)
	}
	f.a = f.restart()
	if rec, _ := f.a.Inventory().Get("t9-admin"); !rec.Corrupt {
		t.Fatalf("record not corrupt after tampering: %+v", rec)
	}

	r, err := f.a.Delete(ctx, bundle("t9-admin", "system.admin", deliveryv1alpha1.BundleClassSystem, 2))
	if !errors.Is(err, ErrRecordUnreadable) || r.Applied || r.Complete || len(r.Failures) != 1 {
		t.Fatalf("delete over an unreadable record: %+v %v", r, err)
	}
	if !f.exists(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "matr:t9:admin"}}) {
		t.Fatal("the cluster-admin binding disappeared without a record of it")
	}
	if rec, ok := f.a.Inventory().Get("t9-admin"); !ok || !rec.Corrupt {
		t.Fatalf("the unreadable record must stay until the cleanup is confirmed: %+v %v", rec, ok)
	}
	if _, err := f.a.ReplayRequest("t9-admin", ModeNormal); !errors.Is(err, ErrRecordUnreadable) {
		t.Fatalf("replay of an unreadable record: %v", err)
	}
}

// TestEnvtestRetryRemovesDroppedFields：新版内容去掉了一个字段，第一次应用写到一半失败；重试时仍要把它去掉。
// 清单在应用之前就先写成新版，不能拿它当“上次已写成的内容”跳过写入（Record.Pending）。
func TestEnvtestRetryRemovesDroppedFields(t *testing.T) {
	f := newFixture(t)
	faulty := applytest.NewFaulty(f.env.Tenant)
	f.tenant = faulty
	f.a = f.restart()
	const owner = "tenant.ws.t10-ws-uid"
	content := func(gen int64, labels map[string]string) Bundle {
		return bundle("t10-shard", "tenant.ws.t10.0", deliveryv1alpha1.BundleClassTenant, gen,
			withOwner(owner, nsU(t, "t10-a", labels, nil), rbU(t, "t10-a", "matr:project:t10", "matr:role:project:x", "t10-g"))...)
	}
	const env = "matrspace.com/environment"
	if r := f.mustApply(content(1, map[string]string{env: "dev"})); !r.Applied {
		t.Fatalf("%+v", r)
	}
	faulty.Inject(applytest.Fault{Op: "apply", Kind: "Namespace", Name: "t10-a"})
	if r := f.mustApply(content(2, nil)); r.Applied || len(r.Failures) != 1 || faulty.Left() != 0 {
		t.Fatalf("the injected failure must fail the attempt: %+v", r)
	}
	if rec, _ := f.a.Inventory().Get("t10-shard"); !slices.ContainsFunc(rec.Pending, func(r ObjectRef) bool { return r.Kind == "Namespace" }) {
		t.Fatalf("the namespace that was not written must stay pending: %+v", rec.Pending)
	}
	if r := f.mustApply(content(2, nil)); !r.Applied || !r.Complete {
		t.Fatalf("retry: %+v", r)
	}
	var n corev1.Namespace
	if err := f.env.Admin.Get(t.Context(), client.ObjectKey{Name: "t10-a"}, &n); err != nil {
		t.Fatal(err)
	}
	if _, ok := n.Labels[env]; ok {
		t.Fatalf("the label dropped from the content survived the retry: %v", n.Labels)
	}
	if rec, _ := f.a.Inventory().Get("t10-shard"); len(rec.Pending) != 0 || rec.AppliedGeneration != 2 {
		t.Fatalf("after a complete apply nothing is pending: %+v", rec)
	}
}

func ptr[T any](v T) *T { return &v }
