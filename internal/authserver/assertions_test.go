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

package authserver_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/authz/expand"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
)

const (
	testIssuer  = "https://hub.example.internal:30443"
	testCluster = assertion.ClusterID("0d6b1c5e-2f0a-4c7e-9a51-6d1f0b7c3e42")
)

var testNow = time.Unix(1_800_000_000, 0)

// authenticated 经认证过滤器得到 *identity.Identity：它只能这样构造（硬约束 2）。
func authenticated(t *testing.T, ch assertion.Channel, res *identity.Result) *identity.Identity {
	t.Helper()
	var got *identity.Identity
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) { return res, true, nil })
	identity.WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = identity.From(r.Context())
	}), auth, ch).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if got == nil {
		t.Fatalf("认证没有得到 Identity：%+v", res.User)
	}
	return got
}

func alice(t *testing.T) *identity.Identity {
	return authenticated(t, assertion.ChannelConsole, &identity.Result{
		User:       &user.DefaultInfo{Name: "matr:user:alice", UID: "u-alice", Groups: []string{"matr:authenticated", "matr:global:platform-admin"}},
		Credential: assertion.CredentialSession, SessionID: "s-1", CredentialID: "s-1",
	})
}

func mcpUser(t *testing.T) *identity.Identity {
	return authenticated(t, assertion.ChannelMCP, &identity.Result{
		User: &user.DefaultInfo{Name: "matr:user:bob", UID: "u-bob", Groups: []string{"matr:authenticated"},
			Extra: map[string][]string{assertion.ExtraMCPClient: {"claude-code"}, assertion.ExtraScope: {"read"}}},
		Credential: assertion.CredentialOIDC,
	})
}

type harness struct {
	issuer   *authserver.ClusterAssertions
	verifier *jws.Verifier
}

// newHarness 用同一个 assertion 环接签发方与 agent 的校验方，与单集群模式的组装一致
// （cmd/matr-apiserver/wire_clusterproxy.go、wire_agent_local.go）。
func newHarness(t *testing.T) *harness {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := jws.KeyID(string(authserver.KeyUseAssertion), key.Public())
	if err != nil {
		t.Fatal(err)
	}
	ring := &authserver.StaticSigningRing{KeyID: kid, Signer: key, Generated: testNow}
	keys, err := jws.NewStaticKeys(ring.PublicKeys())
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return testNow }
	return &harness{
		issuer:   &authserver.ClusterAssertions{Issuer: testIssuer, Signer: &jws.Issuer{Key: ring, Now: clock}},
		verifier: &jws.Verifier{Keys: keys, Issuer: testIssuer, Now: clock},
	}
}

// 签发方与 agent 的校验方对拍：签出来的断言 agent 收，主体、组、通道、凭据、jti 与 rth 都与已认证的
// 主体和请求一致（RFC 0001 §6.6）。
func TestIssueVerifyCrossCheck(t *testing.T) {
	h := newHarness(t)
	id := alice(t)
	ctx := requestid.With(context.Background(), "req-1")
	for i, v := range assertiontest.Vectors {
		b := v.Binding()
		s, err := h.issuer.IssueClusterAssertion(ctx, id, expand.Untrimmed(id), testCluster, b, authserver.IssueOptions{})
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		c, err := h.verifier.Verify(ctx, s.Token, testCluster, b)
		if err != nil {
			t.Fatalf("%s: agent 拒绝了网关签的断言：%v", v.Name, err)
		}
		wantJTI := fmt.Sprintf("req-1.%d", i+1)
		if c.Subject != id.Name() || c.UID != id.UID() || !slices.Equal(c.Groups, id.Groups()) ||
			c.Channel != assertion.ChannelConsole || c.Credential != assertion.CredentialSession || c.Scope != "" ||
			c.ID != wantJTI || s.ID != wantJTI || c.RequestID != "req-1" || c.RequestHash != v.WantHash ||
			c.Issuer != testIssuer || c.Audience != assertion.Audience(testCluster) || c.MCP != nil || c.MaxConnectionAge != 0 {
			t.Fatalf("%s: 声明与主体或请求不一致：%+v", v.Name, c)
		}
	}
}

