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

package requestinfo_test

import (
	"net/url"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/requestinfo"
)

// 改用 requestinfo 之前，hub 代理与 agent 各自用字符串切分做的判定，原样保留在这里，用来证明计划
// P0.3 的替换是纯重构：hub 代理的放行与拒绝不变；agent 的拒绝只会更多（失败即拒）、不会更少。

// legacyHubAPIGroup 是 internal/gateway/hubproxy 原来的 apiGroup。
func legacyHubAPIGroup(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/apis/")
	if !ok {
		return "", false
	}
	group, _, _ := strings.Cut(rest, "/")
	return group, group != ""
}

// legacyAgentIsPlatformGroupPath 是 internal/agent/impersonation 原来的 isPlatformGroupPath。
func legacyAgentIsPlatformGroupPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/apis/")
	if !ok {
		return false
	}
	group, _, _ := strings.Cut(rest, "/")
	group, _ = url.PathUnescape(group)
	return strings.HasSuffix(strings.ToLower(group), ".matrspace.com") || strings.EqualFold(group, "matrspace.com")
}

// FuzzReplacedCallSites 对照替换前后的判定。
func FuzzReplacedCallSites(f *testing.F) {
	for _, tc := range corpus {
		f.Add(tc.method, tc.target)
	}
	for _, target := range []string{
		"/apis/iam.matrspace.com", "/apis/iam.matrspace.com/", "/apis/", "/apis//iam.matrspace.com/v1/x",
		"/apis/iam.matrspace.com/v1alpha1/watch", "/apis/IAM.matrspace.com/v1/x", "/apis/matrspace.com",
		"/apis/iam.matrspace%252Ecom/v1/x", "/apis/iam%zz.matrspace.com/v1/x", "//evil/apis/iam.matrspace.com/v1/x",
		"/apis/iam.matrspace.com%2Fv1alpha1/users", "/apis/a%3Fb/v1/x?watch=1",
	} {
		f.Add("GET", target)
	}
	f.Fuzz(func(t *testing.T, method, target string) {
		// hub 代理：处理器挂在 /apis/ 下，r.URL 由 net/http 按 ParseRequestURI 解析；放行当且仅当组在
		// 白名单里，白名单里没有空串，所以比较“组非空时的组”即可。
		if r, err := url.ParseRequestURI(target); err == nil && strings.HasPrefix(r.Path, "/apis/") {
			wantGroup, wantOK := legacyHubAPIGroup(r.Path)
			info, _ := requestinfo.Parse(method, r.RequestURI())
			group, ok := requestinfo.APIGroup(info)
			gotOK := ok && group != ""
			if gotOK != wantOK || (wantOK && group != wantGroup) {
				t.Fatalf("hub 代理 %q：原来 (%q, %v)，现在 (%q, %v)", r.Path, wantGroup, wantOK, group, ok)
			}
		}
		// agent：u 由 url.Parse(target) 得出（原样保留的写法），原来拒绝的现在必须仍然拒绝
		// （IsPlatformGroup 为真，或解析不出任何结果而回 400）。
		if !strings.HasPrefix(target, "/") {
			return
		}
		u, err := url.Parse(target)
		if err != nil || !legacyAgentIsPlatformGroupPath(u.Path) {
			return
		}
		info, _ := requestinfo.Parse(method, u.RequestURI())
		if info != nil && !requestinfo.IsPlatformGroup(info) {
			t.Fatalf("agent %q：原来拒绝，现在放行（%+v）", u.Path, info)
		}
	})
}
