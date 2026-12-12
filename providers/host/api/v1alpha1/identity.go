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
	"encoding/json"
	"slices"
	"strings"
)

// identityDigestPrefix 是摘要的前缀，与 ControlPlaneRole.IdentityDigest 的格式一致。
const identityDigestPrefix = "sha256:"

// IdentityDigest 返回身份指纹的规范摘要："sha256:" + hex(sha256(规范 JSON))（生命周期规格 §6.8）。
//
// 控制面资格绑定到这个摘要（RFC 0004 §5.3）：matrctl host approve-control-plane 写它，provider 在认领
// 规则 3 与引导数据授权前重算比对。CEL 算不了哈希，所以只实现这一处，三方共用，保证同一份身份在
// 哪里算都得到同一个值。
//
// 规范形式是 HostIdentity 本身的 encoding/json 紧凑输出（字段按结构体的声明顺序，没有多余空白），
// 先把 MACs 与 SSHHostKeys 转小写并排序；没有 MAC 时写 []，不写 null。直接序列化 HostIdentity 而不是
// 另抄一份字段：以后身份里加字段，摘要随之变化，已授予的资格因此失效、要管理员重新核对，这是安全
// 的默认（单元测试钉住现在的金样值，改动结构体会让它失败，提醒同时处理已授予的资格）。
//
// SSH 指纹是区分大小写的 base64，转小写只用于摘要：转小写之后仍有约 225 位，没有可利用的碰撞。
// MachineID 与 ProductUUID 原样参与（MachineID 由 CRD 限为小写）。
func IdentityDigest(id HostIdentity) string {
	canon := HostIdentity{
		MachineID:   id.MachineID,
		ProductUUID: id.ProductUUID,
		MACs:        canonicalList(id.MACs),
		SSHHostKeys: canonicalList(id.SSHHostKeys),
	}
	if canon.MACs == nil {
		canon.MACs = []string{}
	}
	// 只含字符串与字符串切片的结构体，json.Marshal 不会失败。
	b, err := json.Marshal(canon)
	if err != nil {
		panic("v1alpha1: marshal canonical identity: " + err.Error())
	}
	sum := sha256.Sum256(b)
	return identityDigestPrefix + hex.EncodeToString(sum[:])
}

// canonicalList 返回转小写并排序后的副本，不改调用方的切片；空切片按没有处理（omitempty 同样省略）。
func canonicalList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	slices.Sort(out)
	return out
}

// ControlPlaneQualified 报告这台主机的控制面资格是否有效（RFC 0004 §5.3）：资格已授予，主机已有
// 身份指纹，且授予时核对的摘要等于当前身份的摘要。任何一条不满足都视为无效：事先授予的资格不会
// 被别的身份继承。摘要不是秘密，普通比较即可。
func ControlPlaneQualified(spec *HostSpec) bool {
	if spec == nil || spec.Identity == nil || !spec.Roles.ControlPlane.Enabled {
		return false
	}
	want := spec.Roles.ControlPlane.IdentityDigest
	return want != "" && want == IdentityDigest(*spec.Identity)
}
