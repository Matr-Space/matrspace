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
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply/applytest"
	"matrspace.com/matrspace/internal/rbac/names"
)

func (f *fixture) roleBinding(ns, name string) (rbacv1.RoleBinding, bool) {
	f.t.Helper()
	var rb rbacv1.RoleBinding
	ok := f.exists(&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}})
	if ok {
		if err := f.env.Admin.Get(f.t.Context(), client.ObjectKey{Namespace: ns, Name: name}, &rb); err != nil {
			f.t.Fatal(err)
		}
	}
	return rb, ok
}

func subjectNames(rb rbacv1.RoleBinding) []string {
	var out []string
	for _, s := range rb.Subjects {
		out = append(out, s.Name)
	}
	slices.Sort(out)
	return out
}

// TestEnvtestSquattedBindingIsALocalConflict（S11）：项目管理员（命名空间里有 rolebindings 的增删改）抢先建了平台
// 以后要用的绑定名，roleRef 相同、主体是自己选的人、不带来源标记（护栏 4 只保护带标记的对象）。修复之前，计划
// 在第一步对它求主体交集，强制写被护栏 1 拒绝，按失败算：整个企业空间在这个集群上的第二步从此不做，新环境
// 一直建不出来。修复之后它是一条冲突，不碰；同一分片里的新命名空间与新绑定照常写。
func TestEnvtestSquattedBindingIsALocalConflict(t *testing.T) {
	f := newFixture(t)
	applytest.InstallGuards(t, f.env, applytest.SystemGuards(t))
	ctx := t.Context()
	const owner = "tenant.ws.t15-ws-uid"
	psa := map[string]string{labelPSAEnforce: "baseline"}
	nsA, nsB := nsU(t, "t15-a", psa, nil), nsU(t, "t15-b", psa, nil)
	xA := rbU(t, "t15-a", "matr:project:x", "matr:role:project:x", "matr:project:t15:p1:x")
	if r := f.mustApply(bundle("t15-shard", "tenant.ws.t15.0", deliveryv1alpha1.BundleClassTenant, 1, withOwner(owner, nsA.DeepCopy(), xA.DeepCopy())...)); !r.Complete {
		t.Fatalf("gen 1: %+v", r)
	}

	// 项目管理员的权限（成员集群管理员替平台建，代替平台下发的项目管理员角色）。
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Namespace: "t15-a", Name: "project-admin"}, Rules: []rbacv1.PolicyRule{
		{APIGroups: []string{rbacv1.GroupName}, Resources: []string{"rolebindings"}, Verbs: []string{"get", "list", "create", "update", "patch", "delete"}},
		podsGet,
	}}
	grant := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t15-a", Name: "project-admin"},
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "padmin"}}}
	for _, o := range []client.Object{role, grant} {
		if err := f.env.Admin.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	padmin := f.env.User(t, "padmin", "system:authenticated")
	squat := func() *rbacv1.RoleBinding {
		return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "t15-a", Name: "matr:project:t3-view"},
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "matr:role:project:t3-view"},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "buddy"}}}
	}
	var last error
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		last = padmin.Create(ctx, squat())
		return last == nil, nil
	}); err != nil {
		t.Fatalf("the project admin could not create the binding: %v", last)
	}

	// 下一版：t15-a 里加上这个名字的绑定，另加一个新环境 t15-b。
	gen2 := bundle("t15-shard", "tenant.ws.t15.0", deliveryv1alpha1.BundleClassTenant, 2, withOwner(owner, nsA.DeepCopy(), nsB.DeepCopy(), xA.DeepCopy(),
		rbU(t, "t15-a", "matr:project:t3-view", "matr:role:project:t3-view", "matr:project:t15:p1:t3-view"),
		rbU(t, "t15-b", "matr:project:x", "matr:role:project:x", "matr:project:t15:p2:x"))...)
	for attempt := range 2 {
		r := f.mustApply(gen2)
		if !r.Applied || !r.Complete || len(r.Failures) != 0 || len(r.Conflicts) != 1 ||
			r.Conflicts[0].Object != "rbac.authorization.k8s.io/RoleBinding t15-a/matr:project:t3-view" {
			t.Fatalf("attempt %d: want exactly the squatted binding as a conflict, got %+v", attempt, r)
		}
	}
	if !f.exists(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "t15-b"}}) {
		t.Fatal("the new environment namespace was not created")
	}
	if _, ok := f.roleBinding("t15-b", "matr:project:x"); !ok {
		t.Fatal("the binding in the new namespace was not created")
	}
	rb, _ := f.roleBinding("t15-a", "matr:project:t3-view")
	if !slices.Equal(subjectNames(rb), []string{"buddy"}) || rb.Labels[deliveryv1alpha1.LabelOwner] != "" {
		t.Fatalf("the squatted binding was touched: %+v", rb)
	}
	if rec, _ := f.a.Inventory().Get("t15-shard"); !slices.ContainsFunc(rec.Pending, func(r ObjectRef) bool { return r.Name == "matr:project:t3-view" }) {
		t.Fatalf("the conflicting binding must stay pending: %+v", rec.Pending)
	}
}

