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
	"encoding/json"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
)

// FuzzValidateAndPlan：内容来自 hub（摘要只防传输错误，不防 hub 的缺陷），本地清单在成员集群的 Secret 里（成员
// 集群管理员改得了）。任意 JSON 经核对与计划都不能让 agent 崩溃；核对通过的内容，计划要么成功、要么返回错误。
func FuzzValidateAndPlan(f *testing.F) {
	seeds := []string{
		`[{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRole","metadata":{"name":"matr:role:global:v"},"rules":[{"apiGroups":[""],"resources":["pods"],"verbs":["get"]}]}]`,
		`[{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRole","metadata":{"name":"matr:role:global:v"},"rules":"oops"}]`,
		`[{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"name":"x","namespace":"a"},"roleRef":5,"subjects":[{"kind":"Group","name":1}]}]`,
		`[{"apiVersion":"v1","kind":"ResourceQuota","metadata":{"name":"q","namespace":"a","labels":{"x":1}},"spec":{"hard":{"cpu":"lots"}}}]`,
		`[{"apiVersion":"v1","kind":"LimitRange","metadata":{"name":"l","namespace":"a"},"spec":{"limits":[{"type":"Container","max":{"cpu":"-1"},"min":{"cpu":"2"}}]}}]`,
		`[{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"n","labels":{"matrspace.com/owner":"c"},"annotations":{"matrspace.com/deletion":"Requested"}}}]`,
		`[{"kind":"Namespace","metadata":"x"}]`,
		`[null]`,
	}
	for i, s := range seeds {
		f.Add([]byte(s), []byte(seeds[(i+1)%len(seeds)]), i%2 == 0)
	}
	f.Fuzz(func(t *testing.T, liveJSON, desiredJSON []byte, tenant bool) {
		decode := func(b []byte) []*unstructured.Unstructured {
			var raw []map[string]any
			if json.Unmarshal(b, &raw) != nil {
				return nil
			}
			out := make([]*unstructured.Unstructured, 0, len(raw))
			for _, m := range raw {
				if m != nil {
					out = append(out, &unstructured.Unstructured{Object: normalizeJSON(m).(map[string]any)})
				}
			}
			return out
		}
		class, name := deliveryv1alpha1.BundleClassSystem, "system.admin"
		if tenant {
			class, name = deliveryv1alpha1.BundleClassTenant, "tenant.roles"
		}
		desired, _, err := ValidateContent(class, name, decode(desiredJSON))
		if err != nil {
			return
		}
		live := decode(liveJSON)
		if _, err := indexObjects(live); err != nil {
			return
		}
		raw, err := encodeContent(desired)
		if err != nil {
			t.Fatal(err)
		}
		prev, err := Record{Content: raw}.ContentObjects()
		if err != nil {
			t.Fatalf("content written by the applier must read back: %v", err)
		}
		_, _ = Plan(PlanInput{Live: live, Previous: prev, Desired: desired})
	})
}
