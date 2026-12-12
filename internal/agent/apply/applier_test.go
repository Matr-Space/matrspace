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
			FieldsType: "FieldsV1", FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:metadata":{"f:labels":{"f:on-status":{}}}}`)}},
		metav1.ManagedFieldsEntry{Manager: mgr, Operation: metav1.ManagedFieldsOperationApply, FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:metadata":[1]}`)}},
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
