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
