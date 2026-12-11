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

package impersonation

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-logr/logr"

	"matrspace.com/matrspace/internal/assertion"
)

// acceptAll 接受任何断言，只用来测断言之后的判定。
type acceptAll struct{}

func (acceptAll) Verify(context.Context, string, assertion.ClusterID, assertion.RequestBinding) (*assertion.Claims, error) {
	return &assertion.Claims{ID: "rid.1", Subject: "matr:user:alice", Channel: assertion.ChannelConsole,
		Credential: assertion.CredentialSession}, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestHubRejectsPlatformGroups：hub 自己的成员路径上平台 API 组一律 403（RFC 0001 §9.5），含发现请求与
// 大小写、多一层编码的变体；其余组照常转发，转发的路径不变。判定改用 internal/requestinfo（计划 P0.3）。
func TestHubRejectsPlatformGroups(t *testing.T) {
	cases := []struct {
		target    string
		isHub     bool
		forbidden bool
	}{
		{"/apis/iam.matrspace.com/v1alpha1/users", true, true},
		{"/apis/iam.matrspace.com/v1alpha1/users?watch=1", true, true},
		{"/apis/iam.matrspace.com/v1alpha1", true, true},
		{"/apis/iam.matrspace.com", true, true},
		{"/apis/IAM.MatrSpace.com/v1alpha1/users", true, true},
		{"/apis/matrspace.com/v1/things", true, true},
		{"/apis/cluster.matrspace.com/v1alpha1/watch", true, true},
		{"/apis/iam.matrspace%252Ecom/v1alpha1/users", true, true},
		{"/apis/apps/v1/namespaces/a/deployments", true, false},
		{"/apis/xmatrspace.com/v1/things", true, false},
		{"/api/v1/namespaces", true, false},
		{"/apis/iam.matrspace.com/v1alpha1/users", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			var forwarded *url.URL
			p := &Proxy{
				ClusterID: "c-hub",
				IsHub:     tc.isHub,
				Verifier:  acceptAll{},
				APIServer: &url.URL{Scheme: "https", Host: "apiserver"},
				Transports: map[assertion.Channel]http.RoundTripper{
					assertion.ChannelConsole: roundTripFunc(func(r *http.Request) (*http.Response, error) {
						forwarded = r.URL
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
					}),
				},
				Log: logr.Discard(),
			}
			req := httptest.NewRequest(http.MethodGet, "/k8s"+tc.target, nil)
			req.Header.Set(assertion.Header, "signed")
			req.Header.Set("Audit-ID", "rid.1")
			rec := httptest.NewRecorder()
			p.Handler().ServeHTTP(rec, req)

			if tc.forbidden {
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "served under /apis") || forwarded != nil {
					t.Fatalf("期望 403 且不转发，得到 %d %s（转发 %v）", rec.Code, rec.Body.String(), forwarded)
				}
				return
			}
			if rec.Code != http.StatusOK || forwarded == nil {
				t.Fatalf("期望转发，得到 %d %s", rec.Code, rec.Body.String())
			}
			if got := forwarded.RequestURI(); got != tc.target {
				t.Fatalf("转发的目标 = %q，期望 %q", got, tc.target)
			}
		})
	}
}