// TestEnvtestRefusalStaysInItsNamespace（S11）：一个命名空间里第一步的收窄被准入策略拒绝，只有这个命名空间的
// 第二步不做；别的命名空间照常放宽、新建，只有给收窄没去掉的主体（g1）新增访问的绑定不做（RFC 0002 §6.8 的
// 修订，见 Applier.run）。拒绝撤掉之后重试做完。
func TestEnvtestRefusalStaysInItsNamespace(t *testing.T) {
	f := newFixture(t)
	applytest.InstallGuards(t, f.env, applytest.SystemGuards(t))
	ctx := t.Context()
	const owner = "tenant.ws.t16-ws-uid"
	psa := map[string]string{labelPSAEnforce: "baseline"}
	nsA, nsC := nsU(t, "t16-a", psa, nil), nsU(t, "t16-c", psa, nil)
	role := "matr:role:project:x"
	if r := f.mustApply(bundle("t16-shard", "tenant.ws.t16.0", deliveryv1alpha1.BundleClassTenant, 1, withOwner(owner, nsA.DeepCopy(),
		rbU(t, "t16-a", "matr:project:narrow", role, "matr:t16:g1", "matr:t16:g2"),
		rbU(t, "t16-a", "matr:project:wide", role, "matr:t16:g1"))...)); !r.Complete {
		t.Fatalf("gen 1: %+v", r)
	}

	vap := &admissionv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "t16-deny-narrow"},
		Spec: admissionv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: ptr(admissionv1.Fail),
			MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{{RuleWithOperations: admissionv1.RuleWithOperations{
				Operations: []admissionv1.OperationType{admissionv1.Update},
				Rule:       admissionv1.Rule{APIGroups: []string{rbacv1.GroupName}, APIVersions: []string{"*"}, Resources: []string{"rolebindings"}},
			}}}},
			MatchConditions: []admissionv1.MatchCondition{{Name: "tenant-applier",
				Expression: fmt.Sprintf("request.userInfo.username == '%s'", applytest.ServiceAccountUser(names.SystemNamespace, names.ServiceAccountApplierTenant))}},
			Validations: []admissionv1.Validation{{Expression: "object.metadata.name != 'matr:project:narrow'", Reason: ptr(metav1.StatusReasonForbidden)}},
		},
	}
	binding := &admissionv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{Name: vap.Name},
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
	probe := func(ctx context.Context) error {
		rb, _ := f.roleBinding("t16-a", "matr:project:narrow")
		return f.env.Tenant.Update(ctx, &rb, client.DryRunAll)
	}
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		err := probe(ctx)
		return err != nil && strings.Contains(err.Error(), vap.Name), nil
	}); err != nil {
		t.Fatal("policy never took effect")
	}

	gen2 := bundle("t16-shard", "tenant.ws.t16.0", deliveryv1alpha1.BundleClassTenant, 2, withOwner(owner, nsA.DeepCopy(), nsC.DeepCopy(),
		rbU(t, "t16-a", "matr:project:narrow", role, "matr:t16:g2", "matr:t16:g3"),
		rbU(t, "t16-a", "matr:project:wide", role, "matr:t16:g1", "matr:t16:g4"),
		rbU(t, "t16-c", "matr:project:x", role, "matr:t16:g5"),
		rbU(t, "t16-c", "matr:project:x-g1", role, "matr:t16:g1"))...)
	r := f.mustApply(gen2)
	failed := map[string]string{}
	for _, x := range r.Failures {
		failed[x.Object] = x.Message
	}
	if r.Applied || r.Complete || len(r.Conflicts) != 0 || len(failed) != 3 ||
		!strings.Contains(failed["rbac.authorization.k8s.io/RoleBinding t16-a/matr:project:narrow"], vap.Name) ||
		!strings.Contains(failed["rbac.authorization.k8s.io/RoleBinding t16-a/matr:project:wide"], "step 1 did not finish") ||
		!strings.Contains(failed["rbac.authorization.k8s.io/RoleBinding t16-c/matr:project:x-g1"], "held back") {
		t.Fatalf("want the refused narrowing and the withheld widening in t16-a, and the held-back grant to g1 in t16-c as the only failures, got %+v", r)
	}
	if rb, _ := f.roleBinding("t16-a", "matr:project:wide"); !slices.Equal(subjectNames(rb), []string{"matr:t16:g1"}) {
		t.Fatalf("t16-a was widened although its narrowing failed: %v", subjectNames(rb))
	}
	if _, ok := f.roleBinding("t16-c", "matr:project:x"); !ok {
		t.Fatal("the refusal in t16-a held back the unrelated namespace t16-c")
	}
	if _, ok := f.roleBinding("t16-c", "matr:project:x-g1"); ok {
		t.Fatal("g1 got new access in t16-c while the narrowing that takes it out of matr:project:narrow in t16-a failed")
	}
	if rec, _ := f.a.Inventory().Get("t16-shard"); rec.AppliedGeneration != 1 {
		t.Fatalf("an unfinished apply must not move the applied generation: %+v", rec)
	}

	if err := f.env.Admin.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		return probe(ctx) == nil, nil
	}); err != nil {
		t.Fatal("policy never went away")
	}
	if r := f.mustApply(gen2); !r.Complete {
		t.Fatalf("after lifting the policy: %+v", r)
	}
	if rb, _ := f.roleBinding("t16-a", "matr:project:narrow"); !slices.Equal(subjectNames(rb), []string{"matr:t16:g2", "matr:t16:g3"}) {
		t.Fatalf("narrow: %v", subjectNames(rb))
	}
	if rb, _ := f.roleBinding("t16-a", "matr:project:wide"); !slices.Equal(subjectNames(rb), []string{"matr:t16:g1", "matr:t16:g4"}) {
		t.Fatalf("wide: %v", subjectNames(rb))
	}
	if _, ok := f.roleBinding("t16-c", "matr:project:x-g1"); !ok {
		t.Fatal("the held-back grant in t16-c was not applied on retry")
	}
}

