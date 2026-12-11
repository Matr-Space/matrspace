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

// 与其他包里副本的比对放在外部测试包：hubproxy 要按 K-18 引用本包（身份状态 403），包内测试再引用
// hubproxy 就成了测试的引用环。等 hubproxy 改用 ceiling.KernelPlatformGroups，这里的比对可以删掉。
package ceiling_test

import (
	"reflect"
	"testing"

	"matrspace.com/matrspace/internal/gateway/hubproxy"
	"matrspace.com/matrspace/internal/rbac/ceiling"
)

func TestKernelPlatformGroupsMatchHubProxy(t *testing.T) {
	if got := ceiling.KernelPlatformGroups(); !reflect.DeepEqual(got, hubproxy.AllowedGroups) {
		t.Errorf("KernelPlatformGroups = %v, hubproxy.AllowedGroups = %v", got, hubproxy.AllowedGroups)
	}
}
