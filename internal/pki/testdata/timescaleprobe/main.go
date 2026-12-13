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

// timescaleprobe 是 internal/pki 的 timescale_test.go 构建的小程序：像注册控制器那样用 pki 的签发模板与
// SignLeaf 签各类叶子证书，分别以生产构建与测试时间构建（构建标签 matrtesttime）编译，核对两种构建里签进证书的
// 有效期。带构建约束的源文件只能在 internal/timescale 里（make verify-testtime），所以测试构建这一侧靠真的
// 带标签编译一次来测，不另写带标签的测试文件。
//
// 输出：第一行是 timescale 的 Enabled 与 Factor()；之后每类证书一行，名称加四个相对签发时刻的偏移：NotAfter、
// NotBefore、续期点（NotBefore 与 NotAfter 的中点，RFC 0002 §4.4 的 T）与告警线（剩余不足有效期三分之一的
// 时刻，hub 的 CertificateExpiring 与 agent 的告警都按它）；有效期过不了范围检查时是 “rejected”。
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/timescale"
)

const clusterID = "3f0c1a2e-7b4d-4c9a-9e21-5d6f7a8b9c0d"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	// 取整秒：偏移里不混进生效时间的向上取整。
	now := time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)
	root, err := pki.NewRoot(now)
	if err != nil {
		return err
	}
	cas := map[pki.Kind]*pki.CA{}
	for _, k := range []pki.Kind{pki.KindAgent, pki.KindHost, pki.KindGateway, pki.KindServer} {
		if cas[k], err = pki.IssueIntermediate(root, k, now); err != nil {
			return err
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	hub, err := pki.ParseNames("hub.example.test")
	if err != nil {
		return err
	}

	fmt.Println("timescale", timescale.Enabled, timescale.Factor())
	cases := []struct {
		name string
		tmpl pki.LeafTemplate
	}{
		{"agent-default", pki.AgentTemplate(clusterID, pki.DefaultAgentValidity)},
		{"agent-min", pki.AgentTemplate(clusterID, pki.MinAgentValidity)},
		// 14 天：默认系数下压缩后只有 280 秒，短于往前拨的 5 分钟，测试构建里要抬到下限。
		{"agent-14d", pki.AgentTemplate(clusterID, 14*24*time.Hour)},
		{"agent-max", pki.AgentTemplate(clusterID, pki.MaxAgentValidity)},
		// 调用方先压缩再传进来：测试构建里是 10 分钟，必须被拒，否则会被压缩两次。
		{"agent-prescaled", pki.AgentTemplate(clusterID, timescale.Scale(pki.DefaultAgentValidity))},
		{"agent-6d", pki.AgentTemplate(clusterID, 6*24*time.Hour)},
		{"agent-91d", pki.AgentTemplate(clusterID, 91*24*time.Hour)},
		{"host-default", pki.HostTemplate("node-1", pki.DefaultHostValidity)},
		{"host-6d", pki.HostTemplate("node-1", 6*24*time.Hour)},
		{"gateway-tunnel", pki.GatewayTunnelTemplate()},
		{"ingress", pki.IngressTemplate(hub, pki.Names{})},
	}
	for _, c := range cases {
		cert, err := pki.SignLeaf(cas[c.tmpl.Issuer], &key.PublicKey, c.tmpl, now)
		if err != nil {
			// 只认有效期的范围检查；别的错误说明探针本身写错了，不当作“被拒”。
			if !strings.Contains(err.Error(), "validity") {
				return fmt.Errorf("%s: %w", c.name, err)
			}
			fmt.Println(c.name, "rejected")
			continue
		}
		lifetime := cert.NotAfter.Sub(cert.NotBefore)
		renew := cert.NotBefore.Add(lifetime / 2)
		warn := cert.NotAfter.Add(-lifetime / 3)
		fmt.Println(c.name, cert.NotAfter.Sub(now), cert.NotBefore.Sub(now), renew.Sub(now), warn.Sub(now))
	}
	return nil
}
