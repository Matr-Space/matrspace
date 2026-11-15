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

package assertion_test

import (
	"errors"
	"testing"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
)

func TestGoldenVectors(t *testing.T) {
	for _, v := range assertiontest.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			target, err := assertion.Target(v.RequestURI)
			if err != nil || target != v.WantTarget {
				t.Fatalf("Target(%q) = %q, %v；期望 %q", v.RequestURI, target, err, v.WantTarget)
			}
			if got := v.Binding().Hash(); got != v.WantHash {
				t.Fatalf("rth = %s；期望 %s", got, v.WantHash)
			}
		})
	}
}

func TestHashBindsEveryField(t *testing.T) {
	base := assertion.RequestBinding{Method: "POST", ContentType: "application/json", Target: "/api/v1/x", BodySHA256: assertion.BodyDigest([]byte("a"))}
	for name, b := range map[string]assertion.RequestBinding{
		"方法":           {Method: "PUT", ContentType: base.ContentType, Target: base.Target, BodySHA256: base.BodySHA256},
		"Content-Type": {Method: base.Method, ContentType: "application/yaml", Target: base.Target, BodySHA256: base.BodySHA256},
		"请求目标":         {Method: base.Method, ContentType: base.ContentType, Target: "/api/v1/y", BodySHA256: base.BodySHA256},
		"请求体":          {Method: base.Method, ContentType: base.ContentType, Target: base.Target, BodySHA256: assertion.BodyDigest([]byte("b"))},
	} {
		if b.Hash() == base.Hash() {
			t.Errorf("改了%s，rth 不应相同", name)
		}
	}
	// 没有请求体与空请求体等价（RFC 0001 §6.6：没有请求体时取空串的摘要）。
	noBody := assertion.RequestBinding{Method: "GET", Target: "/api"}
	emptyBody := assertion.RequestBinding{Method: "GET", Target: "/api", BodySHA256: assertion.BodyDigest(nil)}
	if noBody.Hash() != emptyBody.Hash() {
		t.Fatal("没有请求体时应按空串的摘要计算")
	}
}

func TestTargetRejectsOtherPaths(t *testing.T) {
	for _, uri := range []string{"/healthz", "/k8sx/api", "/query/v2/pods", "/clusters/a/api/v1/pods", ""} {
		if _, err := assertion.Target(uri); !errors.Is(err, assertion.ErrNotEndpointTarget) {
			t.Errorf("Target(%q) 应返回 ErrNotEndpointTarget，得到 %v", uri, err)
		}
	}
	// 编码形式原样保留，不解码。
	got, err := assertion.Target("/k8s/api/v1/namespaces/a%2Fb/pods")
	if err != nil || got != "/api/v1/namespaces/a%2Fb/pods" {
		t.Fatalf("应保留原始编码，得到 %q, %v", got, err)
	}
}

func TestAudience(t *testing.T) {
	if got := assertion.Audience("0d6b1c5e-2f0a-4c7e-9a51-6d1f0b7c3e42"); got != "matr:cluster:0d6b1c5e-2f0a-4c7e-9a51-6d1f0b7c3e42" {
		t.Fatalf("受众格式不对：%s", got)
	}
}
