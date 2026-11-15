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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// recordingNext 代替上游：记下收到的请求体与上下文里的 CallInfo。
type recordingNext struct {
	n    int
	body string
	ci   CallInfo
	resp string
	ct   string
}

func (r *recordingNext) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.n++
	b, _ := io.ReadAll(req.Body)
	r.body = string(b)
	r.ci, _ = callInfoFrom(req.Context())
	ct := r.ct
	if ct == "" {
		ct = "application/json"
	}
	w.Header().Set("Content-Type", ct)
	resp := r.resp
	if resp == "" {
		resp = `{"jsonrpc":"2.0","id":1,"result":{}}`
	}
	_, _ = io.WriteString(w, resp)
}

func shimFor(next http.Handler, c *Confirmer, filter bool) http.Handler {
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
		return &identity.Result{User: &user.DefaultInfo{Name: "matr:user:alice", Extra: map[string][]string{ExtraScope: {"read"}, ExtraMCPClient: {"c"}}}, Credential: assertion.CredentialOIDC}, true, nil
	})
	return identity.WithAuthentication(&Shim{
		Next: next, Confirmer: c, FilterToolsList: filter,
		ReadOnly: map[string]bool{"pods_list": true, "resources_get": true},
	}, auth, assertion.ChannelMCP)
}

func post(h http.Handler, body string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rr, req)
	return rr
}

const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}`

// TestShimRejectsAmbiguousBodies 覆盖复核 r06-02 的 (a)–(d) 与同类变体：Shim 一律 400，请求不交给上游。
func TestShimRejectsAmbiguousBodies(t *testing.T) {
	victim := `{"cluster":"member-1","apiVersion":"v1","kind":"Pod","namespace":"team-a","name":"victim"}`
	decoy := `{"cluster":"member-1","apiVersion":"v1","kind":"Pod","namespace":"team-a","name":"decoy"}`
	call := func(params string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{` + params + `,` + meta + `}}`
	}
	cases := []struct{ label, body string }{
		{"(a) arguments 与 Arguments", call(`"name":"resources_delete","arguments":` + victim + `,"Arguments":` + decoy)},
		{"(b) name 与 Name", call(`"name":"pods_run","Name":"pods_list","arguments":{}`)},
		{"(c) 读工具名伪造 mcp-tool", call(`"name":"resources_get","Name":"pods_list","arguments":{}`)},
		{"(d) method 与 Method", `{"jsonrpc":"2.0","id":1,"method":"tools/list","Method":"ping","params":{` + meta + `}}`},
		{"重复的 name", call(`"name":"pods_list","name":"resources_delete","arguments":{}`)},
		{"重复的 arguments", call(`"name":"resources_delete","arguments":` + decoy + `,"arguments":` + victim)},
		{"参数里重复的键", call(`"name":"resources_delete","arguments":{"name":"decoy","name":"victim"}`)},
		{"参数名只差大小写", call(`"name":"resources_delete","arguments":{"name":"decoy","NAME":"victim"}`)},
		{"Unicode 折叠（ſ 与 s）", call(`"name":"resources_delete","arguments":` + decoy + `,"argumentſ":` + victim)},
		{"只有 Name 没有 name", call(`"Name":"resources_delete","arguments":{}`)},
		{"_meta 键只差大小写", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"pods_list","_meta":{"IO.modelcontextprotocol/protocolVersion":"2025-11-25"}}}`},
		{"批量", `[` + call(`"name":"pods_list","arguments":{}`) + `]`},
		{"尾随第二条消息", call(`"name":"pods_list","arguments":{}`) + call(`"name":"resources_delete","arguments":`+victim)},
		{"不是 JSON", `{"jsonrpc":"2.0",`},
	}
	for _, c := range cases {
		next := &recordingNext{}
		rr := post(shimFor(next, &Confirmer{Key: []byte("k"), TTL: time.Minute}, true), c.body)
		if rr.Code != http.StatusBadRequest || next.n != 0 {
			t.Errorf("%s: status %d, forwarded %d: %s", c.label, rr.Code, next.n, rr.Body.String())
			continue
		}
		t.Logf("%-28s → %d %s", c.label, rr.Code, strings.TrimSpace(rr.Body.String()))
	}
}

// TestShimForwardsCanonicalBytes：合法请求交给上游的是规范字节，CallInfo 与上游看到的工具名、目标一致。
func TestShimForwardsCanonicalBytes(t *testing.T) {
	cases := []struct {
		label, body, want string
		tool, target      string
	}{
		{"键序与空白", ` { "params" : { "arguments" : { "namespace":"a", "cluster":"hub" }, "name":"pods_list" }, "method":"tools/call", "id":7, "jsonrpc":"2.0" } `,
			`{"id":7,"jsonrpc":"2.0","method":"tools/call","params":{"arguments":{"cluster":"hub","namespace":"a"},"name":"pods_list"}}`, "pods_list", "hub"},
		{"转义写出的键", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"resources_get","arguments":{"name":"<p>","n":1.50}}}`,
			`{"id":1,"jsonrpc":"2.0","method":"tools/call","params":{"arguments":{"n":1.50,"name":"<p>"},"name":"resources_get"}}`, "resources_get", ""},
		{"深层对象里大小写不同的键（标签）", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"pods_list","arguments":{"labels":{"App":"x","app":"y"},"cluster":7}}}`,
			`{"id":1,"jsonrpc":"2.0","method":"tools/call","params":{"arguments":{"cluster":7,"labels":{"App":"x","app":"y"}},"name":"pods_list"}}`, "pods_list", ""},
	}
	for _, c := range cases {
		next := &recordingNext{}
		rr := post(shimFor(next, nil, true), c.body)
		if rr.Code != http.StatusOK || next.n != 1 {
			t.Fatalf("%s: status %d forwarded %d: %s", c.label, rr.Code, next.n, rr.Body.String())
		}
		if next.body != c.want {
			t.Errorf("%s: forwarded\n  %s\nwant\n  %s", c.label, next.body, c.want)
		}
		if next.ci.Tool != c.tool || next.ci.Target != c.target || !next.ci.Bound {
			t.Errorf("%s: CallInfo %+v", c.label, next.ci)
		}
		var sdkView rpcMsg
		var sdkParams struct {
			Name string `json:"name"`
		}
		if err := sdkUnmarshal([]byte(next.body), &sdkView); err != nil || sdkUnmarshal(sdkView.Params, &sdkParams) != nil || sdkParams.Name != c.tool {
			t.Errorf("%s: SDK would read tool %q (err %v)", c.label, sdkParams.Name, err)
		}
	}
}

// TestShimConfirmPromptIsCanonical：确认提示里的参数是规范化后的那一份。
func TestShimConfirmPromptIsCanonical(t *testing.T) {
	next := &recordingNext{}
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
		return &identity.Result{User: &user.DefaultInfo{Name: "matr:user:alice", Extra: map[string][]string{ExtraScope: {"write"}, ExtraMCPClient: {"c"}}}, Credential: assertion.CredentialOIDC}, true, nil
	})
	h := identity.WithAuthentication(&Shim{Next: next, Confirmer: &Confirmer{Key: []byte("k"), TTL: time.Minute}, ReadOnly: map[string]bool{}}, auth, assertion.ChannelMCP)
	rr := post(h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"resources_delete","arguments":{"namespace":"a", "name":"p"},`+meta+`}}`)
	if next.n != 0 || !strings.Contains(rr.Body.String(), `Run resources_delete with arguments {\"name\":\"p\",\"namespace\":\"a\"} ?`) ||
		!strings.Contains(rr.Body.String(), `"resultType":"input_required"`) {
		t.Fatalf("forwarded %d: %s", next.n, rr.Body.String())
	}
}

