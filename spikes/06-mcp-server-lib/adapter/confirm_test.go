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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// testIdentity 经认证过滤器取得一个 *identity.Identity（它的构造函数不导出）。
func testIdentity(t *testing.T, name, scope string) *identity.Identity {
	t.Helper()
	var got *identity.Identity
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
		return &identity.Result{User: &user.DefaultInfo{Name: name, Extra: map[string][]string{ExtraScope: {scope}, ExtraMCPClient: {"c"}}}, Credential: assertion.CredentialOIDC}, true, nil
	})
	h := identity.WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = identity.From(r.Context())
	}), auth, assertion.ChannelMCP)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp", nil))
	if got == nil {
		t.Fatal("no identity")
	}
	return got
}

func text(r *mcp.CallToolResult) string {
	if r == nil || len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].(*mcp.TextContent).Text
}

func TestConfirmerDecide(t *testing.T) {
	c := &Confirmer{Key: []byte("k"), TTL: time.Minute}
	alice := testIdentity(t, "matr:user:alice", "write")
	bob := testIdentity(t, "matr:user:bob", "write")
	ro := testIdentity(t, "matr:user:alice", "read")
	elicit := &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{}}
	args := json.RawMessage(`{"name":"p","namespace":"a"}`)
	accept := mcp.InputResponseMap{"confirm": &mcp.ElicitResult{Action: "accept"}}
	ctx := context.Background()

	_, res := c.Decide(ctx, alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, Capabilities: elicit})
	if res == nil || res.RequestState == "" || res.InputRequests["confirm"] == nil {
		t.Fatalf("want input_required, got %+v", res)
	}
	state := res.RequestState
	// 参数键顺序不同，规范化后摘要相同。
	reordered := json.RawMessage(`{"namespace":"a","name":"p"}`)
	if cctx, res := c.Decide(ctx, alice, Call{Tool: "resources_delete", Arguments: reordered, Protocol: NewProtocol, RequestState: state, InputResponses: accept}); res != nil {
		t.Fatalf("accepted retry denied: %s", text(res))
	} else if _, ok := confirmedFrom(cctx); !ok {
		t.Fatal("no confirmation marker")
	}

	expired := &Confirmer{Key: []byte("k"), TTL: -time.Second}
	_, r := expired.Decide(ctx, alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, Capabilities: elicit})
	deny := []struct {
		label string
		id    *identity.Identity
		call  Call
		want  string
	}{
		{"scope", ro, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, Capabilities: elicit}, DenyScope},
		{"legacy", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: "2025-11-25", Capabilities: elicit}, DenyLegacyProtocol},
		{"no elicitation", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol}, DenyNoElicitation},
		{"other user", bob, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, RequestState: state, InputResponses: accept}, DenyBadState},
		{"other tool", alice, Call{Tool: "pods_delete", Arguments: args, Protocol: NewProtocol, RequestState: state, InputResponses: accept}, DenyBadState},
		{"other args", alice, Call{Tool: "resources_delete", Arguments: json.RawMessage(`{"name":"q","namespace":"a"}`), Protocol: NewProtocol, RequestState: state, InputResponses: accept}, DenyBadState},
		{"tampered", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, RequestState: state + "x", InputResponses: accept}, DenyBadState},
		{"other key", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, RequestState: strings.Replace(state, ".", ".A", 1), InputResponses: accept}, DenyBadState},
		{"expired", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, RequestState: r.RequestState, InputResponses: accept}, DenyBadState},
		{"declined", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, RequestState: state, InputResponses: mcp.InputResponseMap{"confirm": &mcp.ElicitResult{Action: "decline"}}}, DenyDeclined},
		{"no response", alice, Call{Tool: "resources_delete", Arguments: args, Protocol: NewProtocol, RequestState: state}, DenyDeclined},
		{"duplicate argument key", alice, Call{Tool: "resources_delete", Arguments: json.RawMessage(`{"name":"p","name":"q"}`), Protocol: NewProtocol, Capabilities: elicit}, DenyBadArguments},
		{"argument names differ only in case", alice, Call{Tool: "resources_delete", Arguments: json.RawMessage(`{"name":"p","Name":"q"}`), Protocol: NewProtocol, Capabilities: elicit}, DenyBadArguments},
	}
	for _, d := range deny {
		cctx, res := c.Decide(ctx, d.id, d.call)
		if cctx != nil || res == nil || !res.IsError || text(res) != d.want {
			t.Errorf("%s: got %q", d.label, text(res))
		}
	}
}
