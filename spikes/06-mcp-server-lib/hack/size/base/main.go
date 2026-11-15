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

// 基线：自研时 MCP 端点至少要链接的部分（官方 Go SDK 的 Stateless handler、网关的认证过滤器、
// client-go），供 hack/deps.sh 比较二进制大小与依赖数。不运行。
package main

import (
	"net/http"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

func main() {
	if len(os.Args) < 2 {
		return
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "base"}, nil)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true})
	_ = identity.WithAuthentication(h, nil, assertion.ChannelMCP)
	_, _ = kubernetes.NewForConfig(&rest.Config{Host: os.Args[1]})
}
