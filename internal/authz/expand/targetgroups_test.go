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

package expand

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// authenticate 经认证过滤器得到一个 *identity.Identity（它只能这样构造）。
func authenticate(t *testing.T, name string, groups ...string) *identity.Identity {
	t.Helper()
	var got *identity.Identity
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
		return &identity.Result{User: &user.DefaultInfo{Name: name, UID: "u-" + name, Groups: groups},
			Credential: assertion.CredentialSession}, true, nil
	})
	identity.WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = identity.From(r.Context())
	}), auth, assertion.ChannelConsole).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if got == nil {
		t.Fatal("认证没有得到 Identity")
	}
	return got
}

func TestUntrimmed(t *testing.T) {
	alice := authenticate(t, "matr:user:alice", "matr:authenticated", "matr:global:platform-admin")
	bob := authenticate(t, "matr:user:bob", "matr:authenticated")

	tg := Untrimmed(alice)
	if !slices.Equal(tg.Groups(), []string{"matr:authenticated", "matr:global:platform-admin"}) || len(tg.Dropped()) != 0 {
		t.Fatalf("Untrimmed 应原样给出认证时的组：%v / %v", tg.Groups(), tg.Dropped())
	}
	if tg.Target() != (Target{}) {
		t.Fatalf("Untrimmed 的目标应为零值：%+v", tg.Target())
	}
	if !tg.Of(alice) || tg.Of(bob) || tg.Of(nil) {
		t.Fatal("TargetGroups 只属于算出它的那个主体")
	}
	// 返回副本：改它不影响 TargetGroups。
	g := tg.Groups()
	g[0] = "system:masters"
	if tg.Groups()[0] != "matr:authenticated" {
		t.Fatalf("TargetGroups 的组被外部改动：%v", tg.Groups())
	}
	// 没有组时是空切片，不是 nil（断言里写 []）。
	if g := Untrimmed(authenticate(t, "matr:user:carol")).Groups(); g == nil || len(g) != 0 {
		t.Fatalf("没有组时应是空切片：%#v", g)
	}

	// 零值不属于任何主体。
	var zero TargetGroups
	if zero.Of(alice) || Untrimmed(nil).Of(nil) {
		t.Fatal("零值不应属于任何主体")
	}
}

// 按目标裁剪的组只能签给裁剪所按的那个成员集群（硬约束 3）。裁剪由 P2.8 补上，这里直接构造带目标的值。
func TestForCluster(t *testing.T) {
	alice := authenticate(t, "matr:user:alice", "matr:authenticated")
	const c1, c2 = assertion.ClusterID("c-1"), assertion.ClusterID("c-2")
	trimmed := func(tg Target) TargetGroups {
		g := Untrimmed(alice)
		g.target = tg
		return g
	}
	for _, tc := range []struct {
		name    string
		groups  TargetGroups
		cluster assertion.ClusterID
		want    bool
	}{
		{name: "不裁剪", groups: Untrimmed(alice), cluster: c1, want: true},
		{name: "按本集群裁剪", groups: trimmed(Target{Path: assertion.PathMember, Cluster: c1}), cluster: c1, want: true},
		{name: "按别的集群裁剪", groups: trimmed(Target{Path: assertion.PathMember, Cluster: c2}), cluster: c1},
		{name: "按 hub 裁剪", groups: trimmed(Target{Path: assertion.PathHub}), cluster: c1},
		{name: "hub 路径带了集群", groups: trimmed(Target{Path: assertion.PathHub, Cluster: c1}), cluster: c1},
		{name: "成员路径没有集群", groups: trimmed(Target{Path: assertion.PathMember}), cluster: ""},
		{name: "只有集群没有路径", groups: trimmed(Target{Cluster: c1}), cluster: c1},
	} {
		if got := tc.groups.ForCluster(tc.cluster); got != tc.want {
			t.Errorf("%s: ForCluster(%q) = %v，期望 %v", tc.name, tc.cluster, got, tc.want)
		}
	}
}

func TestContext(t *testing.T) {
	alice := authenticate(t, "matr:user:alice", "matr:authenticated")
	if _, ok := FromContext(context.Background()); ok {
		t.Fatal("没有经过组展开的上下文里不应有 TargetGroups")
	}
	if _, ok := FromContext(NewContext(context.Background(), TargetGroups{})); ok {
		t.Fatal("零值不应放进上下文")
	}
	got, ok := FromContext(NewContext(context.Background(), Untrimmed(alice)))
	if !ok || !got.Of(alice) || !slices.Equal(got.Groups(), alice.Groups()) {
		t.Fatalf("上下文里取回的不对：%+v, %v", got, ok)
	}
}
