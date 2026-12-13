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

package tenant

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply"
)

// TestValidOutputPassesApplier 是批次 1 整合的跨项核对：通过 Output.Validate 的租户类结果（本包，P1.4），
// 应用器（P1.5）的内容核对 apply.ValidateContent 也要接受，归属标签按应用器的规则落定：tenant.roles 与
// tenant.cluster 是 BundleDeployment 名，企业空间分片是 tenant.ws.<企业空间 UID>。两边的规则各自演进时，
// 这里先报出来，而不是成员集群上整个 BundleDeployment 不应用。
func TestValidOutputPassesApplier(t *testing.T) {
	for _, p := range []Profile{ProfileFull, ProfileHub} {
		t.Run(string(p), func(t *testing.T) {
			in, out := fixture(t, p)
			if err := out.Validate(in); err != nil {
				t.Fatal(err)
			}
			check := func(bd string, objs []*unstructured.Unstructured, wantOwner string) {
				t.Helper()
				got, owner, err := apply.ValidateContent(deliveryv1alpha1.BundleClassTenant, bd, objs)
				if err != nil {
					t.Errorf("%s: the applier rejects valid renderer output: %v", bd, err)
					return
				}
				if owner != wantOwner {
					t.Errorf("%s: owner %q, want %q", bd, owner, wantOwner)
				}
				if len(got) != len(objs) {
					t.Errorf("%s: the applier kept %d of %d objects", bd, len(got), len(objs))
				}
			}
			check(deliveryv1alpha1.TenantRoles, out.Roles, deliveryv1alpha1.TenantRoles)
			check(deliveryv1alpha1.TenantCluster, out.ClusterBindings, deliveryv1alpha1.TenantCluster)
			for i := range out.Workspaces {
				s := &out.Workspaces[i]
				check(s.Name(), s.Objects, s.Owner())
			}
		})
	}
}
