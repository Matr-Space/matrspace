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
)

// 期望值是对同一输入独立算出的 sha256（shasum -a 256），钉住名字的格式：名字一变，已有对象就对不上了。
func TestIdentityStateNames(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"Token 撤销", RevocationName(RevocationToken, "jti-1"), "token-5964da055ae31cf8eb7230e190a504899c6f60f0"},
		{"User 撤销", RevocationName(RevocationUser, "uid-123"), "user-23481502b4881b15d1cc3216f86b19af5373e9a3"},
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
	for _, typ := range []RevocationType{RevocationSession, RevocationUser, RevocationGrant, RevocationToken} {
		n := RevocationName(typ, "x")
		if !dnsLabel.MatchString(n) || len(n) > 63 {
			t.Errorf("RevocationName(%s) = %q 不是合法的对象名", typ, n)
		}
		if n == RevocationHeartbeatName {
			t.Errorf("RevocationName(%s) 与心跳对象同名", typ)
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