// TestEnvtestRefusedRevocationDoesNotMove（RFC 0002 §6.8 的修订）：内容把组 g1 的绑定从 t17-a 挪到 t17-b，t17-a
// 里的删除被准入策略拒绝。只影响 t17-a 的失败不挡别的命名空间，但 t17-b 里给 g1 新建的绑定同样不做：否则 g1
// 两边都有，比新旧两版都宽。t17-b 里与 g1 无关的放宽照做；t17-a 的绑定仍记在清单里，拒绝撤掉之后的重试先删
// 它、再在 t17-b 里建新的。
func TestEnvtestRefusedRevocationDoesNotMove(t *testing.T) {
	f := newFixture(t)
	applytest.InstallGuards(t, f.env, applytest.SystemGuards(t))
	ctx := t.Context()
	const owner = "tenant.ws.t17-ws-uid"
	psa := map[string]string{labelPSAEnforce: "baseline"}
	nsA, nsB := nsU(t, "t17-a", psa, nil), nsU(t, "t17-b", psa, nil)
	role := "matr:role:project:x"
	if r := f.mustApply(bundle("t17-shard", "tenant.ws.t17.0", deliveryv1alpha1.BundleClassTenant, 1, withOwner(owner, nsA.DeepCopy(), nsB.DeepCopy(),
		rbU(t, "t17-a", "matr:project:move", role, "matr:t17:g1"),
		rbU(t, "t17-b", "matr:project:keep", role, "matr:t17:g2"))...)); !r.Complete {
		t.Fatalf("gen 1: %+v", r)
	}

	vap := &admissionv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "t17-deny-move"},
		Spec: admissionv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: ptr(admissionv1.Fail),
			MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{{RuleWithOperations: admissionv1.RuleWithOperations{
				Operations: []admissionv1.OperationType{admissionv1.Delete},
				Rule:       admissionv1.Rule{APIGroups: []string{rbacv1.GroupName}, APIVersions: []string{"*"}, Resources: []string{"rolebindings"}},
			}}}},
			MatchConditions: []admissionv1.MatchCondition{{Name: "tenant-applier",
				Expression: fmt.Sprintf("request.userInfo.username == '%s'", applytest.ServiceAccountUser(names.SystemNamespace, names.ServiceAccountApplierTenant))}},
			Validations: []admissionv1.Validation{{Expression: "oldObject.metadata.name != 'matr:project:move'", Reason: ptr(metav1.StatusReasonForbidden)}},
		},
	}
	binding := &admissionv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{Name: vap.Name},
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
	probe := func(ctx context.Context) error {
		rb, _ := f.roleBinding("t17-a", "matr:project:move")
		return f.env.Tenant.Delete(ctx, &rb, client.DryRunAll)
	}
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		err := probe(ctx)
		return err != nil && strings.Contains(err.Error(), vap.Name), nil
	}); err != nil {
		t.Fatal("policy never took effect")
	}

	gen2 := bundle("t17-shard", "tenant.ws.t17.0", deliveryv1alpha1.BundleClassTenant, 2, withOwner(owner, nsA.DeepCopy(), nsB.DeepCopy(),
		rbU(t, "t17-b", "matr:project:move", role, "matr:t17:g1"),
		rbU(t, "t17-b", "matr:project:keep", role, "matr:t17:g2", "matr:t17:g5"))...)
	r := f.mustApply(gen2)
	failed := map[string]string{}
	for _, x := range r.Failures {
		failed[x.Object] = x.Message
	}
	if r.Applied || r.Complete || len(r.Conflicts) != 0 || len(failed) != 2 ||
		!strings.Contains(failed["rbac.authorization.k8s.io/RoleBinding t17-a/matr:project:move"], vap.Name) ||
		!strings.Contains(failed["rbac.authorization.k8s.io/RoleBinding t17-b/matr:project:move"], "held back") {
		t.Fatalf("want the refused revocation in t17-a and the held-back move into t17-b as the only failures, got %+v", r)
	}
	if _, ok := f.roleBinding("t17-a", "matr:project:move"); !ok {
		t.Fatal("the refused delete went through")
	}
	if _, ok := f.roleBinding("t17-b", "matr:project:move"); ok {
		t.Fatal("g1 got t17-b while it still has t17-a: wider than both versions")
	}
	if rb, _ := f.roleBinding("t17-b", "matr:project:keep"); !slices.Equal(subjectNames(rb), []string{"matr:t17:g2", "matr:t17:g5"}) {
		t.Fatalf("the unrelated widening in t17-b was held back: %v", subjectNames(rb))
	}
	rec, _ := f.a.Inventory().Get("t17-shard")
	if !slices.ContainsFunc(rec.Objects, func(o ObjectRef) bool { return o.Namespace == "t17-a" && o.Name == "matr:project:move" }) {
		t.Fatalf("the binding that could not be revoked must stay recorded for the retry: %+v", rec.Objects)
	}
	if rec.AppliedGeneration != 1 {
		t.Fatalf("an unfinished apply must not move the applied generation: %+v", rec)
	}

	if err := f.env.Admin.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		return probe(ctx) == nil, nil
	}); err != nil {
		t.Fatal("policy never went away")
	}
	if r := f.mustApply(gen2); !r.Complete {
		t.Fatalf("after lifting the policy: %+v", r)
	}
	if _, ok := f.roleBinding("t17-a", "matr:project:move"); ok {
		t.Fatal("the revocation in t17-a was not applied on retry")
	}
	if rb, ok := f.roleBinding("t17-b", "matr:project:move"); !ok || !slices.Equal(subjectNames(rb), []string{"matr:t17:g1"}) {
		t.Fatalf("the move into t17-b was not applied on retry: %v %v", ok, subjectNames(rb))
	}
}