// TestShimToolsListFailsClosed：上游的 tools/list 结果改写不了时不放行原文。
func TestShimToolsListFailsClosed(t *testing.T) {
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`
	for _, c := range []struct {
		label, resp, ct string
		want            int
	}{
		{"正常", `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"pods_list"},{"name":"resources_delete"}],"cacheScope":"public"}}`, "", http.StatusOK},
		{"SSE", "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"tools\":[{\"name\":\"resources_delete\"}],\"cacheScope\":\"public\"}}\n\n", "text/event-stream", http.StatusOK},
		{"错误响应", `{"jsonrpc":"2.0","id":1,"error":{"code":-1,"message":"x"}}`, "", http.StatusOK},
		{"result 不是对象", `{"jsonrpc":"2.0","id":1,"result":[1]}`, "", http.StatusBadGateway},
		{"result 没有 tools", `{"jsonrpc":"2.0","id":1,"result":{"Tools":[]}}`, "", http.StatusBadGateway},
		{"SSE 里不是 JSON", "event: message\ndata: {\"result\":\n\n", "text/event-stream", http.StatusBadGateway},
	} {
		next := &recordingNext{resp: c.resp, ct: c.ct}
		rr := post(shimFor(next, nil, true), list)
		body := rr.Body.String()
		if rr.Code != c.want || strings.Contains(body, "resources_delete") || (rr.Code == http.StatusOK && strings.Contains(body, `"public"`)) {
			t.Errorf("%s: %d %s", c.label, rr.Code, body)
		}
	}
}
