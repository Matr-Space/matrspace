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
	"strings"
	"sync/atomic"
)

// ErrWriteNotConfirmed 是适配层的回落：没有确认标记的写请求在发出前被拒绝。
var ErrWriteNotConfirmed = errors.New("matr-mcp: write request has no confirmation; denied by adapter")

// ErrSubresourceDenied 表示内核不变量不开放的子资源（exec、attach、portforward、proxy、
// ServiceAccount 的 token；总体设计 4.9 A）。
var ErrSubresourceDenied = errors.New("matr-mcp: subresource not offered on the mcp channel")

// GateStats 是 writeGate 的计数。
type GateStats struct {
	DeniedWrites      atomic.Int64
	DeniedSubresource atomic.Int64
	AllowedWrites     atomic.Int64
}

// writeGate 是执行层之前的最后一道适配层检查：它不依赖工具的注解（readOnlyHint、destructiveHint
// 由上游自报），按实际发出的 HTTP 请求判断。读请求、Self*Review 与 dry-run 放行。
type writeGate struct {
	next  http.RoundTripper
	stats *GateStats
}

func (g *writeGate) RoundTrip(req *http.Request) (*http.Response, error) {
	if sub := deniedSubresource(req.URL.Path); sub != "" {
		g.stats.DeniedSubresource.Add(1)
		return nil, fmt.Errorf("%w: %s", ErrSubresourceDenied, sub)
	}
	if isWrite(req) {
		if _, ok := confirmedFrom(req.Context()); !ok {
			g.stats.DeniedWrites.Add(1)
			return nil, fmt.Errorf("%w: %s %s", ErrWriteNotConfirmed, req.Method, req.URL.Path)
		}
		g.stats.AllowedWrites.Add(1)
	}
	return g.next.RoundTrip(req)
}

func isWrite(req *http.Request) bool {
	switch req.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return false
	}
	p := strings.TrimSuffix(req.URL.Path, "/")
	for _, s := range []string{"/selfsubjectaccessreviews", "/selfsubjectrulesreviews", "/selfsubjectreviews"} {
		if strings.HasSuffix(p, s) {
			return false
		}
	}
	for _, v := range req.URL.Query()["dryRun"] {
		if v == "All" {
			return false
		}
	}
	return true
}

// deniedSubresource 按路径取 pods/<名>/exec 这类子资源。方法不作数：WebSocket 的 exec 用 GET。
func deniedSubresource(path string) string {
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
