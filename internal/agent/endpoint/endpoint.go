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

// Package endpoint 是 agent 端点：网关经隧道、在内层 TLS 之上访问的那组路径（RFC 0002 §9.5）。
//
//	/k8s/...    impersonation 代理，转给本集群 apiserver（要求断言）
//	/query/...  查询下推（要求断言）
//	/healthz    隧道连通性探测（只要内层 TLS）
//
// 单集群模式下，网关经拨号接口的本地实现接到同一份处理代码（RFC 0002 §13.1）。
//
// 内层 TLS 不在本包终结：远端隧道的 agent 一侧（internal/tunnel/remote 的 Connector，RFC 0002 §9.2 (a)，
// 决定 B-1）用 internal/tunnel/inner 的服务端配置终结它——agent 以自己的证书作服务端证书，只接受网关中间 CA
// 签发的 matr:gateway 客户端证书——握手通过之后的请求才交给这里的处理器。本包因此只按路径分派。
package endpoint

import (
	"io"
	"net/http"
)

// 路径前缀（RFC 0002 §9.5）。
const (
	K8sPrefix   = "/k8s/"
	QueryPrefix = "/query/"
	HealthzPath = "/healthz"
)

// New 返回 agent 端点的处理器。impersonation 与 query 为 nil 时对应路径返回 501。
func New(impersonation, query http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(K8sPrefix, orNotImplemented(impersonation, "impersonation proxy"))
	mux.Handle(QueryPrefix, orNotImplemented(query, "query pushdown"))
	mux.HandleFunc(HealthzPath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	return mux
}

func orNotImplemented(h http.Handler, what string) http.Handler {
	if h != nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not implemented: "+what, http.StatusNotImplemented)
	})
}
