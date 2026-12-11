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
	"regexp"
	"testing"
	"time"
)

// 期望值是对同一输入独立算出的 sha256（shasum -a 256），钉住名字的格式：名字一变，已有对象就对不上了。
func TestIdentityStateNames(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"Token 撤销", RevocationName(RevocationToken, "jti-1"), "token-5964da055ae31cf8eb7230e190a504899c6f60f0"},
		{"User 撤销", UserRevocationName("uid-123", time.Unix(1797379200, 0)), "user-23481502b4881b15d1cc3216f86b19af5373e9a3-1797379200"},
		// 名字里只有整秒，与 metav1.Time 存下的精度一致。
		{"User 撤销（秒以下舍去）", UserRevocationName("uid-123", time.Unix(1797379200, 999999999)), "user-23481502b4881b15d1cc3216f86b19af5373e9a3-1797379200"},
		{"授权码", OAuthAuthorizationCodeName("sig-abc"), "c-845ed3481ddbfc748428119cd6a2d848cfff097e"},
		{"PKCE", OAuthPKCEChallengeName("claude-code", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"), "p-9aeda5d0c9447109c8a4a90f0846244e30a6e439"},
		{"标签值", OAuthLabelValue("uid-123"), "23481502b4881b15"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s：得到 %q，期望 %q", c.name, c.got, c.want)
		}
	}
}

// 名字都是合法的 DNS 标签（可作对象名与标签值），且不同的输入不会只因拼接方式而相撞。
func TestIdentityStateNamesAreValid(t *testing.T) {
	dnsLabel := regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	for _, typ := range []RevocationType{RevocationSession, RevocationGrant, RevocationToken} {
		n := RevocationName(typ, "x")
		if !dnsLabel.MatchString(n) || len(n) > 63 {
			t.Errorf("RevocationName(%s) = %q 不是合法的对象名", typ, n)
		}
		if n == RevocationHeartbeatName {
			t.Errorf("RevocationName(%s) 与心跳对象同名", typ)
		}
	}
	// Unix 秒到 2286 年都至多 10 位：名字至多 5 + 40 + 1 + 10 = 56 个字符。crdShape 与 Revocation 根上的
	// CEL 规则是同一个正则，两边改一边就对不上了。
	crdShape := regexp.MustCompile(`^user-[0-9a-f]{40}-[0-9]{1,10}$`)
	for _, nb := range []time.Time{time.Unix(0, 0), time.Unix(1797379200, 0), time.Unix(9999999999, 0)} {
		n := UserRevocationName("x", nb)
		if !dnsLabel.MatchString(n) || len(n) > 56 {
			t.Errorf("UserRevocationName(%v) = %q 不是合法的对象名或超过 56 个字符", nb, n)
		}
		if !crdShape.MatchString(n) {
			t.Errorf("UserRevocationName(%v) = %q 不合 CRD 校验的形状", nb, n)
		}
	}
	for _, n := range []string{OAuthAuthorizationCodeName("s"), OAuthPKCEChallengeName("c", "x"), OAuthLabelValue("v")} {
		if !dnsLabel.MatchString(n) || len(n) > 63 {
			t.Errorf("%q 不是合法的对象名或标签值", n)
		}
	}
	// 客户端与挑战之间有分隔符：("ab", "c") 与 ("a", "bc") 不同。
	if OAuthPKCEChallengeName("ab", "c") == OAuthPKCEChallengeName("a", "bc") {
		t.Error("OAuthPKCEChallengeName 的两段拼接有歧义")
	}
	// 同一主体、不同类型的撤销是不同的对象。
	if RevocationName(RevocationSession, "s") == RevocationName(RevocationToken, "s") {
		t.Error("不同类型的撤销同名")
	}
	// 同一用户较晚的撤销是新对象（决定 K-104）：名字相同的话，第二次创建得到 AlreadyExists，notBefore 停在
	// 第一次。
	first := time.Unix(1797379200, 0)
	if UserRevocationName("u", first) == UserRevocationName("u", first.Add(time.Second)) {
		t.Error("同一用户不同时刻的撤销同名")
	}
	if UserRevocationName("u", first) == UserRevocationName("v", first) {
		t.Error("不同用户同一时刻的撤销同名")
	}
}

func TestRoleKindLevel(t *testing.T) {
	want := map[RoleKind]RoleLevel{
		RoleKindGlobal:        RoleLevelGlobal,
		RoleKindMemberCluster: RoleLevelCluster,
		RoleKindWorkspace:     RoleLevelWorkspace,
		RoleKindProject:       RoleLevelProject,
		RoleKind("Other"):     "",
	}
	for k, l := range want {
		if got := k.Level(); got != l {
			t.Errorf("%s.Level() = %q，期望 %q", k, got, l)
		}
	}
}
