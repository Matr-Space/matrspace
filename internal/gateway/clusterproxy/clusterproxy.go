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

// Package clusterproxy 是 /clusters/{name}/... 的处理器（RFC 0001 §5.3、§6.6；RFC 0002 §9）：解析一次
// 集群（硬约束 3），为每个下游请求签发一枚断言，经隧道拨号转给该集群的 agent 端点 /k8s/...；响应经
// 不受信响应的过滤（硬约束 5）。本包不写任何身份类请求头：impersonation 只在 agent 一侧做。
package clusterproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/authz/expand"
	"matrspace.com/matrspace/internal/gateway/hubproxy"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/tunnel"
)

// MaxBodyBytes 是经代理写入的请求体上限，与 kube-apiserver 的默认上限（3 MiB）一致。请求体要先
// 读完才能算出 rth（RFC 0001 §6.6）。
const MaxBodyBytes = 3 << 20

const agentHostSuffix = ".agent.matrspace.invalid"

// Options 是集群代理的参数。
type Options struct {
	// Clusters 读平台 Cluster（应是缓存）。
	Clusters client.Reader
	// Assertions 签发断言。
	Assertions authserver.AssertionIssuer
	// Dialer 经隧道拨号到集群的 agent 端点。
	Dialer tunnel.Dialer
	Log    logr.Logger
}

// New 返回 /clusters/{name}/ 的处理器。
func New(o Options) http.Handler {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			host, _, _ := strings.Cut(addr, ":")
			id, ok := strings.CutSuffix(host, agentHostSuffix)
			if !ok {
				return nil, fmt.Errorf("unexpected agent address %q", addr)
			}
			return o.Dialer.Dial(ctx, assertion.ClusterID(id))
		},
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 0, // watch 与 follow 的日志长时间没有响应头之外的数据
		DisableCompression:    true,
	}
	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.Host = pr.Out.URL.Host
		},
		ModifyResponse: FilterUntrustedResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			switch {
			case errors.Is(err, tunnel.ErrNoSession), errors.Is(err, tunnel.ErrSessionLost):
				w.Header().Set("Retry-After", "5")
				hubproxy.WriteStatus(w, http.StatusServiceUnavailable, "ServiceUnavailable", "cluster is not connected")
			case errors.Is(err, context.Canceled):
				// 客户端已断开（例如离开日志页面）。
			default:
				o.Log.Error(err, "cluster proxy", "path", r.URL.Path)
				hubproxy.WriteStatus(w, http.StatusBadGateway, "BadGateway", "cluster agent unavailable")
			}
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := identity.From(r.Context())
		if !ok {
			hubproxy.WriteStatus(w, http.StatusUnauthorized, "Unauthorized", "not authenticated")
			return
		}
		name := r.PathValue("name")
		rest := strings.TrimPrefix(r.URL.EscapedPath(), "/clusters/"+name)
		if rest == "" {
			rest = "/"
		}
		if isUpgrade(r) {
			// TODO(RFC 0001 §6.9；RFC 0002 §9.7)：exec、attach、端口转发与终端的长连接随隧道实现补上。
			hubproxy.WriteStatus(w, http.StatusNotImplemented, "NotImplemented",
				"exec, attach and port-forward are not available in v0.3.0-alpha.1")
			return
		}
		// 硬约束 3：集群只在这里解析一次，之后只用不可变的集群 ID。
		var c clusterv1alpha1.Cluster
		if err := o.Clusters.Get(r.Context(), client.ObjectKey{Name: name}, &c); err != nil {
			if client.IgnoreNotFound(err) == nil {
				hubproxy.WriteStatus(w, http.StatusNotFound, "NotFound", fmt.Sprintf("cluster %q not found", name))
				return
			}
			hubproxy.WriteStatus(w, http.StatusServiceUnavailable, "ServiceUnavailable", "cluster cache unavailable")
			return
		}
		if c.Spec.ClusterID == "" || c.DeletionTimestamp != nil {
			w.Header().Set("Retry-After", "5")
			hubproxy.WriteStatus(w, http.StatusServiceUnavailable, "ServiceUnavailable", "cluster is not ready")
			return
		}
		cid := assertion.ClusterID(c.Spec.ClusterID)

		var body []byte
		if r.Body != nil && r.Body != http.NoBody {
			b, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
			if err != nil {
				hubproxy.WriteStatus(w, http.StatusBadRequest, "BadRequest", "read request body")
				return
			}
			if len(b) > MaxBodyBytes {
				hubproxy.WriteStatus(w, http.StatusRequestEntityTooLarge, "RequestEntityTooLarge", "request body too large")
				return
			}
			body = b
		}
		target := rest
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		binding := assertion.RequestBinding{
			Method:      r.Method,
			ContentType: r.Header.Get("Content-Type"),
			Target:      target,
		}
		if body != nil {
			binding.BodySHA256 = assertion.BodyDigest(body)
		}
		// 组暂不按目标裁剪：v0.3.0 计划 P2.8 装上 WithGroupExpansion 后改用 expand.FromContext。
		signed, err := o.Assertions.IssueClusterAssertion(r.Context(), id, expand.Untrimmed(id), cid, binding, authserver.IssueOptions{})
		if errors.Is(err, authserver.ErrAssertionTooLarge) {
			o.Log.Info("cluster assertion too large", "cluster", name, "user", id.Name(), "reason", err.Error())
			hubproxy.WriteStatus(w, http.StatusForbidden, "Forbidden", tooLargeMessage(err, name))
			return
		}
		if err != nil {
			o.Log.Error(err, "issue assertion", "cluster", name)
			hubproxy.WriteStatus(w, http.StatusInternalServerError, "InternalError", "cannot issue cluster assertion")
			return
		}

		out := r.Clone(r.Context())
		hubproxy.StripCredentials(out.Header)
		out.Header.Set(assertion.Header, signed.Token)
		out.Header.Set("Audit-ID", signed.ID)
		out.URL.Scheme = "http"
		out.URL.Host = string(cid) + agentHostSuffix
		out.URL.Path = ""
		out.URL.RawPath = ""
		out.URL.Opaque = "/k8s" + rest
		out.RequestURI = ""
		if body != nil {
			out.Body = io.NopCloser(bytes.NewReader(body))
			out.ContentLength = int64(len(body))
		} else {
			out.Body = http.NoBody
			out.ContentLength = 0
		}
		rp.ServeHTTP(w, out)
	})
}

