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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type okRT struct{ n int }

func (o *okRT) RoundTrip(*http.Request) (*http.Response, error) {
	o.n++
	return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
}

func TestWriteGate(t *testing.T) {
	confirmed := withConfirmed(context.Background(), confirmation{Tool: "x"})
	bg := context.Background()
	cases := []struct {
		prefix, method, url string
		ctx                 context.Context
		want                error
	}{
		{"", "GET", "/api/v1/namespaces/a/pods", bg, nil},
		{"/k8s", "GET", "/k8s/api/v1/namespaces/a/pods?watch=true", bg, nil},
		{"", "POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", bg, nil},
		{"", "POST", "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews", bg, nil},
		{"", "POST", "/apis/authentication.k8s.io/v1/selfsubjectreviews", bg, nil},
		{"/k8s", "POST", "/k8s/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", bg, nil},
		{"", "POST", "/api/v1/namespaces/a/pods?dryRun=All", bg, nil},
		{"", "DELETE", "/api/v1/namespaces/a/pods/p", bg, ErrWriteNotConfirmed},
		{"", "POST", "/api/v1/namespaces/a/pods", bg, ErrWriteNotConfirmed},
		{"", "PATCH", "/apis/apps/v1/namespaces/a/deployments/d", bg, ErrWriteNotConfirmed},
		{"", "PUT", "/apis/apps/v1/namespaces/a/deployments/d/scale", bg, ErrWriteNotConfirmed},
		{"", "POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", bg, ErrWriteNotConfirmed},
		// 复核 r06-01：对象名恰好是自查类资源名的写请求，路径以同样的后缀结尾，必须仍按写处理。
		{"", "PATCH", "/api/v1/namespaces/a/pods/selfsubjectaccessreviews", bg, ErrWriteNotConfirmed},
		{"", "DELETE", "/api/v1/namespaces/a/pods/selfsubjectaccessreviews", bg, ErrWriteNotConfirmed},
		{"/k8s", "PATCH", "/k8s/api/v1/namespaces/a/pods/selfsubjectaccessreviews?fieldManager=x", bg, ErrWriteNotConfirmed},
		{"", "PUT", "/api/v1/namespaces/a/configmaps/selfsubjectrulesreviews", bg, ErrWriteNotConfirmed},
		{"", "DELETE", "/api/v1/namespaces/a/configmaps/selfsubjectreviews/", bg, ErrWriteNotConfirmed},
		{"", "POST", "/api/v1/namespaces/selfsubjectaccessreviews", bg, ErrWriteNotConfirmed},
		{"", "POST", "/apis/example.com/v1/selfsubjectaccessreviews", bg, ErrWriteNotConfirmed},
		{"", "POST", "/apis/authorization.k8s.io/v1/namespaces/a/selfsubjectaccessreviews", bg, ErrWriteNotConfirmed},
		{"", "DELETE", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", bg, ErrWriteNotConfirmed},
		{"", "PATCH", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews/x", bg, ErrWriteNotConfirmed},
		{"", "POST", "/api/v1/namespaces/a/pods?dryRun=All&dryRun=x", bg, ErrWriteNotConfirmed},
		{"", "OPTIONS", "/api/v1/namespaces/a/pods", bg, ErrWriteNotConfirmed},
		{"", "POST", "/version", bg, ErrWriteNotConfirmed},
		{"", "DELETE", "/api/v1/namespaces/a/pods/p", confirmed, nil},
		{"", "GET", "/api/v1/namespaces/a/pods/p/exec?command=id", confirmed, ErrSubresourceDenied},
		{"", "POST", "/api/v1/namespaces/a/pods/p/attach", confirmed, ErrSubresourceDenied},
		{"", "POST", "/api/v1/namespaces/a/pods/p/portforward", confirmed, ErrSubresourceDenied},
		{"", "GET", "/api/v1/namespaces/a/pods/p/proxy/", confirmed, ErrSubresourceDenied},
		{"", "GET", "/api/v1/nodes/n1/proxy/logs", bg, ErrSubresourceDenied},
		{"/k8s", "GET", "/k8s/api/v1/nodes/n1/proxy/stats/summary", bg, ErrSubresourceDenied},
		{"", "GET", "/api/v1/namespaces/a/services/s/proxy/", bg, ErrSubresourceDenied},
		{"", "GET", "/api/v1/proxy/namespaces/a/pods/p", bg, ErrSubresourceDenied},
		{"", "POST", "/api/v1/namespaces/a/serviceaccounts/sa/token", confirmed, ErrSubresourceDenied},
		{"", "GET", "/api/v1/namespaces/a/pods/p/log", bg, nil},
		// 路径不在目标前缀之下：读写都拒绝。
		{"/k8s", "GET", "/api/v1/namespaces/a/pods", bg, ErrUnparsablePath},
		{"/k8s", "GET", "/k8sx/api/v1/namespaces/a/pods", bg, ErrUnparsablePath},
	}
	for _, c := range cases {
		next := &okRT{}
		g := &writeGate{next: next, stats: &GateStats{}, prefix: c.prefix}
		req := httptest.NewRequestWithContext(c.ctx, c.method, "http://h"+c.url, nil)
		_, err := g.RoundTrip(req)
		if !errors.Is(err, c.want) && !(c.want == nil && err == nil) {
			t.Errorf("%s %s (prefix %q): err=%v want %v", c.method, c.url, c.prefix, err, c.want)
		}
		if (c.want == nil) != (next.n == 1) {
			t.Errorf("%s %s: forwarded=%d", c.method, c.url, next.n)
		}
	}
	t.Logf("writeGate 分类用例 %d 个", len(cases))
}
