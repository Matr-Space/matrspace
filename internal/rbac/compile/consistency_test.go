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

// 与控制器包的比对放在外部测试包：项目控制器以后要引用本包（集成计划 P2.6），包内测试再引用它就成了测试的
// 引用环。
package compile_test

import (
	"testing"

	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	tenantcontroller "matrspace.com/matrspace/internal/controllers/tenant"
	"matrspace.com/matrspace/internal/rbac/compile"
)

// TestEnvironmentNamespaceMatchesProjectController：编译器按项目控制器同样的规则算环境命名空间的默认名，
// 否则声明与 spec 里的环境对不上，环境会被当成已移除。
func TestEnvironmentNamespaceMatchesProjectController(t *testing.T) {
	for _, e := range []tenantv1alpha1.ProjectEnvironment{
		{Name: "dev", Cluster: "host"},
		{Name: "prod", Cluster: "prod", Namespace: "custom-ns"},
	} {
		got := compile.EnvironmentNamespaceForTest("shop", "web", &e)
		if want := tenantcontroller.EnvironmentNamespace("shop", "web", e); got != want {
			t.Errorf("environment %+v: compile %q, project controller %q", e, got, want)
		}
	}
}
