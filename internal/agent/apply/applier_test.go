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
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// TestTenantContentNeedsNamespacePolicy：租户类没有命名空间规则表就不应用，任何入口都一样。
func TestTenantContentNeedsNamespacePolicy(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	inv := newInventory(t, c)
	a, err := New(Options{System: c, Tenant: c, Inventory: inv, Log: logr.Discard()})
	if err != nil {
		t.Fatal(err)
	}
	b := Bundle{UID: "u", Name: "tenant.roles", Class: deliveryv1alpha1.BundleClassTenant, Generation: 1,
		Objects: objs(crU(t, "matr:role:global:v", podsGet))}
	if _, err := a.Apply(t.Context(), b); !errors.Is(err, ErrNoNamespacePolicy) {
		t.Fatalf("Apply: err = %v", err)
	}
	if _, err := a.Delete(t.Context(), b); !errors.Is(err, ErrNoNamespacePolicy) {
		t.Fatalf("Delete: err = %v", err)
	}
	if err := inv.Put(t.Context(), Record{UID: "u", Name: "tenant.roles", Class: deliveryv1alpha1.BundleClassTenant, Source: "tenant.roles"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Replay(t.Context(), "u", ModeNormal); !errors.Is(err, ErrNoNamespacePolicy) {
		t.Fatalf("Replay: err = %v", err)
	}
	var l rbacv1.ClusterRoleList
	if err := c.List(t.Context(), &l); err != nil || len(l.Items) != 0 {
		t.Fatalf("nothing may be written: %v %v", l.Items, err)
	}
}

// TestMergePreviousSkipsPending：清单里待定的对象没有“上次的内容”，别的分片记着它也一样。
func TestMergePreviousSkipsPending(t *testing.T) {
	enc := func(us ...*unstructured.Unstructured) []byte {
		raw, err := encodeContent(us)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	a, b, c := rbU(t, "n", "a", "matr:role:x", "g"), rbU(t, "n", "b", "matr:role:x", "g"), rbU(t, "n", "c", "matr:role:x", "g")
	rec := Record{Name: "tenant.ws.w.0", Content: enc(a, b), Pending: []ObjectRef{RefOf(b)}}
	sib := Record{Name: "tenant.ws.w.1", Content: enc(a, c), Pending: []ObjectRef{RefOf(a)}}
	desired, previous, _, err := merge(objs(a.DeepCopy()), rec, []Record{sib})
	if err != nil {
		t.Fatal(err)
	}
	if got := refLines(refsOf(previous)); !slices.Equal(got, []string{"RoleBinding n/c"}) {
		t.Fatalf("previous = %v, want only the settled sibling object", got)
	}
	if got := refLines(refsOf(desired)); !slices.Equal(got, []string{"RoleBinding n/a", "RoleBinding n/c"}) {
		t.Fatalf("desired = %v", got)
	}
}

// TestPendingRefs：先写意图时，内容变了的、新增的、原来就待定的对象记为待定；上一版读不出来时全部待定。
func TestPendingRefs(t *testing.T) {
	a, b, c := rbU(t, "n", "a", "matr:role:x", "g"), rbU(t, "n", "b", "matr:role:x", "g"), rbU(t, "n", "c", "matr:role:x", "g")
	raw, err := encodeContent(objs(a, b, c))
	if err != nil {
		t.Fatal(err)
	}
	rec := Record{Content: raw, Pending: []ObjectRef{RefOf(c)}}
	changed := rbU(t, "n", "b", "matr:role:x", "g", "h")
	added := rbU(t, "n", "d", "matr:role:x", "g")
	if got := refLines(pendingRefs(rec, objs(a.DeepCopy(), changed, c.DeepCopy(), added))); !slices.Equal(got, []string{"RoleBinding n/b", "RoleBinding n/c", "RoleBinding n/d"}) {
		t.Fatalf("pending = %v", got)
	}
	if got := refLines(pendingRefs(Record{Content: []byte("not json")}, objs(a))); !slices.Equal(got, []string{"RoleBinding n/a"}) {
		t.Fatalf("unreadable content: pending = %v", got)
	}
}

// TestOwnedMetadataKeys：只认 manager 以 apply 写在主资源上的键；读不懂的条目跳过。
func TestOwnedMetadataKeys(t *testing.T) {
	const mgr = "matr-agent/tenant.ws.w"
	u := nsU(t, "n", nil, nil)
	managed(u, mgr, metav1.ManagedFieldsOperationApply, names.LabelNamespaceOwner, labelPSAEnforce)
	managed(u, mgr, metav1.ManagedFieldsOperationUpdate, "updated-by-our-name")
	managed(u, "kubectl", metav1.ManagedFieldsOperationApply, "theirs")
	entries := u.GetManagedFields()
	entries = append(entries,
		metav1.ManagedFieldsEntry{Manager: mgr, Operation: metav1.ManagedFieldsOperationApply, Subresource: "status",
			FieldsType: "FieldsV1", FieldsV1: metav1.NewFieldsV1(`{"f:metadata":{"f:labels":{"f:on-status":{}}}}`)},
		metav1.ManagedFieldsEntry{Manager: mgr, Operation: metav1.ManagedFieldsOperationApply, FieldsV1: metav1.NewFieldsV1(`{"f:metadata":[1]}`)},
		metav1.ManagedFieldsEntry{Manager: mgr, Operation: metav1.ManagedFieldsOperationApply},
	)
	u.SetManagedFields(entries)
	got := sortedKeys(ownedMetadataKeys(u.GetManagedFields(), mgr, "labels"))
	if !slices.Equal(got, []string{names.LabelNamespaceOwner, labelPSAEnforce}) {
		t.Fatalf("owned = %v", got)
	}
	if !OwnsLabel(u, mgr, names.LabelNamespaceOwner) || OwnsLabel(u, mgr, "theirs") || OwnsLabel(u, "other", names.LabelNamespaceOwner) {
		t.Fatal("OwnsLabel disagrees with the managed fields")
	}
}

func TestConflictFields(t *testing.T) {
	err := apierrors.NewApplyConflict([]metav1.StatusCause{
		{Type: metav1.CauseTypeFieldManagerConflict, Message: `conflict with "kubectl"`, Field: claimField},
		{Type: metav1.CauseTypeFieldValueInvalid, Field: ".x"},
	}, "Apply failed")
	if got := conflictFields(fmt.Errorf("wrapped: %w", err)); !slices.Equal(got, []string{claimField}) {
		t.Fatalf("fields = %v", got)
	}
	if conflictFields(errors.New("plain")) != nil {
		t.Fatal("a plain error has no conflict fields")
	}
}

func TestConflictManagers(t *testing.T) {
	conflict := func(msgs ...string) error {
		var causes []metav1.StatusCause
		for _, m := range msgs {
			causes = append(causes, metav1.StatusCause{Type: metav1.CauseTypeFieldManagerConflict, Message: m, Field: ".subjects"})
		}
		causes = append(causes, metav1.StatusCause{Type: metav1.CauseTypeFieldValueInvalid, Message: "unrelated"})
		e := apierrors.NewApplyConflict(causes, "Apply failed")
		return fmt.Errorf("wrapped: %w", e)
	}
	cases := []struct {
		err      error
		want     []string
		platform bool
	}{
		{conflict(`conflict with "kubectl-edit" using rbac.authorization.k8s.io/v1`), []string{"kubectl-edit"}, false},
		{conflict(`conflict with "matr-agent/tenant.ws.a"`, `conflict with "kubectl-edit" using v1`), []string{"matr-agent/tenant.ws.a", "kubectl-edit"}, true},
		{conflict(`conflict with "x"`, `conflict with "x" using v1`), []string{"x"}, false},
		{conflict(`something else`), []string{""}, true},
		{apierrors.NewConflict(schema.GroupResource{Resource: "rolebindings"}, "x", errors.New("rv")), nil, false},
		{errors.New("plain"), nil, false},
	}
	for i, c := range cases {
		got := conflictManagers(c.err)
		if !slices.Equal(got, c.want) {
			t.Errorf("case %d: managers = %q, want %q", i, got, c.want)
		}
		if p := slices.ContainsFunc(got, platformManager); p != c.platform {
			t.Errorf("case %d: platform = %v, want %v", i, p, c.platform)
		}
	}
}

// TestForeignObjects：租户类内容点名、集群里已有却不带本来源标记的对象（没有标记、别的来源的标记）是冲突，
// 不进计划（S11）；命名空间归规则表管，不在此列；带本来源标记的对象照常。
func TestForeignObjects(t *testing.T) {
	const owner = testOwner
	squat := rbU(t, "a", "squat", "matr:role:project:x", "g")
	withOwner("", squat)
	squat.SetManagedFields([]metav1.ManagedFieldsEntry{{Manager: "kubectl-create"}, {Manager: "kubectl-edit"}, {Manager: "kubectl-create"}})
	other := rbU(t, "a", "other", "matr:role:project:x", "g")
	withOwner("tenant.ws.someone-else", other)
	mine := rbU(t, "a", "mine", "matr:role:project:x", "g")
	ns := nsU(t, "a", nil, nil)
	withOwner("", ns)
	live := map[objKey]*unstructured.Unstructured{}
	for _, u := range []*unstructured.Unstructured{squat, other, mine, ns} {
		live[keyOf(u)] = u
	}
	desired := []*unstructured.Unstructured{
		rbU(t, "a", "squat", "matr:role:project:x", "g"), rbU(t, "a", "other", "matr:role:project:x", "g"),
		rbU(t, "a", "mine", "matr:role:project:x", "g"), rbU(t, "a", "new", "matr:role:project:x", "g"), nsU(t, "a", nil, nil),
	}
	got := foreignObjects(owner, desired, live)
	if len(got) != 2 {
		t.Fatalf("want the squatted and the other source's binding, got %+v", got)
	}
	if m := got[keyOf(squat)].Message; !strings.Contains(m, "without delivery.matrspace.com/owner="+owner) || !strings.Contains(m, "kubectl-create, kubectl-edit") {
		t.Fatalf("squat message: %q", m)
	}
	if m := got[keyOf(other)].Message; !strings.Contains(m, "tenant.ws.someone-else") {
		t.Fatalf("other source message: %q", m)
	}
}

// TestRefused：只有 apiserver 对这个对象的确定拒绝（403、422）算对象级、只影响所在命名空间（S11）；暂时性错误
// 与冲突不算。
func TestRefused(t *testing.T) {
	gr := schema.GroupResource{Group: "rbac.authorization.k8s.io", Resource: "rolebindings"}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{apierrors.NewForbidden(gr, "x", errors.New("denied by a policy")), true},
		{apierrors.NewInvalid(schema.GroupKind{Group: gr.Group, Kind: "RoleBinding"}, "x", nil), true},
		{fmt.Errorf("wrapped: %w", apierrors.NewForbidden(gr, "x", errors.New("rbac"))), true},
		{apierrors.NewServiceUnavailable("flap"), false},
		{apierrors.NewTimeoutError("slow", 1), false},
		{apierrors.NewConflict(gr, "x", errors.New("modified")), false},
		{errors.New("connection refused"), false},
	} {
		if got := refused(c.err); got != c.want {
			t.Errorf("refused(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

// TestHeldSubjectsAreNotWidenedElsewhere（RFC 0002 §6.8 的修订）：第一步在命名空间 A 里因只影响 A 的失败没有
// 收回访问的主体，第二步不在别的命名空间里给它们新增或放宽访问；与它们无关的放宽照做。
func TestHeldSubjectsAreNotWidenedElsewhere(t *testing.T) {
	roleU := func(ns, name string, verbs ...string) *unstructured.Unstructured {
		return toU(t, &rbacv1.Role{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role"}, ObjectMeta: om(ns, name),
			Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: verbs}}})
	}
	localRB := func(ns, name, role string, gs ...string) *unstructured.Unstructured {
		u := rbU(t, ns, name, "unused", gs...)
		if err := unstructured.SetNestedField(u.Object, "Role", "roleRef", "kind"); err != nil {
			t.Fatal(err)
		}
		if err := unstructured.SetNestedField(u.Object, role, "roleRef", "name"); err != nil {
			t.Fatal(err)
		}
		return u
	}
	moveA := rbU(t, "a", "matr:project:move", "matr:role:x", "g1")
	narrowA := rbU(t, "a", "matr:project:narrow", "matr:role:x", "g2", "g3")
	roleA := roleU("a", "matr:role:a", "get", "list")
	roleBindingA := localRB("a", "matr:project:role-a", "matr:role:a", "g7")
	keepB := rbU(t, "b", "matr:project:keep", "matr:role:x", "g2")
	refB := rbU(t, "b", "matr:project:ref", "matr:role:x", "g2")
	roleB := roleU("b", "matr:role:b", "get")
	roleBindingB := localRB("b", "matr:project:role-b", "matr:role:b", "g1")
	roleC := roleU("b", "matr:role:c", "get")
	roleBindingC := localRB("b", "matr:project:role-c", "matr:role:c", "g5")
	cr := crU(t, "matr:cluster:y", rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}})
	crb := rbU(t, "", "matr:cluster:y", "matr:cluster:y", "g7")
	live := map[objKey]*unstructured.Unstructured{}
	for _, u := range []*unstructured.Unstructured{moveA, narrowA, roleA, roleBindingA, keepB, refB, roleB, roleBindingB, roleC, roleBindingC, cr, crb} {
		live[keyOf(u)] = u
	}

	st := newRunState(live, true)
	st.narrowing = true
	// 第一步在 A 里没做成：删 move（g1）、narrow 去掉 g2（留 g3）、收窄 Role a（绑给 g7）。
	st.hold(Op{Action: ActionDelete, Ref: RefOf(moveA), Live: moveA})
	st.hold(Op{Action: ActionApply, Ref: RefOf(narrowA), Object: rbU(t, "a", "matr:project:narrow", "matr:role:x", "g3"), Live: narrowA})
	st.hold(Op{Action: ActionApply, Ref: RefOf(roleA), Object: roleU("a", "matr:role:a", "get"), Live: roleA})
	if who, _ := st.widensHeld(Op{Action: ActionApply, Ref: RefOf(moveA), Object: moveA}); who != "" {
		t.Fatal("step 1 is never held back")
	}
	st.narrowing = false

	apply := func(u *unstructured.Unstructured) Op {
		return Op{Action: ActionApply, Ref: RefOf(u), Object: u, Live: live[keyOf(u)]}
	}
	withRoleRef := rbU(t, "b", "matr:project:ref", "matr:role:z", "g2")
	for name, tc := range map[string]struct {
		op        Op
		who, from string
	}{
		"binding moved into b":                  {op: apply(rbU(t, "b", "matr:project:move", "matr:role:x", "g1")), who: "Group g1", from: "a"},
		"subject added to an existing binding":  {op: apply(rbU(t, "b", "matr:project:keep", "matr:role:x", "g2", "g7")), who: "Group g7", from: "a"},
		"roleRef changed for a held subject":    {op: apply(withRoleRef), who: "Group g2", from: "a"},
		"role bound to a held subject widened":  {op: apply(roleU("b", "matr:role:b", "get", "list")), who: "Group g1", from: "a"},
		"cluster role bound to a held subject":  {op: apply(crU(t, "matr:cluster:y", rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}})), who: "Group g7", from: "a"},
		"cluster binding adding a held subject": {op: apply(rbU(t, "", "matr:cluster:new", "matr:cluster:y", "g2")), who: "Group g2", from: "a"},
		"held subject already bound there":      {op: apply(rbU(t, "b", "matr:project:keep", "matr:role:x", "g2", "g5"))},
		"subject the narrowing kept":            {op: apply(rbU(t, "b", "matr:project:new", "matr:role:x", "g3"))},
		"unrelated subject":                     {op: apply(rbU(t, "b", "matr:project:new", "matr:role:x", "g5"))},
		"role bound to unrelated subjects":      {op: apply(roleU("b", "matr:role:c", "get", "list"))},
		"delete":                                {op: Op{Action: ActionDelete, Ref: RefOf(keepB), Live: keepB}},
	} {
		t.Run(name, func(t *testing.T) {
			who, from := st.widensHeld(tc.op)
			if who != tc.who || from != tc.from {
				t.Fatalf("widensHeld = (%q, %q), want (%q, %q)", who, from, tc.who, tc.from)
			}
		})
	}

	// 没有收窄失败时什么都不挡；系统类没有只影响所在命名空间的失败，不会走到 hold。
	clean := newRunState(live, true)
	if who, _ := clean.widensHeld(apply(rbU(t, "b", "matr:project:move", "matr:role:x", "g1"))); who != "" {
		t.Fatalf("nothing failed in step 1, yet %s was held back", who)
	}
}
