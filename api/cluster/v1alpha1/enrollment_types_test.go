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
	"regexp"
	"testing"
)

// dnsLabel 是 Enrollment 名字要满足的形状（带命名空间对象的名字至多 253 个字符，这里更紧：名字还要
// 进 RBAC 规则与审计，按 DNS 标签算）。
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// TestHostEnrollmentNames 钉住生命周期规格 §6.7 的命名：前缀加 sha256(身份 + "/" + 请求 ID) 的前 10 位
// 十六进制。网关靠它让同一请求的重试落到同一个对象上，所以金样值不能悄悄变。
func TestHostEnrollmentNames(t *testing.T) {
	const tokenID, requestID = "k3x9p2ab0c", "1f0c9a7e-4b2d-4c8e-9a1b-2c3d4e5f6a7b"
	const hostID = "7c1e9a4f-3b2d-4e8a-9f60-2d5c8b1a0e37"

	initial := HostInitialEnrollmentName(tokenID, requestID)
	renewal := HostRenewalEnrollmentName(hostID, requestID)
	// 金样由独立的实现算出：printf 'k3x9p2ab0c/1f0c…' | sha256sum 取前 10 位。
	if initial != "host-initial-b3ff4b3cc4" {
		t.Errorf("HostInitialEnrollmentName = %q", initial)
	}
	if renewal != "host-renewal-3d46ecdf51" {
		t.Errorf("HostRenewalEnrollmentName = %q", renewal)
	}
	for _, n := range []string{initial, renewal} {
		if !dnsLabel.MatchString(n) || len(n) > 63 {
			t.Errorf("%q 不是 DNS 标签", n)
		}
	}
	if HostInitialEnrollmentName(tokenID, requestID) != initial {
		t.Error("同一输入得到不同的名字")
	}
	// 分隔符让 ("ab", "c") 与 ("a", "bc") 得到不同的名字。
	if HostInitialEnrollmentName("ab", "c") == HostInitialEnrollmentName("a", "bc") {
		t.Error("不同的（令牌, 请求）得到同一个名字")
	}
	if HostInitialEnrollmentName(tokenID, requestID) == HostRenewalEnrollmentName(tokenID, requestID) {
		t.Error("首次入网与续期的名字相同")
	}
}

// TestHostFactsOmittedForAgents 确认 Agent 的请求在线上不带 host：CRD 规则拒绝 Agent 请求带主机事实。
func TestHostFactsOmittedForAgents(t *testing.T) {
	b, err := json.Marshal(EnrollmentFacts{KubeSystemUID: "u", Nodes: 3})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"kubeSystemUID":"u","nodes":3}` {
		t.Fatalf("得到 %s", b)
	}
}
