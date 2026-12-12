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

package all_test

import (
	"slices"
	"testing"

	"matrspace.com/matrspace/internal/controllers"
	_ "matrspace.com/matrspace/internal/controllers/all"
)

// 引入本包后登记表里恰好是拆成 setup.go 之前 SetupReconcilers 注册的那一组：九个控制器、hub 自注册
// 与内核 CRD 的生命周期任务。新增控制器时在这里加名字。
func TestAllControllersRegistered(t *testing.T) {
	want := []string{
		"cluster",
		"crd-lifecycle",
		"delivery-bundle",
		"extension-installation",
		"hub-registration",
		"iam-identitygc",
		"iam-mcpaccesspolicy",
		"iam-user",
		"ops-supportbundle",
		"registration-enrollment",
		"tenant-project",
		"tenant-workspace",
	}
	if got := controllers.Registered(); !slices.Equal(got, want) {
		t.Fatalf("登记的控制器 = %v，期望 %v", got, want)
	}
}
