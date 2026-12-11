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
	"encoding/json"
	"testing"
)

func TestNamespaceName(t *testing.T) {
	if got := NamespaceName("prod-2"); got != "matr-cluster-prod-2" {
		t.Fatalf("NamespaceName = %q", got)
	}
	// 集群名的上限正好让命名空间名不超过 63 个字符（RFC 0002 §8.1）。
	if n := len(NamespacePrefix) + MaxClusterNameLength; n != 63 {
		t.Fatalf("前缀加最长集群名是 %d 个字符，期望 63", n)
	}
}

// TestAllowNewEnvironmentsKeepsUnset 确认“未设”与“假”在线上分得开：决定 H-2 要求 CRD 不设默认值，
// 由放置新环境的控制器按集群类型求值。
func TestAllowNewEnvironmentsKeepsUnset(t *testing.T) {
	no := false
	cases := []struct {
		name string
		in   ClusterTenancy
		want string
	}{
		{"unset", ClusterTenancy{}, `{}`},
		{"false", ClusterTenancy{AllowNewEnvironments: &no}, `{"allowNewEnvironments":false}`},
	}
	for _, tc := range cases {
		b, err := json.Marshal(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("%s：得到 %s，期望 %s", tc.name, b, tc.want)
		}
		var back ClusterTenancy
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if (back.AllowNewEnvironments == nil) != (tc.in.AllowNewEnvironments == nil) {
			t.Errorf("%s：往返之后有无不一致：%v", tc.name, back.AllowNewEnvironments)
		}
	}
}

// TestClusterIDOmittedWhenEmpty 确认 Go 客户端不会把空的 clusterID 写上线：CRD 要求它至少 1 个字符，
// 而 spec 层的不可变规则把“显式的空串”当成已设。
func TestClusterIDOmittedWhenEmpty(t *testing.T) {
	b, err := json.Marshal(ClusterSpec{Type: ClusterTypeManaged})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"type":"Managed"}` {
		t.Fatalf("得到 %s", b)
	}
}
