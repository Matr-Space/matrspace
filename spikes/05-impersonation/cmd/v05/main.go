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

// v05 是验证 5 的原型命令，子命令见 usage。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"spike.local/impersonation/pkg/agent"
	"spike.local/impersonation/pkg/auditlog"
	"spike.local/impersonation/pkg/difftest"
	"spike.local/impersonation/pkg/gateway"
	"spike.local/impersonation/pkg/headers"
	"spike.local/impersonation/pkg/latency"
	"spike.local/impersonation/pkg/pki"
	"spike.local/impersonation/pkg/probe"
	"spike.local/impersonation/pkg/testapp"
)

const usage = `v05 <子命令> [参数]
  pki        生成开发证书与断言签名密钥
  gateway    网关原型
  agent      agent 原型
  probe      两步探测与运行期拒绝的分类（RFC 0001 §9.3）
  imp        以某个 impersonator 直接向 apiserver 发一次请求（不经网关与 agent）
  difftest   “复刻”差分测试（RFC 0001 §16 验证 5 第 3 点）
  latency    impersonation 延迟分档测量
  extscale   每扩展一对回调身份的规模测量（RFC 0003 §8.7）
  audit      在 kube-apiserver 审计日志里按 auditID 查事件
  agentcall  扮演网关直接调用 agent 的内层端点（测 Audit-ID 与 Impersonate-* 的核对）
  correlate  网关审计与 kube-apiserver 审计按 jti/auditID 关联
  testapp    测试工作负载（日志、exec、端口转发的目标）
`

func kv(s string) map[string]string {
	m := map[string]string{}
	for _, p := range strings.Split(s, ",") {
		if p == "" {
			continue
		}
		k, v, _ := strings.Cut(p, "=")
		m[k] = v
	}
	return m
}

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	var err error
	switch cmd {
	case "pki":
		dir := fs.String("dir", "pki", "输出目录")
		ids := fs.String("clusters", "", "集群 ID，逗号分隔")
		ips := fs.String("ips", "", "网关证书额外的 IP")
		_ = fs.Parse(args)
		err = pki.Generate(*dir, strings.Split(*ids, ","), strings.Split(*ips, ","))
	case "gateway":
		var c gateway.Config
		fs.StringVar(&c.Listen, "listen", "127.0.0.1:20500", "监听地址")
		fs.StringVar(&c.CertDir, "pki", "pki", "证书目录")
		fs.StringVar(&c.TokensFile, "tokens", "tokens.json", "测试令牌")
		clusters := fs.String("clusters", "", "集群名=ID，逗号分隔")
		fs.StringVar(&c.HubKubeconfig, "hub-kubeconfig", "", "网关自身身份的 kubeconfig")
		fs.StringVar(&c.HubNamespace, "hub-namespace", "matr-platform", "hub 侧 impersonator 的命名空间")
		hubIDs := fs.String("hub-identities", "console=matr-hub-impersonator-console,mcp=matr-hub-impersonator-mcp", "通道=ServiceAccount")
		mode := fs.String("hub-mode", "constrained", "constrained|a2")
		fs.StringVar(&c.AuditLog, "audit-log", "", "网关审计 JSONL")
		fs.BoolVar(&c.ReqIDInExtra, "reqid-in-extra", false, "候选 B：请求 ID 放进附加信息")
		_ = fs.Parse(args)
		c.Clusters, c.HubIdentities, c.HubMode = kv(*clusters), kv(*hubIDs), headers.Mode(*mode)
		var g *gateway.Gateway
		if g, err = gateway.New(c); err == nil {
			err = g.Run(ctx)
		}
	case "agent":
		var c agent.Config
		fs.StringVar(&c.ClusterID, "cluster-id", "", "集群 ID")
		fs.StringVar(&c.GatewayURL, "gateway", "", "wss://<网关>/agent/v1/connect")
		fs.StringVar(&c.CertDir, "pki", "pki", "证书目录")
		fs.StringVar(&c.InnerListen, "inner-listen", "127.0.0.1:20511", "内层端点")
		fs.StringVar(&c.Kubeconfig, "kubeconfig", "", "matr-agent 身份的 kubeconfig")
		fs.StringVar(&c.Namespace, "namespace", "matr-system", "")
		ids := fs.String("identities", "console=matr-impersonator-console,mcp=matr-impersonator-mcp", "键=ServiceAccount")
		mode := fs.String("mode", "constrained", "constrained|a1|a2")
		fs.StringVar(&c.Path, "path", "member", "附加信息 path 的值")
		fs.BoolVar(&c.CheckAuditID, "check-audit-id", true, "候选 A：核对 Audit-ID 等于 jti 并原样转发")
		fs.BoolVar(&c.MCPReadOnly, "mcp-readonly-filter", false, "回退档：agent 过滤 mcp 通道")
		allow := fs.String("mcp-allow", "/pods,/pods/log,/configmaps,/events,/namespaces,/services,apps/deployments", "回退档 mcp 允许的资源")
		fs.BoolVar(&c.RejectPlatformGroups, "reject-platform-groups", false, "Hub 类型集群：成员路径拒绝平台 API 组")
		fs.IntVar(&c.MaxGroups, "max-groups", 256, "")
		_ = fs.Parse(args)
		c.Identities, c.Mode, c.MCPAllow = kv(*ids), headers.Mode(*mode), strings.Split(*allow, ",")
		var a *agent.Agent
		if a, err = agent.New(c); err == nil {
			err = a.Run(ctx)
		}
	case "probe":
		err = probe.Main(ctx, fs, args)
	case "imp":
		err = probe.ImpMain(ctx, fs, args)
	case "difftest":
		err = difftest.Main(ctx, fs, args)
	case "latency":
		err = latency.Main(ctx, fs, args)
	case "extscale":
		err = latency.ExtMain(ctx, fs, args)
	case "audit":
		err = auditlog.Main(fs, args)
	case "agentcall":
		err = gateway.AgentCallMain(fs, args)
	case "correlate":
		err = auditlog.CorrelateMain(fs, args)
	case "testapp":
		err = testapp.Main(ctx, args)
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误：", err)
		os.Exit(1)
	}
}
