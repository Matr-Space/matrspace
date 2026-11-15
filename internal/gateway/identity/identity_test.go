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
	"net/http"
	"net/http/httptest"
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
