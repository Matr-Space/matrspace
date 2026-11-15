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

	"github.com/containers/kubernetes-mcp-server/pkg/api"
	"github.com/containers/kubernetes-mcp-server/pkg/config"
	"github.com/containers/kubernetes-mcp-server/pkg/kubernetes"
	"github.com/containers/kubernetes-mcp-server/pkg/toolsets"
	"k8s.io/utils/ptr"
)

// SpikeTOML 是两种接法共用的上游配置。要点：
//   - stateless = true：三问 ②；
//   - 不写 confirmation_rules（上游默认 nil）：三问 ③ 的“关闭上游确认规则”；
//   - confirmation_fallback = "deny"：万一有规则被加进来，回落也是拒绝（上游默认 allow）；
//   - 只开 core 工具集：observability 一类工具集会把请求上下文里的 Authorization 头或派生客户端的
//     BearerToken 转发给别的后端，与“不透传”不符，见报告。
const SpikeTOML = `
stateless = true
toolsets = ["core"]
confirmation_fallback = "deny"
list_output = "yaml"
`

// SpikeConfig 解析 SpikeTOML；extra 追加在后面，供测试覆盖个别项。
func SpikeConfig(ctx context.Context, extra string) (*config.Config, error) {
	return config.ReadToml(ctx, []byte(SpikeTOML+extra))
}

// ReadOnlyTools 返回 cfg 启用的各工具集里每个工具的 readOnlyHint（上游自报的注解）。
// 只对已注册的工具集生效：接法 B 只注册了 core。
func ReadOnlyTools(ctx context.Context, cfg *config.Config, p *Provider) map[string]bool {
	out := map[string]bool{}
	tc := api.ToolsetContext{Inspector: kubernetes.NewClusterInspector(p), Config: cfg}
	for _, name := range cfg.Toolsets.Get() {
		ts := toolsets.ToolsetFromString(name)
		if ts == nil {
			continue
		}
		for _, t := range ts.GetTools(ctx, tc) {
			out[t.Tool.Name] = ptr.Deref(t.Tool.Annotations.ReadOnlyHint, false)
		}
	}
	return out
}
