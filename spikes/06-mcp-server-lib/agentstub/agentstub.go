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

// Package agentstub 是成员集群 agent 的 /k8s 端点的最小替身：校验断言与请求绑定，删掉断言头，
// 以 agent 自己的凭据加 Impersonate-* 转发给本集群的 kube-apiserver，并记录每个请求的主体。
// 只供原型的测试用。
package agentstub

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport"

	"matrspace.com/matrspace/internal/assertion"
)

// Record 是 agent 收到的一个请求。
type Record struct {
	Method  string
	Target  string
	Subject string
	Groups  []string
	Tool    string
	Client  string
	Reject  string
	// HasAuthorization 表示请求带了 Authorization 头（平台令牌不得透传到成员集群）。
	HasAuthorization bool
}

// Agent 是 /k8s 端点的替身。
type Agent struct {
	Cluster  assertion.ClusterID
	Verifier assertion.Verifier
	upstream *url.URL
	base     http.RoundTripper

	mu      sync.Mutex
	records []Record
}

// New 建一个 Agent。cfg 是 agent 自己访问本集群 apiserver 的凭据（不含 Impersonate）。
func New(cluster assertion.ClusterID, v assertion.Verifier, cfg *rest.Config) (*Agent, error) {
	u, err := url.Parse(cfg.Host)
	if err != nil {
		return nil, err
	}
	rt, err := rest.TransportFor(cfg)
	if err != nil {
		return nil, err
	}
	return &Agent{Cluster: cluster, Verifier: v, upstream: u, base: rt}, nil
}

// Records 返回到目前为止的请求记录。
func (a *Agent) Records() []Record {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Record(nil), a.records...)
}

func (a *Agent) record(r Record) {
	a.mu.Lock()
	a.records = append(a.records, r)
	a.mu.Unlock()
}

// ServeHTTP 实现 http.Handler。
func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target, err := assertion.Target(r.RequestURI)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	tok := r.Header.Get(assertion.Header)
	if tok == "" {
		a.record(Record{Method: r.Method, Target: target, Reject: "no assertion"})
		http.Error(w, "no assertion", http.StatusUnauthorized)
		return
	}
	digest := ""
	if r.Body != nil && r.Body != http.NoBody {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if len(body) > 0 {
			digest = assertion.BodyDigest(body)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	claims, err := a.Verifier.Verify(r.Context(), tok, a.Cluster, assertion.RequestBinding{
		Method: r.Method, ContentType: r.Header.Get("Content-Type"), Target: target, BodySHA256: digest,
	})
	if err != nil {
		a.record(Record{Method: r.Method, Target: target, Reject: err.Error()})
		http.Error(w, "assertion rejected: "+err.Error(), http.StatusUnauthorized)
		return
	}
	rec := Record{Method: r.Method, Target: target, Subject: claims.Subject, Groups: claims.Groups, HasAuthorization: r.Header.Get("Authorization") != ""}
	extra := map[string][]string{
		"matrspace.com/channel":    {string(claims.Channel)},
		"matrspace.com/credential": {string(claims.Credential)},
		"matrspace.com/path":       {"member"},
	}
	if claims.Scope != "" {
		extra["matrspace.com/scope"] = []string{claims.Scope}
	}
	if claims.MCP != nil {
		rec.Tool, rec.Client = claims.MCP.Tool, claims.MCP.Client
		if claims.MCP.Client != "" {
			extra["matrspace.com/mcp-client"] = []string{claims.MCP.Client}
		}
		if claims.MCP.Tool != "" {
			extra["matrspace.com/mcp-tool"] = []string{claims.MCP.Tool}
		}
	}
	a.record(rec)
	tu, err := url.Parse(target)
	if err != nil {
		http.Error(w, "bad target", http.StatusBadRequest)
		return
	}
	rt := transport.NewImpersonatingRoundTripper(transport.ImpersonationConfig{
		UserName: claims.Subject, UID: claims.UID, Groups: claims.Groups, Extra: extra,
	}, a.base)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = a.upstream.Scheme
			pr.Out.URL.Host = a.upstream.Host
			pr.Out.URL.Path = strings.TrimSuffix(a.upstream.Path, "/") + tu.Path
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = tu.RawQuery
			pr.Out.Host = ""
			pr.Out.Header.Del(assertion.Header)
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "impersonate-") {
					pr.Out.Header.Del(k)
				}
			}
		},
		Transport: rt,
	}
	proxy.ServeHTTP(w, r)
}
