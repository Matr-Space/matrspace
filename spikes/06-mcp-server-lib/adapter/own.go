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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/containers/kubernetes-mcp-server/pkg/api"
	"github.com/containers/kubernetes-mcp-server/pkg/config"
	"github.com/containers/kubernetes-mcp-server/pkg/kubernetes"
	"github.com/containers/kubernetes-mcp-server/pkg/output"
	"github.com/containers/kubernetes-mcp-server/pkg/toolsets"
	_ "github.com/containers/kubernetes-mcp-server/pkg/toolsets/core" // 只注册 core 工具集
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"k8s.io/utils/ptr"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// OwnServer 是接法 B 的服务端：官方 Go SDK 的 Server，工具定义与 handler 取自上游 core 工具集。
type OwnServer struct {
	SDK       *mcp.Server
	ReadOnly  map[string]bool
	ToolNames []string
}

// NewOwnHandler 是接法 B。返回的 handler 已套上网关的认证过滤器（mcp 通道）。
func NewOwnHandler(ctx context.Context, cfg *config.Config, p *Provider, auth identity.Authenticator, confirmer *Confirmer) (http.Handler, *OwnServer, error) {
	ts := toolsets.ToolsetFromString("core")
	if ts == nil {
		return nil, nil, errors.New("core toolset not registered")
	}
	tools := ts.GetTools(ctx, api.ToolsetContext{Inspector: kubernetes.NewClusterInspector(p), Config: cfg})
	srv := mcp.NewServer(&mcp.Implementation{Name: "matr-mcp-spike", Version: "0.0.0"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
		// tools/list 随令牌而变（总体设计 4.9 A：裁剪结果标为私有缓存）。SDK 默认 public。
		SetCacheable: func(_ context.Context, req mcp.Request, c *mcp.Cacheable) {
			if _, ok := req.GetParams().(*mcp.ListToolsParams); ok {
				c.CacheScope = "private"
			}
		},
	})
	own := &OwnServer{SDK: srv, ReadOnly: map[string]bool{}}
	listOut := output.FromString(cfg.ListOutput.Get())
	for _, t := range tools {
		if t.TargetListProvider != nil && *t.TargetListProvider {
			continue
		}
		gt, err := toSDKTool(t, p)
		if err != nil {
			return nil, nil, err
		}
		ro := ptr.Deref(t.Tool.Annotations.ReadOnlyHint, false)
		own.ReadOnly[t.Tool.Name] = ro
		own.ToolNames = append(own.ToolNames, t.Tool.Name)
		srv.AddTool(gt, ownHandler(t, ro, cfg, listOut, p, confirmer))
	}
	slices.Sort(own.ToolNames)
	// tools/list 按本次请求的身份裁剪（总体设计 4.9 A）：权限范围不含 write 时只列读工具。
	// 接法 A 做不到这一点，因为上游不暴露 SDK 的 Server，加不了接收中间件。
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if err != nil || method != "tools/list" {
				return res, err
			}
			id, ok := identity.From(ctx)
			lr, isList := res.(*mcp.ListToolsResult)
			if !isList {
				return res, err
			}
			if ok && slices.Contains(id.Extra()[ExtraScope], "write") {
				return res, nil
			}
			filtered := *lr
			filtered.Tools = slices.DeleteFunc(slices.Clone(lr.Tools), func(t *mcp.Tool) bool { return !own.ReadOnly[t.Name] })
			return &filtered, nil
		}
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true})
	return identity.WithAuthentication(h, auth, assertion.ChannelMCP), own, nil
}

func ownHandler(t api.ServerTool, readOnly bool, cfg *config.Config, listOut output.Output, p *Provider, confirmer *Confirmer) mcp.ToolHandler {
	name := t.Tool.Name
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, ok := identity.From(ctx)
		if !ok {
			return textResult("", ErrNoIdentity), nil
		}
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return nil, fmt.Errorf("tool %s: bad arguments: %w", name, err)
			}
		}
		target, _ := args[p.GetTargetParameterName()].(string)
		ctx = WithCallInfo(ctx, CallInfo{Tool: name, Target: target, Bound: true})
		if !readOnly {
			cctx, res := confirmer.Gate(ctx, req, id, name)
			if res != nil {
				return res, nil
			}
			ctx = cctx
		}
		k, err := p.GetDerivedKubernetes(ctx, target)
		if err != nil {
			return textResult("", err), nil
		}
		if limit := cfg.MaxResultBytes.Get(); limit > 0 {
			ctx = api.WithResultBudget(ctx, limit)
		}
		r, err := t.Handler(api.ToolHandlerParams{
			Context:          ctx,
			Config:           cfg,
			KubernetesClient: k,
			Request:          toolRequest(args),
			ListOutput:       listOut,
			Elicitor:         denyElicitor{},
		})
		if err != nil {
			return nil, err
		}
		if r.Error != nil {
			res := textResult("", r.Error)
			if r.StructuredContent != nil {
				res.StructuredContent = r.StructuredContent
			}
			return res, nil
		}
		res := textResult(r.Content, nil)
		if r.StructuredContent != nil {
			res.StructuredContent = r.StructuredContent
		}
		return res, nil
	}
}

// toSDKTool 把上游的工具定义转成 SDK 的 Tool，多目标时加上 cluster 参数（上游在 pkg/mcp 的
// WithTargetParameter 里做同样的事；引入 pkg/mcp 会连带全部工具集，所以这里重写）。
func toSDKTool(t api.ServerTool, p *Provider) (*mcp.Tool, error) {
	in := t.Tool.InputSchema
	if in == nil || in.Type != "object" {
		return nil, fmt.Errorf("tool %s: input schema must be an object", t.Tool.Name)
	}
	schema := *in
	schema.Properties = maps.Clone(in.Properties)
	if schema.Properties == nil {
		schema.Properties = map[string]*jsonschema.Schema{}
	}
	if p.IsMultiTarget() && t.IsClusterAware() {
		enum := make([]any, 0, len(p.names))
		for _, n := range p.names {
			enum = append(enum, n)
		}
		schema.Properties[p.GetTargetParameterName()] = &jsonschema.Schema{
			Type:        "string",
			Description: "Target cluster; defaults to " + p.GetDefaultTarget(),
			Enum:        enum,
		}
	}
	gt := &mcp.Tool{
		Name:        t.Tool.Name,
		Description: t.Tool.Description,
		Title:       t.Tool.Annotations.Title,
		Annotations: &mcp.ToolAnnotations{
			Title:           t.Tool.Annotations.Title,
			ReadOnlyHint:    ptr.Deref(t.Tool.Annotations.ReadOnlyHint, false),
			DestructiveHint: t.Tool.Annotations.DestructiveHint,
			IdempotentHint:  ptr.Deref(t.Tool.Annotations.IdempotentHint, false),
			OpenWorldHint:   t.Tool.Annotations.OpenWorldHint,
		},
		InputSchema: &schema,
	}
	if t.Tool.OutputSchema != nil {
		gt.OutputSchema = t.Tool.OutputSchema
	}
	return gt, nil
}

type toolRequest map[string]any

func (r toolRequest) GetArguments() map[string]any { return r }

// denyElicitor 让上游工具里直接调用 Elicit 的代码一律得到“不支持”。core 工具集里没有这类调用。
type denyElicitor struct{}

func (denyElicitor) Elicit(context.Context, *api.ElicitParams) (*api.ElicitResult, error) {
	return nil, api.ErrElicitationNotSupported
}

func textResult(content string, err error) *mcp.CallToolResult {
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: content}}}
}
