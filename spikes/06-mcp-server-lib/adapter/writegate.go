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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/request"
)

// ErrWriteNotConfirmed 是适配层的回落：没有确认标记的写请求在发出前被拒绝。
var ErrWriteNotConfirmed = errors.New("matr-mcp: write request has no confirmation; denied by adapter")

// ErrSubresourceDenied 表示内核不变量不开放的子资源（exec、attach、portforward、proxy、
// ServiceAccount 的 token；总体设计 4.9 A）。
var ErrSubresourceDenied = errors.New("matr-mcp: subresource not offered on the mcp channel")

// ErrUnparsablePath 表示请求路径不在目标的 API 前缀之下，或 kube-apiserver 的解析器解析不了。
// 一律拒绝，读也不放行。
var ErrUnparsablePath = errors.New("matr-mcp: request path cannot be classified; denied by adapter")

// GateStats 是 writeGate 的计数。
type GateStats struct {
	DeniedWrites      atomic.Int64
	DeniedSubresource atomic.Int64
	DeniedUnparsable  atomic.Int64
	AllowedWrites     atomic.Int64
}

// requestInfo 用 kube-apiserver 自己的解析器（与它做鉴权时同一个），所以 writeGate 对资源、子资源、
// 名字、动词的判断与 apiserver 一致。
var requestInfo = &request.RequestInfoFactory{
	APIPrefixes:          sets.NewString("api", "apis"),
	GrouplessAPIPrefixes: sets.NewString("api"),
}

// selfReviews 是可以不经确认发出的 POST：它们不持久化任何对象，上游用来做权限预检。
// 键为“组/资源”。只认集合路径上的 create，不认任何带名字、命名空间或子资源的路径。
var selfReviews = map[string]bool{
	"authorization.k8s.io/selfsubjectaccessreviews": true,
	"authorization.k8s.io/selfsubjectrulesreviews":  true,
	"authentication.k8s.io/selfsubjectreviews":      true,
}

// writeGate 是执行层之前的最后一道适配层检查：它不依赖工具的注解（readOnlyHint、destructiveHint
// 由上游自报），按实际发出的 HTTP 请求判断。读请求（GET、HEAD）、自查类 review 与 dry-run 放行，
// 其余方法一律按写处理。
type writeGate struct {
	next  http.RoundTripper
	stats *GateStats
	// prefix 是目标 rest.Config.Host 的路径部分（成员路径为 /k8s，hub 为空）。请求路径必须在它之下。
	prefix string
}

func (g *writeGate) RoundTrip(req *http.Request) (*http.Response, error) {
	ri, err := g.classify(req)
	if err != nil {
		g.stats.DeniedUnparsable.Add(1)
		return nil, fmt.Errorf("%w: %s %s: %v", ErrUnparsablePath, req.Method, req.URL.Path, err)
	}
	if sub := deniedSubresource(ri, req.URL.Path); sub != "" {
		g.stats.DeniedSubresource.Add(1)
		return nil, fmt.Errorf("%w: %s", ErrSubresourceDenied, sub)
	}
	if isWrite(req.Method, ri, req.URL.Query()) {
		if _, ok := confirmedFrom(req.Context()); !ok {
			g.stats.DeniedWrites.Add(1)
			return nil, fmt.Errorf("%w: %s %s", ErrWriteNotConfirmed, req.Method, req.URL.Path)
		}
		g.stats.AllowedWrites.Add(1)
	}
	return g.next.RoundTrip(req)
}

// classify 去掉目标前缀后，用 apiserver 的解析器得到 RequestInfo。
func (g *writeGate) classify(req *http.Request) (*request.RequestInfo, error) {
	p := req.URL.Path
	if g.prefix != "" {
		rest, ok := strings.CutPrefix(p, g.prefix)
		if !ok || (rest != "" && rest[0] != '/') {
			return nil, fmt.Errorf("path not under %s", g.prefix)
		}
		p = rest
	}
	r := &http.Request{Method: req.Method, URL: &url.URL{Path: p, RawQuery: req.URL.RawQuery}}
	return requestInfo.NewRequestInfo(r)
}

func isWrite(method string, ri *request.RequestInfo, q url.Values) bool {
	switch method {
	case http.MethodGet, http.MethodHead:
		return false
	}
	if !ri.IsResourceRequest {
		return true
	}
	if method == http.MethodPost && ri.Verb == "create" && ri.Namespace == "" && ri.Name == "" && ri.Subresource == "" &&
		selfReviews[ri.APIGroup+"/"+ri.Resource] {
		return false
	}
	if vs := q["dryRun"]; len(vs) > 0 {
		all := true
		for _, v := range vs {
			all = all && v == "All"
		}
		if all {
			return false
		}
	}
	return true
}

// deniedSubresource 按 RequestInfo 取 pods/<名>/exec 这类子资源，另保留按路径段的保守扫描（只会多拒，
// 不会少拒）。方法不作数：WebSocket 的 exec 用 GET。
func deniedSubresource(ri *request.RequestInfo, path string) string {
	if ri.IsResourceRequest {
		if ri.Verb == "proxy" { // 旧式 /api/v1/proxy/... 路径
			return "proxy verb"
		}
		if ri.APIGroup == "" {
			switch {
			case ri.Resource == "pods" && (ri.Subresource == "exec" || ri.Subresource == "attach" || ri.Subresource == "portforward" || ri.Subresource == "proxy"):
				return ri.Resource + "/" + ri.Subresource
			case (ri.Resource == "services" || ri.Resource == "nodes") && ri.Subresource == "proxy":
				return ri.Resource + "/" + ri.Subresource
			case ri.Resource == "serviceaccounts" && ri.Subresource == "token":
				return ri.Resource + "/" + ri.Subresource
			}
		}
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i+2 < len(parts); i++ {
		res, sub := parts[i], parts[i+2]
		switch {
		case res == "pods" && (sub == "exec" || sub == "attach" || sub == "portforward"):
			return res + "/" + sub
		case (res == "pods" || res == "services" || res == "nodes") && sub == "proxy":
			return res + "/" + sub
		case res == "serviceaccounts" && sub == "token":
			return res + "/" + sub
		}
	}
	return ""
}