// mcp 通道：scope 取自主体的附加信息，mcp 声明必带；agent 按 MCP 规格 13.5 的规则收下。
func TestIssueMCPChannel(t *testing.T) {
	h := newHarness(t)
	id := mcpUser(t)
	b := assertiontest.Vectors[0].Binding()
	mcp := &assertion.MCPClaims{Client: "claude-code", Tool: "matr.pods_list"}
	s, err := h.issuer.IssueClusterAssertion(context.Background(), id, expand.Untrimmed(id), testCluster, b,
		authserver.IssueOptions{MCP: mcp, RequestID: "rid", DownstreamID: "rid.7"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := h.verifier.Verify(context.Background(), s.Token, testCluster, b)
	if err != nil {
		t.Fatal(err)
	}
	if c.Channel != assertion.ChannelMCP || c.Credential != assertion.CredentialOIDC || c.Scope != "read" ||
		c.MCP == nil || *c.MCP != *mcp || c.ID != "rid.7" || c.RequestID != "rid" {
		t.Fatalf("mcp 断言的声明不对：%+v", c)
	}
	// 签发方拷贝 mcp 声明，调用方之后改它不影响已签的断言。
	mcp.Tool = "changed"
	if c.MCP.Tool != "matr.pods_list" {
		t.Fatal("mcp 声明不应与调用方共享")
	}
}

// 长连接：cmax 向上取整到秒，超过 24 小时或为负不签（长连接规格 W6）。
func TestIssueMaxConnectionAge(t *testing.T) {
	h := newHarness(t)
	id := alice(t)
	v := assertiontest.Vectors[3] // WebSocket exec
	for _, tc := range []struct {
		age  time.Duration
		want int64
		bad  bool
	}{
		{age: 0, want: 0},
		{age: 4 * time.Hour, want: 14400},
		{age: 60 * time.Minute, want: 3600},
		{age: 1500 * time.Millisecond, want: 2},
		{age: assertion.MaxConnectionAgeLimit, want: 86400},
		{age: assertion.MaxConnectionAgeLimit + time.Second, bad: true},
		{age: -time.Second, bad: true},
	} {
		s, err := h.issuer.IssueClusterAssertion(context.Background(), id, expand.Untrimmed(id), testCluster, v.Binding(),
			authserver.IssueOptions{MaxConnectionAge: tc.age})
		if tc.bad {
			if err == nil {
				t.Errorf("cmax %s 应拒绝签发", tc.age)
			}
			continue
		}
		if err != nil {
			t.Fatalf("cmax %s: %v", tc.age, err)
		}
		c, err := h.verifier.Verify(context.Background(), s.Token, testCluster, v.Binding())
		if err != nil || c.MaxConnectionAge != tc.want {
			t.Fatalf("cmax %s：得到 %v、%v，期望 %d", tc.age, c, err, tc.want)
		}
	}
}

// 签发方拒绝的情形：没有已认证主体、主体与组对不上（硬约束 2，RFC 0001 §5.2“测试”）、没有集群 ID
// （硬约束 3）、mcp 声明与通道不符、mcp 客户端与主体的附加信息不符（MCP 规格 13.7）、请求 ID 不成对、
// 附加信息里的 scope 不止一个、组不带平台前缀。组按别的目标裁剪的情形由 expand 的 TestForCluster 覆盖
// （带目标的 TargetGroups 只能在 expand 里构造，P2.8 补上裁剪后在这里加一行）。
func TestIssueRejects(t *testing.T) {
	h := newHarness(t)
	a, m := alice(t), mcpUser(t)
	b := assertiontest.Vectors[0].Binding()
	mcp := &assertion.MCPClaims{Client: "c", Tool: "t"}
	twoScopes := authenticated(t, assertion.ChannelConsole, &identity.Result{
		User:       &user.DefaultInfo{Name: "matr:user:carol", UID: "u-c", Extra: map[string][]string{assertion.ExtraScope: {"read", "write"}}},
		Credential: assertion.CredentialPAT,
	})
	twoClients := authenticated(t, assertion.ChannelMCP, &identity.Result{
		User: &user.DefaultInfo{Name: "matr:user:bob", UID: "u-bob", Groups: []string{"matr:authenticated"},
			Extra: map[string][]string{assertion.ExtraMCPClient: {"claude-code", "other"}, assertion.ExtraScope: {"read"}}},
		Credential: assertion.CredentialOIDC,
	})
	foreignGroup := authenticated(t, assertion.ChannelConsole, &identity.Result{
		User:       &user.DefaultInfo{Name: "matr:user:dave", UID: "u-d", Groups: []string{"admins"}},
		Credential: assertion.CredentialSession,
	})
	cases := []struct {
		name     string
		subject  *identity.Identity
		groups   expand.TargetGroups
		audience assertion.ClusterID
		opts     authserver.IssueOptions
	}{
		{name: "没有主体", subject: nil, groups: expand.Untrimmed(a), audience: testCluster},
		{name: "组的零值", subject: a, groups: expand.TargetGroups{}, audience: testCluster},
		{name: "别人的组", subject: a, groups: expand.Untrimmed(m), audience: testCluster},
		{name: "没有集群 ID", subject: a, groups: expand.Untrimmed(a), audience: ""},
		{name: "console 带 mcp 声明", subject: a, groups: expand.Untrimmed(a), audience: testCluster, opts: authserver.IssueOptions{MCP: mcp}},
		{name: "mcp 没有 mcp 声明", subject: m, groups: expand.Untrimmed(m), audience: testCluster},
		{name: "mcp 声明缺工具", subject: m, groups: expand.Untrimmed(m), audience: testCluster, opts: authserver.IssueOptions{MCP: &assertion.MCPClaims{Client: "claude-code"}}},
		{name: "mcp 客户端与令牌的 client_id 不符", subject: m, groups: expand.Untrimmed(m), audience: testCluster, opts: authserver.IssueOptions{MCP: mcp}},
		{name: "mcp 客户端的附加信息有两个值", subject: twoClients, groups: expand.Untrimmed(twoClients), audience: testCluster,
			opts: authserver.IssueOptions{MCP: &assertion.MCPClaims{Client: "claude-code", Tool: "t"}}},
		{name: "只给入口请求 ID", subject: a, groups: expand.Untrimmed(a), audience: testCluster, opts: authserver.IssueOptions{RequestID: "r"}},
		{name: "只给下游请求 ID", subject: a, groups: expand.Untrimmed(a), audience: testCluster, opts: authserver.IssueOptions{DownstreamID: "r.1"}},
		{name: "下游 ID 不属于入口 ID", subject: a, groups: expand.Untrimmed(a), audience: testCluster, opts: authserver.IssueOptions{RequestID: "r", DownstreamID: "x.1"}},
		{name: "下游 ID 没有序号", subject: a, groups: expand.Untrimmed(a), audience: testCluster, opts: authserver.IssueOptions{RequestID: "r", DownstreamID: "r."}},
		{name: "两个 scope", subject: twoScopes, groups: expand.Untrimmed(twoScopes), audience: testCluster},
		{name: "组不带平台前缀", subject: foreignGroup, groups: expand.Untrimmed(foreignGroup), audience: testCluster},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.issuer.IssueClusterAssertion(context.Background(), tc.subject, tc.groups, tc.audience, b, tc.opts); err == nil {
				t.Fatal("应拒绝签发")
			}
		})
	}
}

