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
	"fmt"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply"
	"matrspace.com/matrspace/internal/rbac/names"
)

var testSource = apply.Source{Owner: "tenant.ws.ws-uid", Class: deliveryv1alpha1.BundleClassTenant}

func contentNS(claim, projectUID string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace"}}
	u.SetName("n")
	u.SetLabels(map[string]string{names.LabelNamespaceOwner: claim})
	if projectUID != "" {
		u.SetAnnotations(map[string]string{tenantv1alpha1.AnnotationProjectUID: projectUID})
	}
	return u
}

func liveNS(owner string, labels, annotations map[string]string) *metav1.ObjectMeta {
	l := map[string]string{"team": "x"}
	for k, v := range labels {
		l[k] = v
	}
	if owner != "" {
		l[names.LabelNamespaceOwner] = owner
	}
	return &metav1.ObjectMeta{Name: "n", Labels: l, Annotations: annotations}
}

// written 把 m 标成由 manager 以 apply（op 为空时）或 update 写了 labels 里的键，与 apiserver 的 managedFields 写法一致。
func written(m *metav1.ObjectMeta, manager string, op metav1.ManagedFieldsOperationType, keys ...string) *metav1.ObjectMeta {
	if op == "" {
		op = metav1.ManagedFieldsOperationApply
	}
	fields := `{"f:metadata":{"f:labels":{".":{}`
	for _, k := range keys {
		fields += fmt.Sprintf(`,"f:%s":{}`, k)
	}
	fields += `}}}`
	m.ManagedFields = append(m.ManagedFields, metav1.ManagedFieldsEntry{Manager: manager, Operation: op, APIVersion: "v1",
		FieldsType: "FieldsV1", FieldsV1: metav1.NewFieldsV1(fields)})
	return m
}

// ours 是本来源应用过的命名空间：带本来源标记，归属标签由本来源的字段管理者写。
func ours(owner string, labels map[string]string) *metav1.ObjectMeta {
	l := map[string]string{deliveryv1alpha1.LabelOwner: testSource.Owner}
	for k, v := range labels {
		l[k] = v
	}
	return written(liveNS(owner, l, nil), testSource.FieldManager(), "", names.LabelNamespaceOwner, deliveryv1alpha1.LabelOwner)
}

// TestDecide 是 RFC 0002 §6.5 命名空间规则表的逐行测试。
func TestDecide(t *testing.T) {
	alpha1 := map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true"}
	pUID := map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-1"}
	otherUID := map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-2"}
	disabled := map[string]string{names.LabelNamespaceState: names.NamespaceStateDisabled}
	cases := []struct {
		name       string
		live       *metav1.ObjectMeta
		desired    *unstructured.Unstructured
		adopt      bool
		wantHold   bool
		wantReason string
		wantAdopt  bool
	}{
		{name: "absent: create", desired: contentNS("c-1", "")},
		{name: "owned by this claim: apply", live: liveNS("c-1", nil, nil), desired: contentNS("c-1", "")},
		{name: "owned by another claim: conflict", live: liveNS("c-2", nil, nil), desired: contentNS("c-1", ""),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
		{name: "unowned: conflict", live: liveNS("", nil, nil), desired: contentNS("c-1", ""),
			wantHold: true, wantReason: ReasonUnowned},
		{name: "unowned alpha.1 namespace without adoption enabled: conflict", live: liveNS("", alpha1, pUID), desired: contentNS("c-1", "p-1"),
			wantHold: true, wantReason: ReasonUnowned},
		{name: "unowned alpha.1 namespace of the same project: adopted on the hub", live: liveNS("", alpha1, pUID), desired: contentNS("c-1", "p-1"),
			adopt: true, wantAdopt: true},
		{name: "alpha.1 namespace of another project: conflict", live: liveNS("", alpha1, otherUID), desired: contentNS("c-1", "p-1"),
			adopt: true, wantHold: true, wantReason: ReasonUnowned},
		{name: "alpha.1 annotation without the environment label: conflict", live: liveNS("", nil, pUID), desired: contentNS("c-1", "p-1"),
			adopt: true, wantHold: true, wantReason: ReasonUnowned},
		{name: "content without project uid never adopts", live: liveNS("", alpha1, map[string]string{tenantv1alpha1.AnnotationProjectUID: ""}), desired: contentNS("c-1", ""),
			adopt: true, wantHold: true, wantReason: ReasonUnowned},
		{name: "another claim is never adopted", live: liveNS("c-2", alpha1, pUID), desired: contentNS("c-1", "p-1"),
			adopt: true, wantHold: true, wantReason: ReasonOwnedElsewhere},
		{name: "released namespace with a leftover claim label is not applied again", live: liveNS("c-1", disabled, nil), desired: contentNS("c-1", ""),
			wantHold: true, wantReason: ReasonUnowned},
		{name: "released alpha.1 namespace is not adopted again", live: liveNS("", map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true", names.LabelNamespaceState: names.NamespaceStateDisabled}, pUID),
			desired: contentNS("c-1", "p-1"), adopt: true, wantHold: true, wantReason: ReasonUnowned},
		{name: "alpha.1 namespace with any state label is not adopted (same condition as the hub guard 1)",
			live:    liveNS("", map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true", names.LabelNamespaceState: "something-else"}, pUID),
			desired: contentNS("c-1", "p-1"), adopt: true, wantHold: true, wantReason: ReasonUnowned},
		{name: "released namespace claimed elsewhere", live: liveNS("c-2", disabled, nil), desired: contentNS("c-1", ""),
			wantHold: true, wantReason: ReasonOwnedElsewhere},

		{name: "removed, absent: nothing"},
		{name: "removed, written by this source: disable", live: ours("c-1", nil)},
		{name: "removed, written by this source and by someone else with the same value: disable",
			live: written(ours("c-1", nil), "kubectl", metav1.ManagedFieldsOperationUpdate, "team")},
		{name: "removed, already released: nothing to hold", live: liveNS("", nil, nil)},
		{name: "removed, already disabled: nothing to hold", live: liveNS("c-1", disabled, nil)},
		{name: "removed, value changed by someone else: leave it",
			live:     written(liveNS("c-2", map[string]string{deliveryv1alpha1.LabelOwner: testSource.Owner}, nil), "kubectl", metav1.ManagedFieldsOperationUpdate, names.LabelNamespaceOwner),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
		{name: "removed, written by another source: leave it",
			live:     written(liveNS("c-2", map[string]string{deliveryv1alpha1.LabelOwner: "tenant.ws.other"}, nil), "matr-agent/tenant.ws.other", "", names.LabelNamespaceOwner),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
		{name: "removed, our marker but the claim label is not ours", live: liveNS("c-1", map[string]string{deliveryv1alpha1.LabelOwner: testSource.Owner}, nil),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
		{name: "removed, claim label written by our manager under update: not ours",
			live:     written(liveNS("c-1", map[string]string{deliveryv1alpha1.LabelOwner: testSource.Owner}, nil), testSource.FieldManager(), metav1.ManagedFieldsOperationUpdate, names.LabelNamespaceOwner),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.live, c.desired, testSource, c.adopt)
			if d.Hold != c.wantHold || d.Reason != c.wantReason || d.Adopt != c.wantAdopt {
				t.Fatalf("Decide = %+v, want hold=%v reason=%q adopt=%v", d, c.wantHold, c.wantReason, c.wantAdopt)
			}
			if d.Hold && d.Message == "" {
				t.Fatal("a hold must carry a message")
			}
		})
	}
}
