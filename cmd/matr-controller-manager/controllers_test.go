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

package main

import (
	"slices"
	"testing"

	"matrspace.com/matrspace/internal/controllers"
)

// 进程入口引入了 internal/controllers/all：少了它，Manager 照样能启动，却一个控制器也不跑。
func TestBinaryRegistersControllers(t *testing.T) {
	got := controllers.Registered()
	for _, name := range []string{"cluster", "crd-lifecycle", "hub-registration", "iam-user", "tenant-workspace"} {
		if !slices.Contains(got, name) {
			t.Errorf("没有登记 %s（得到 %v）", name, got)
		}
	}
}
