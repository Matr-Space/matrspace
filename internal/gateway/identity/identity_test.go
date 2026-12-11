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

package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
)

func TestFromWithoutAuthentication(t *testing.T) {
	if _, ok := From(context.Background()); ok {
		t.Fatal("没有经过认证过滤器的上下文里不应有 Identity")
	}
}

func TestWithAuthentication(t *testing.T) {
	groups := []string{"matr:authenticated"}
	auth := AuthenticatorFunc(func(r *http.Request) (*Result, bool, error) {
		if r.Header.Get("Authorization") != "Bearer good" {
			return nil, false, nil
		}
		return &Result{
			User:       &user.DefaultInfo{Name: assertion.Prefix + "user:alice", UID: "u-1", Groups: groups},
			Credential: assertion.CredentialPAT,
		}, true, nil
	})

	var got *Identity
	h := WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = From(r.Context())
	}), auth, assertion.ChannelConsole)

	// 认证失败：401，处理器不被调用。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/apis/", nil))
	if rec.Code != http.StatusUnauthorized || got != nil {
		t.Fatalf("没有凭据时应返回 401 且不调用处理器，得到 %d，%v", rec.Code, got)
	}

	// 认证成功：上下文里有 Identity，通道取自挂载端点。
	req := httptest.NewRequest(http.MethodGet, "/apis/", nil)
	req.Header.Set("Authorization", "Bearer good")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got == nil {
		t.Fatal("认证成功后上下文里应有 Identity")
	}
	if got.Name() != "matr:user:alice" || got.UID() != "u-1" || got.Channel() != assertion.ChannelConsole ||
		got.Credential() != assertion.CredentialPAT || got.AuthTime().IsZero() {
		t.Fatalf("Identity 内容不对：%+v", got)
	}

	// Identity 持有副本：改动验证器给出的切片不影响它，改动它返回的切片也不影响它自己。
	groups[0] = "system:masters"
	g := got.Groups()
	g[0] = "tampered"
	if got.Groups()[0] != "matr:authenticated" {
		t.Fatalf("Identity 的组被外部改动：%v", got.Groups())
	}
}

func TestWithAuthenticationError(t *testing.T) {
	auth := AuthenticatorFunc(func(*http.Request) (*Result, bool, error) {
		return nil, false, errors.New("boom")
	})
	called := false
	h := WithAuthentication(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }), auth, assertion.ChannelMCP)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("验证器出错时应返回 401 且不调用处理器，得到 %d，called=%v", rec.Code, called)
	}
}

// 会话 ID 与凭据标识从验证器的结果原样带进 Identity（长连接规格 W6；决定 K-11）。
func TestSessionAndCredentialID(t *testing.T) {
	auth := AuthenticatorFunc(func(*http.Request) (*Result, bool, error) {
		return &Result{
			User:       &user.DefaultInfo{Name: "matr:user:alice", UID: "u-1"},
			Credential: assertion.CredentialSession, SessionID: "s-1", CredentialID: "s-1",
		}, true, nil
	})
	var got *Identity
	h := WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = From(r.Context())
	}), auth, assertion.ChannelConsole)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/apis/", nil))
	if got == nil || got.SessionID() != "s-1" || got.CredentialID() != "s-1" {
		t.Fatalf("会话 ID 与凭据标识没有带进 Identity：%+v", got)
	}
}

// WithAuthenticationOptions：认证状态不可用时 503（不是 401）；没有凭据与凭据无效分别交给挑战；
// 不给挑战时与 WithAuthentication 一样写 Status 形式的 401（MCP 规格 11.3）。
func TestWithAuthenticationOptions(t *testing.T) {
	alice := &Result{User: &user.DefaultInfo{Name: "matr:user:alice", UID: "u-1"}, Credential: assertion.CredentialOIDC}
	system := &Result{User: &user.DefaultInfo{Name: "matr:user:alice", Groups: []string{"system:masters"}}, Credential: assertion.CredentialOIDC}
	cases := []struct {
		name       string
		res        *Result
		ok         bool
		err        error
		wantCode   int
		wantReason ChallengeReason
		wantCalled bool
	}{
		{name: "成功", res: alice, ok: true, wantCode: http.StatusOK, wantCalled: true},
		{name: "没有凭据", wantCode: http.StatusUnauthorized, wantReason: ChallengeMissing},
		{name: "ok 但没有结果", ok: true, wantCode: http.StatusUnauthorized, wantReason: ChallengeMissing},
		{name: "凭据无效", err: errors.New("token expired"), wantCode: http.StatusUnauthorized, wantReason: ChallengeInvalid},
		{name: "system: 组", res: system, ok: true, wantCode: http.StatusUnauthorized, wantReason: ChallengeInvalid},
		{name: "撤销缓存不新鲜", err: fmt.Errorf("%w: revocation cache stale", ErrUnavailable), wantCode: http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		for _, withChallenge := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/挑战=%v", tc.name, withChallenge), func(t *testing.T) {
				auth := AuthenticatorFunc(func(*http.Request) (*Result, bool, error) { return tc.res, tc.ok, tc.err })
				var o Options
				reason := ChallengeReason(-1)
				if withChallenge {
					o.Challenge = func(w http.ResponseWriter, _ *http.Request, r ChallengeReason) {
						reason = r
						w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="x"`)
						w.WriteHeader(http.StatusUnauthorized)
					}
				}
				called := false
				h := WithAuthenticationOptions(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					id, _ := From(r.Context())
					called = id != nil && id.Channel() == assertion.ChannelMCP
					w.WriteHeader(http.StatusOK)
				}), auth, assertion.ChannelMCP, o)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
				if rec.Code != tc.wantCode || called != tc.wantCalled {
					t.Fatalf("状态 %d、处理器被调用 %v；期望 %d、%v", rec.Code, called, tc.wantCode, tc.wantCalled)
				}
				switch {
				case tc.wantCode == http.StatusServiceUnavailable:
					if rec.Header().Get("Retry-After") != "5" || reason != -1 {
						t.Fatalf("503 应带 Retry-After: 5 且不走挑战，得到 %q、%v", rec.Header().Get("Retry-After"), reason)
					}
				case tc.wantCode == http.StatusUnauthorized && withChallenge:
					if reason != tc.wantReason || rec.Header().Get("WWW-Authenticate") == "" {
						t.Fatalf("挑战原因 %v，期望 %v", reason, tc.wantReason)
					}
				case tc.wantCode == http.StatusUnauthorized:
					if !strings.Contains(rec.Body.String(), `"reason":"Unauthorized"`) {
						t.Fatalf("不给挑战时应写 Status 形式的 401：%s", rec.Body.String())
					}
				}
			})
		}
	}
}
