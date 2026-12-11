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

package v1alpha1

import (
	"strings"
	"testing"
)

func TestTenantWorkspaceName(t *testing.T) {
	cases := []struct {
		ws     string
		bucket int
		want   string
	}{
		{"shop", 0, "tenant.ws.shop.0"},
		{"a-b", 12, "tenant.ws.a-b.12"},
	}
	for _, tc := range cases {
		if got := TenantWorkspaceName(tc.ws, tc.bucket); got != tc.want {
			t.Errorf("TenantWorkspaceName(%q, %d) = %q，期望 %q", tc.ws, tc.bucket, got, tc.want)
		}
	}
}

// TestNamesMatchClass 确认导出的名字常量满足 CRD 的规则“名字以类别的小写加点开头”。
func TestNamesMatchClass(t *testing.T) {
	names := map[BundleClass][]string{
		BundleClassSystem: {SystemRegistration, SystemImpersonation, SystemAdmin, SystemGuards, SystemAbout},
		BundleClassTenant: {TenantRoles, TenantCluster, TenantWorkspaceName("shop", 0)},
	}
	for class, list := range names {
		prefix := strings.ToLower(string(class)) + "."
		for _, n := range list {
			if !strings.HasPrefix(n, prefix) {
				t.Errorf("%s 不以 %s 开头", n, prefix)
			}
		}
	}
}
