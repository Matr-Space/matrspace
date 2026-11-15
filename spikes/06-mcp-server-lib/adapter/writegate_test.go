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
	cases := []struct {
		method, url string
		ctx         context.Context
		want        error
	}{
		{"GET", "/api/v1/namespaces/a/pods", context.Background(), nil},
		{"GET", "/k8s/api/v1/namespaces/a/pods?watch=true", context.Background(), nil},
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", context.Background(), nil},
		{"POST", "/api/v1/namespaces/a/pods?dryRun=All", context.Background(), nil},
		{"DELETE", "/api/v1/namespaces/a/pods/p", context.Background(), ErrWriteNotConfirmed},
		{"POST", "/api/v1/namespaces/a/pods", context.Background(), ErrWriteNotConfirmed},
		{"PATCH", "/apis/apps/v1/namespaces/a/deployments/d", context.Background(), ErrWriteNotConfirmed},
		{"PUT", "/apis/apps/v1/namespaces/a/deployments/d/scale", context.Background(), ErrWriteNotConfirmed},
		{"POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", context.Background(), ErrWriteNotConfirmed},
		{"DELETE", "/api/v1/namespaces/a/pods/p", confirmed, nil},
		{"GET", "/api/v1/namespaces/a/pods/p/exec?command=id", confirmed, ErrSubresourceDenied},
		{"POST", "/api/v1/namespaces/a/pods/p/attach", confirmed, ErrSubresourceDenied},
		{"POST", "/api/v1/namespaces/a/pods/p/portforward", confirmed, ErrSubresourceDenied},
		{"GET", "/api/v1/nodes/n1/proxy/logs", context.Background(), ErrSubresourceDenied},
		{"GET", "/api/v1/namespaces/a/services/s/proxy/", context.Background(), ErrSubresourceDenied},
		{"POST", "/api/v1/namespaces/a/serviceaccounts/sa/token", confirmed, ErrSubresourceDenied},
		{"GET", "/api/v1/namespaces/a/pods/p/log", context.Background(), nil},
	}
	for _, c := range cases {
		next := &okRT{}
		g := &writeGate{next: next, stats: &GateStats{}}
		req := httptest.NewRequestWithContext(c.ctx, c.method, "http://h"+c.url, nil)
		_, err := g.RoundTrip(req)
		if !errors.Is(err, c.want) && !(c.want == nil && err == nil) {
			t.Errorf("%s %s: err=%v want %v", c.method, c.url, err, c.want)
		}
		if (c.want == nil) != (next.n == 1) {
			t.Errorf("%s %s: forwarded=%d", c.method, c.url, next.n)
		}
	}
}
