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

// Package whole 是接法 A（上游服务端）的组装：上游 pkg/mcp.Server 原样使用，只换成 adapter.Provider，
// 外面套网关的认证过滤器与 adapter.Shim。单独成包，是为了让只用接法 B 的程序不引入 pkg/mcp：
// pkg/mcp 的 modules.go 无条件导入全部 12 个工具集（含 helm、kubevirt、tekton 等），见 hack/deps.sh。
package whole

import (
	"context"
	"net/http"

	"github.com/containers/kubernetes-mcp-server/pkg/config"
	upstreammcp "github.com/containers/kubernetes-mcp-server/pkg/mcp"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/spikes/06-mcp-server-lib/adapter"
)

// Options 选择 Shim 的行为。
type Options struct {
	// Confirmer 为 nil 时 Shim 不做确认（接法 A0）：写调用全部由 writeGate 拒绝。
	Confirmer *adapter.Confirmer
	// FilterToolsList 打开 tools/list 的按请求裁剪。
	FilterToolsList bool
}

// NewHandler 返回接法 A 的 handler（已套上 mcp 通道的认证过滤器）与上游 Server。
func NewHandler(ctx context.Context, cfg *config.Config, p *adapter.Provider, auth identity.Authenticator, o Options) (http.Handler, *upstreammcp.Server, error) {
	srv, err := upstreammcp.NewServer(ctx, upstreammcp.Configuration{Config: cfg}, p)
	if err != nil {
		return nil, nil, err
	}
	shim := &adapter.Shim{
		Next:            srv.ServeHTTP(),
		Confirmer:       o.Confirmer,
		ReadOnly:        adapter.ReadOnlyTools(ctx, cfg, p),
		FilterToolsList: o.FilterToolsList,
	}
	return identity.WithAuthentication(shim, auth, assertion.ChannelMCP), srv, nil
}
