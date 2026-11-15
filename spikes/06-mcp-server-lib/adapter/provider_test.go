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

package adapter

import (
	"context"
	"errors"
	"testing"

	"net/http"
	"net/http/httptest"

	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/client-go/rest"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// testContext 经认证过滤器取得一个带已认证身份的上下文（identity 的构造函数不导出）。
func testContext(t *testing.T, name, scope string) context.Context {
	t.Helper()
	var got context.Context
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
		return &identity.Result{User: &user.DefaultInfo{Name: name, Extra: map[string][]string{ExtraScope: {scope}}}, Credential: assertion.CredentialOIDC}, true, nil
	})
	identity.WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Context() }), auth, assertion.ChannelMCP).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp", nil))
	if got == nil {
		t.Fatal("no identity")
	}
	return got
}

// TestProviderTargetMustMatchCall：上游要取的目标集群与适配层看到的调用不一致时拒绝。
func TestProviderTargetMustMatchCall(t *testing.T) {
	cfg, err := SpikeConfig(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProvider(cfg,
		&Target{Name: "h1", Hub: &rest.Config{Host: "https://h1.invalid"}},
		&Target{Name: "h2", Hub: &rest.Config{Host: "https://h2.invalid"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := testContext(t, "matr:user:alice", "read")
	for _, c := range []struct {
		label, ciTarget, target string
		bound, wantMismatch     bool
	}{
		{"一致", "h2", "h2", true, false},
		{"适配层看到默认目标，上游也取默认", "", "", true, false},
		{"适配层看到默认目标，上游取 h1（即默认）", "", "h1", true, false},
		{"适配层看到 h1，上游取 h2", "h1", "h2", true, true},
		{"适配层看到默认目标，上游取 h2", "", "h2", true, true},
		{"没有 CallInfo（非 tools/call）", "h1", "h2", false, false},
	} {
		cctx := ctx
		if c.bound {
			cctx = WithCallInfo(ctx, CallInfo{Tool: "pods_list", Target: c.ciTarget, Bound: true})
		}
		_, err := p.GetDerivedKubernetes(cctx, c.target)
		if errors.Is(err, ErrCallMismatch) != c.wantMismatch {
			t.Errorf("%s: err=%v", c.label, err)
		}
	}
	if p.Stats.CallMismatch.Load() != 2 {
		t.Errorf("mismatch count %d", p.Stats.CallMismatch.Load())
	}
}