// isUpgrade 是长连接实现之前回 501 的判定，有意比 requestinfo.IsUpgrade 宽：只带 Upgrade 头、或 Connection
// 里出现 upgrade 字样的请求也按升级拒绝。所以它没有换成共用的解析器（换了会让这类请求改按普通请求
// 转发，不是纯重构）；长连接 W4 整段换成 requestinfo.Classify。
func isUpgrade(r *http.Request) bool {
	return r.Header.Get("Upgrade") != "" ||
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

// FilterUntrustedResponse 是硬约束 5 的响应过滤（RFC 0001 §5.5）：来自 hub 之外的响应与控制台同源，
// 不能被浏览器当作可执行内容。一律加 CSP sandbox 与 nosniff；HTML、XML、SVG、脚本与未声明类型的
// 内容改成附件下载；不转发 Set-Cookie。
func FilterUntrustedResponse(resp *http.Response) error {
	h := resp.Header
	h.Del("Set-Cookie")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	if !safeContentType(h.Get("Content-Type")) {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", "attachment")
	}
	return nil
}

func safeContentType(ct string) bool {
	mt, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(ct)), ";")
	mt = strings.TrimSpace(mt)
	switch mt {
	case "application/json", "application/yaml", "application/vnd.kubernetes.protobuf",
		"application/vnd.kubernetes.protobuf;stream=watch", "application/cbor",
		"application/json-patch+json", "application/merge-patch+json", "application/apply-patch+yaml",
		"application/com.github.proto-openapi.spec.v2@v1.0+protobuf",
		"text/plain", "application/octet-stream":
		return true
	}
	return strings.HasPrefix(mt, "application/vnd.kubernetes.") || strings.HasPrefix(mt, "application/cbor-seq")
}

// tooLargeMessage 是断言过大时 403 的说明：与组数超过硬上限时同一句（租户规格 §11.3、§11.4），带组数
// 与集群名；这里的上限是断言的字节数，不是组数，所以写明单位。签发方没给出数目时（只包着
// ErrAssertionTooLarge）退回不带数目的说法。
func tooLargeMessage(err error, cluster string) string {
	const advice = "ask an administrator to grant a workspace- or platform-level role instead of many per-project roles"
	var e *authserver.AssertionTooLargeError
	if !errors.As(err, &e) {
		return fmt.Sprintf("request would carry too many platform groups for cluster %q; %s", cluster, advice)
	}
	return fmt.Sprintf("request would carry %d platform groups for cluster %q (limit %d bytes of cluster assertion); %s",
		e.Groups, cluster, e.Limit, advice)
}
