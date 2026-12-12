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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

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

// TestDecide 是 RFC 0002 §6.5 命名空间规则表的逐行测试。
func TestDecide(t *testing.T) {
	alpha1 := map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true"}
	pUID := map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-1"}
	otherUID := map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-2"}
	cases := []struct {
		name              string
		live              *metav1.ObjectMeta
		desired, previous *unstructured.Unstructured
		adopt             bool
		wantHold          bool
		wantReason        string
		wantAdopt         bool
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

		{name: "removed, absent: nothing", previous: contentNS("c-1", "")},
		{name: "removed, owned by this claim: disable", live: liveNS("c-1", nil, nil), previous: contentNS("c-1", "")},
		{name: "removed, already released: nothing to hold", live: liveNS("", nil, nil), previous: contentNS("c-1", "")},
		{name: "removed, claimed by someone else: leave it", live: liveNS("c-2", nil, nil), previous: contentNS("c-1", ""),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
		{name: "removed, previous content unknown: leave an owned namespace", live: liveNS("c-1", nil, nil),
			wantHold: true, wantReason: ReasonOwnedElsewhere},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.live, c.desired, c.previous, c.adopt)
			if d.Hold != c.wantHold || d.Reason != c.wantReason || d.Adopt != c.wantAdopt {
				t.Fatalf("Decide = %+v, want hold=%v reason=%q adopt=%v", d, c.wantHold, c.wantReason, c.wantAdopt)
			}
			if d.Hold && d.Message == "" {
				t.Fatal("a hold must carry a message")
			}
		})
	}
}
