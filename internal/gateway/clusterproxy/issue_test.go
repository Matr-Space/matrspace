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

package clusterproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/authz/expand"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/scheme"
	"matrspace.com/matrspace/internal/tunnel"
)

type issuerFunc func(ctx context.Context, subject *identity.Identity, groups expand.TargetGroups,
	audience assertion.ClusterID, binding assertion.RequestBinding, o authserver.IssueOptions) (assertion.Signed, error)

func (f issuerFunc) IssueClusterAssertion(ctx context.Context, subject *identity.Identity, groups expand.TargetGroups,
	audience assertion.ClusterID, binding assertion.RequestBinding, o authserver.IssueOptions) (assertion.Signed, error) {
	return f(ctx, subject, groups, audience, binding, o)
}

type noDialer struct{}

func (noDialer) Dial(context.Context, assertion.ClusterID) (net.Conn, error) {
	return nil, fmt.Errorf("%w: test", tunnel.ErrNoSession)
}

// 集群代理签断言时传的是本请求主体自己的组（P2.8 之前不裁剪）与解析出的集群 ID；断言过大时以 403
// 拒绝、不发往集群（决定 K-4），其余签发错误是 500。
func TestClusterProxyIssuesForTheAuthenticatedSubject(t *testing.T) {
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "8a7c7f0e-0d5c-4c55-9d1e-3b3f0c6a2b10"
	clusters := fake.NewClientBuilder().WithScheme(s).WithObjects(&clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "host"},
		Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub, ClusterID: cid},
	}).Build()

	for _, tc := range []struct {
		name     string
		err      error
		wantCode int
		wantMsg  string
	}{
		{name: "断言过大", err: fmt.Errorf("issue: %w", &authserver.AssertionTooLargeError{Groups: 1800, Bytes: 70000, Limit: 65536}),
			wantCode: http.StatusForbidden, wantMsg: `request would carry 1800 platform groups for cluster \"host\" (limit 65536 bytes of cluster assertion); ask an administrator`},
		{name: "断言过大、没有数目", err: fmt.Errorf("%w: 70000 bytes", authserver.ErrAssertionTooLarge), wantCode: http.StatusForbidden, wantMsg: "too many platform groups"},
		{name: "其他签发错误", err: errors.New("boom"), wantCode: http.StatusInternalServerError, wantMsg: "cannot issue cluster assertion"},
		{name: "签发成功、集群未连接", wantCode: http.StatusServiceUnavailable, wantMsg: "not connected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var checked bool
			issuer := issuerFunc(func(_ context.Context, subject *identity.Identity, groups expand.TargetGroups,
				audience assertion.ClusterID, binding assertion.RequestBinding, o authserver.IssueOptions) (assertion.Signed, error) {
				checked = groups.Of(subject) && audience == cid && o == (authserver.IssueOptions{}) &&
					binding.Target == "/api/v1/namespaces?limit=5"
				if tc.err != nil {
					return assertion.Signed{}, tc.err
				}
				return assertion.Signed{Token: "t", ID: "r.1"}, nil
			})
			h := New(Options{Clusters: clusters, Assertions: issuer, Dialer: noDialer{}, Log: logr.Discard()})
			mux := http.NewServeMux()
			mux.Handle("/clusters/{name}/", h)
			auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
				return &identity.Result{User: &user.DefaultInfo{Name: "matr:user:alice", UID: "u-1", Groups: []string{"matr:authenticated"}},
					Credential: assertion.CredentialSession}, true, nil
			})
			rec := httptest.NewRecorder()
			identity.WithAuthentication(mux, auth, assertion.ChannelConsole).
				ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/clusters/host/api/v1/namespaces?limit=5", nil))
			if !checked {
				t.Fatal("签发方没有收到本请求主体的组、集群 ID 与请求目标")
			}
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantMsg) {
				t.Fatalf("= %d：%s；期望 %d、含 %q", rec.Code, rec.Body.String(), tc.wantCode, tc.wantMsg)
			}
		})
	}
}