// 签出的断言超过 --assertion-max-bytes 时返回 ErrAssertionTooLarge（决定 K-4）；默认上限 64 KiB。
func TestIssueTooLarge(t *testing.T) {
	h := newHarness(t)
	b := assertiontest.Vectors[0].Binding()
	many := []string{"matr:authenticated"}
	for i := range 2000 {
		many = append(many, fmt.Sprintf("matr:project:workspace-%04d:project-%04d:developer", i, i))
	}
	big := authenticated(t, assertion.ChannelConsole, &identity.Result{
		User: &user.DefaultInfo{Name: "matr:user:erin", UID: "u-e", Groups: many}, Credential: assertion.CredentialSession,
	})
	_, err := h.issuer.IssueClusterAssertion(context.Background(), big, expand.Untrimmed(big), testCluster, b, authserver.IssueOptions{})
	if !errors.Is(err, authserver.ErrAssertionTooLarge) {
		t.Fatalf("2000 个组应超过默认的 64 KiB，得到 %v", err)
	}
	// 调用方取得出组数与上限，写进 403 的说明（租户规格 §11.3、§11.4）。
	var tooLarge *authserver.AssertionTooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Groups != len(many) || tooLarge.Limit != assertion.DefaultMaxBytes ||
		tooLarge.Bytes <= tooLarge.Limit || !strings.Contains(err.Error(), "2001 groups") {
		t.Fatalf("断言过大的错误应带组数、字节数与上限：%#v（%v）", tooLarge, err)
	}
	a := alice(t)
	h.issuer.MaxBytes = 512
	if _, err := h.issuer.IssueClusterAssertion(context.Background(), a, expand.Untrimmed(a), testCluster, b, authserver.IssueOptions{}); !errors.Is(err, authserver.ErrAssertionTooLarge) {
		t.Fatalf("上限 512 字节时应拒绝，得到 %v", err)
	}
	h.issuer.MaxBytes = 4096
	s, err := h.issuer.IssueClusterAssertion(context.Background(), a, expand.Untrimmed(a), testCluster, b, authserver.IssueOptions{})
	if err != nil || len(s.Token) > 4096 || !strings.HasPrefix(s.Token, "ey") {
		t.Fatalf("上限 4096 字节时应能签出普通断言：%d 字节，%v", len(s.Token), err)
	}
}
