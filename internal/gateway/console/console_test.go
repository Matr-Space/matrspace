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

package console

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assets(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":                  "<!doctype html><div id=root></div>",
		"mf-manifest.json":            "{}",
		"static/js/index.abc123.js":   "console.log(1)",
		"static/css/async/2.d4e5.css": "body{}",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestNewRequiresAssets(t *testing.T) {
	if _, err := New(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("目录不存在时应当报错")
	}
	if _, err := New(t.TempDir()); err == nil {
		t.Fatal("没有 index.html 时应当报错")
	}
}

func TestServesUnderPrefix(t *testing.T) {
	h, err := New(assets(t))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		target   string
		code     int
		cache    string
		bodyHas  string
		location string
	}{
		{target: "/", code: http.StatusFound, location: Prefix},
		{target: "/console", code: http.StatusFound, location: Prefix},
		{target: "/console/", code: http.StatusOK, cache: cacheNone, bodyHas: "id=root"},
		// 前端路由的深链接回退到 index.html。
		{target: "/console/clusters/prod-1", code: http.StatusOK, cache: cacheNone, bodyHas: "id=root"},
		{target: "/console/static/js/index.abc123.js", code: http.StatusOK, cache: cacheImmutable, bodyHas: "console.log"},
		{target: "/console/mf-manifest.json", code: http.StatusOK, cache: cacheNone},
		// 带哈希的资源不存在时 404，不回退到页面。
		{target: "/console/static/js/missing.js", code: http.StatusNotFound},
		// 前缀之外的路径不回退到 index.html。
		{target: "/clusters", code: http.StatusNotFound},
		{target: "/healthz", code: http.StatusNotFound},
		// .. 不会越出构建产物目录：清理后是一个前端路由，回退到 index.html。
		{target: "/console/../../etc/passwd", code: http.StatusOK, bodyHas: "id=root"},
	}
	for _, tc := range cases {
		rec := serve(h, http.MethodGet, tc.target)
		if rec.Code != tc.code {
			t.Errorf("%s = %d，期望 %d", tc.target, rec.Code, tc.code)
			continue
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s 缺少 nosniff：%q", tc.target, got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
			t.Errorf("%s 的 CSP = %q", tc.target, got)
		}
		if tc.cache != "" && rec.Header().Get("Cache-Control") != tc.cache {
			t.Errorf("%s 的 Cache-Control = %q，期望 %q", tc.target, rec.Header().Get("Cache-Control"), tc.cache)
		}
		if tc.bodyHas != "" && !strings.Contains(rec.Body.String(), tc.bodyHas) {
			t.Errorf("%s 的响应体不对：%q", tc.target, rec.Body.String())
		}
		if tc.location != "" && rec.Header().Get("Location") != tc.location {
			t.Errorf("%s 应重定向到 %s，得到 %q", tc.target, tc.location, rec.Header().Get("Location"))
		}
	}
}

func TestRejectsNonGet(t *testing.T) {
	h, err := New(assets(t))
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, http.MethodPost, "/console/"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 应返回 405，得到 %d", rec.Code)
	}
}
