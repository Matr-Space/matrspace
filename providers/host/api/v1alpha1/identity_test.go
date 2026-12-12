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
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"
)

func testIdentity() HostIdentity {
	return HostIdentity{
		MachineID:   "4f1c9e2d7a3b4c5d6e7f8091a2b3c4e2",
		ProductUUID: "2B5E1C3D-4F6A-4B8C-9D0E-1F2A3B4C5D91",
		MACs:        []string{"52:54:00:3a:7c:12", "52:54:00:3a:7c:11"},
		SSHHostKeys: []string{"SHA256:Zm9vYmFyYmF6Zm9vYmFyYmF6Zm9vYmFyYmF6Zm9vYmF", "SHA256:Qm9vZ2llV29vZ2llQm9vZ2llV29vZ2llQm9vZ2llV29"},
	}
}

// TestIdentityDigestGolden 钉住规范形式：matrctl 写下的摘要与 provider 重算的摘要必须是同一个算法得出的
// 同一个值，任何对规范形式（字段、顺序、大小写、空白）的改动都会让已授予的控制面资格全部失效，
// 这里的金样让这种改动不会悄悄发生。
func TestIdentityDigestGolden(t *testing.T) {
	const canonical = `{"machineID":"4f1c9e2d7a3b4c5d6e7f8091a2b3c4e2","productUUID":"2B5E1C3D-4F6A-4B8C-9D0E-1F2A3B4C5D91",` +
		`"macs":["52:54:00:3a:7c:11","52:54:00:3a:7c:12"],` +
		`"sshHostKeys":["sha256:qm9vz2llv29vz2llqm9vz2llv29vz2llqm9vz2llv29","sha256:zm9vymfyymf6zm9vymfyymf6zm9vymfyymf6zm9vymf"]}`
	sum := sha256.Sum256([]byte(canonical))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if got := IdentityDigest(testIdentity()); got != want {
		t.Fatalf("IdentityDigest = %s，期望 %s（规范 JSON：%s）", got, want, canonical)
	}
	// 再钉一个字面值（由独立的实现算出）：上面的推导与实现若一起改错，这一条仍会失败。
	const literal = "sha256:00511bfb82b990b8b26e0a1bd9819899e57b5da506150c3fe5d95414a21de173"
	if want != literal {
		t.Fatalf("规范 JSON 的摘要 = %s，期望 %s", want, literal)
	}
}

// TestIdentityDigestCanonical 是规范化的表：顺序、大小写、nil 与空切片都不影响摘要；内容的任何变化都影响。
func TestIdentityDigestCanonical(t *testing.T) {
	base := IdentityDigest(testIdentity())
	cases := []struct {
		name string
		mut  func(*HostIdentity)
		same bool
	}{
		{"MAC 换序", func(id *HostIdentity) { slices.Reverse(id.MACs) }, true},
		{"MAC 大写", func(id *HostIdentity) { id.MACs = []string{"52:54:00:3A:7C:12", "52:54:00:3A:7C:11"} }, true},
		{"SSH 指纹换序", func(id *HostIdentity) { slices.Reverse(id.SSHHostKeys) }, true},
		{"SSH 指纹大小写", func(id *HostIdentity) {
			id.SSHHostKeys = []string{"sha256:zm9vymfyymf6zm9vymfyymf6zm9vymfyymf6zm9vymf", "SHA256:QM9VZ2LLV29VZ2LLQM9VZ2LLV29VZ2LLQM9VZ2LLV29"}
		}, true},
		{"换一块网卡", func(id *HostIdentity) { id.MACs[0] = "52:54:00:3a:7c:13" }, false},
		{"多一块网卡", func(id *HostIdentity) { id.MACs = append(id.MACs, "52:54:00:3a:7c:13") }, false},
		{"少一个 SSH 指纹", func(id *HostIdentity) { id.SSHHostKeys = id.SSHHostKeys[:1] }, false},
		{"没有 SSH 指纹", func(id *HostIdentity) { id.SSHHostKeys = nil }, false},
		{"machine-id 不同", func(id *HostIdentity) { id.MachineID = "0" + id.MachineID[1:] }, false},
		{"product_uuid 大小写不同", func(id *HostIdentity) { id.ProductUUID = "2b5e1c3d-4f6a-4b8c-9d0e-1f2a3b4c5d91" }, false},
	}
	for _, tc := range cases {
		id := testIdentity()
		tc.mut(&id)
		if got := IdentityDigest(id) == base; got != tc.same {
			t.Errorf("%s：摘要相同 = %v，期望 %v", tc.name, got, tc.same)
		}
	}

	// nil 与空切片同值：CRD 里 macs 至少一项，但 Go 调用方可能传任一种。
	noMACs, emptyMACs := testIdentity(), testIdentity()
	noMACs.MACs, emptyMACs.MACs = nil, []string{}
	if IdentityDigest(noMACs) != IdentityDigest(emptyMACs) {
		t.Error("macs 为 nil 与为空切片的摘要不同")
	}
	noKeys, emptyKeys := testIdentity(), testIdentity()
	noKeys.SSHHostKeys, emptyKeys.SSHHostKeys = nil, []string{}
	if IdentityDigest(noKeys) != IdentityDigest(emptyKeys) {
		t.Error("sshHostKeys 为 nil 与为空切片的摘要不同")
	}
}

// TestIdentityDigestDoesNotMutate 确认规范化不改调用方的切片：provider 拿 spec.identity 原地算摘要。
func TestIdentityDigestDoesNotMutate(t *testing.T) {
	id := testIdentity()
	before := testIdentity()
	IdentityDigest(id)
	if !slices.Equal(id.MACs, before.MACs) || !slices.Equal(id.SSHHostKeys, before.SSHHostKeys) {
		t.Fatalf("IdentityDigest 改了输入：%v %v", id.MACs, id.SSHHostKeys)
	}
}

func TestControlPlaneQualified(t *testing.T) {
	id := testIdentity()
	good := IdentityDigest(id)
	other := testIdentity()
	other.MACs = []string{"52:54:00:3a:7c:99"}
	stale := IdentityDigest(other)

	cases := []struct {
		name string
		spec *HostSpec
		want bool
	}{
		{"nil", nil, false},
		{"资格有效", &HostSpec{Identity: &id, Roles: HostRoles{ControlPlane: ControlPlaneRole{Enabled: true, IdentityDigest: good}}}, true},
		{"没有授予", &HostSpec{Identity: &id, Roles: HostRoles{ControlPlane: ControlPlaneRole{IdentityDigest: good}}}, false},
		{"没有身份", &HostSpec{Roles: HostRoles{ControlPlane: ControlPlaneRole{Enabled: true, IdentityDigest: good}}}, false},
		{"没有摘要", &HostSpec{Identity: &id, Roles: HostRoles{ControlPlane: ControlPlaneRole{Enabled: true}}}, false},
		// 管理员对着别的身份核对过：资格不被这台主机继承。
		{"摘要对不上", &HostSpec{Identity: &id, Roles: HostRoles{ControlPlane: ControlPlaneRole{Enabled: true, IdentityDigest: stale}}}, false},
	}
	for _, tc := range cases {
		if got := ControlPlaneQualified(tc.spec); got != tc.want {
			t.Errorf("%s：ControlPlaneQualified = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}
