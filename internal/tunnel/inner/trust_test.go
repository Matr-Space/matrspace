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

package inner

import (
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/pki"
)

func chainOf(t *testing.T, c *tls.Certificate) []*x509.Certificate {
	t.Helper()
	var out []*x509.Certificate
	for _, der := range c.Certificate {
		x, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

// TestVerifyPeer 是内层 TLS 两端核对对端证书的判定表（RFC 0002 §9.5；多集群规格 MC-07）。
func TestVerifyPeer(t *testing.T) {
	p := newTestPKI(t)
	now := time.Now()
	agentA := p.agentCert(t, "cl-a")
	gw := p.gatewayCert(t)
	host := p.hostCert(t, "h-1")
	rogueAgent := issue(t, p.rogueAgentCA, pki.AgentTemplate("cl-a", pki.DefaultAgentValidity))
	rogueGateway := issue(t, p.rogueGatewayCA, pki.GatewayTunnelTemplate())
	extraAgent := issue(t, p.extraAgentCA, pki.AgentTemplate("cl-a", pki.DefaultAgentValidity))
	// 模板签不出的证书：agent 中间 CA 签的 matr:gateway、两个 URI、URI 加 DNS 名字、根直接签的 agent 证书。
	gatewayFromAgentCA := craft(t, p.agentCA, func(c *x509.Certificate) { c.URIs = []*url.URL{mustURI(t, GatewayURI)} })
	twoURIs := craft(t, p.agentCA, func(c *x509.Certificate) {
		c.URIs = []*url.URL{mustURI(t, AgentURI("cl-a")), mustURI(t, AgentURI("cl-b"))}
	})
	withDNS := craft(t, p.agentCA, func(c *x509.Certificate) {
		c.URIs = []*url.URL{mustURI(t, AgentURI("cl-a"))}
		c.DNSNames = []string{"cl-a"}
	})
	fromRoot := craft(t, p.root, func(c *x509.Certificate) { c.URIs = []*url.URL{mustURI(t, AgentURI("cl-a"))} })
	agentClientOnly := craft(t, p.agentCA, func(c *x509.Certificate) {
		c.URIs = []*url.URL{mustURI(t, AgentURI("cl-a"))}
		c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	})
	// 对端在链里塞进别的中间 CA：建链只用信任材料里的中间 CA。
	agentWithGatewayCA := &tls.Certificate{Certificate: [][]byte{agentA.Certificate[0], p.gatewayCA.Cert.Raw}}
	gatewayTrustWithBoth := Trust{Roots: p.roots, Intermediates: []*x509.Certificate{p.gatewayCA.Cert, p.agentCA.Cert}}

	cases := []struct {
		name    string
		cert    *tls.Certificate
		trust   Trust
		at      time.Time
		usage   x509.ExtKeyUsage
		want    string
		wantErr string // 空表示通过
	}{
		{"网关核对 agent：通过", agentA, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), ""},
		{"网关核对 agent：拨 A 拿到 B 的证书", agentA, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-b"), "identity is matr:agent:cl-a, want matr:agent:cl-b"},
		{"网关核对 agent：对端出示网关证书", gw, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "verify peer certificate"},
		{"网关核对 agent：别的根签的同名证书", rogueAgent, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "verify peer certificate"},
		{"网关核对 agent：不在信任材料里的 agent 中间 CA", extraAgent, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "verify peer certificate"},
		{"网关核对 agent：根直接签的叶子", fromRoot, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "not issued by a trusted intermediate"},
		{"网关核对 agent：两个 URI", twoURIs, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "exactly one URI"},
		{"网关核对 agent：带 DNS 名字", withDNS, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "DNS, IP or email"},
		{"网关核对 agent：没有服务端认证用途", agentClientOnly, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "verify peer certificate"},
		{"网关核对 agent：已过期", agentA, p.agentTrust(), now.Add(pki.DefaultAgentValidity + time.Hour), x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "verify peer certificate"},
		{"网关核对 agent：尚未生效", agentA, p.agentTrust(), now.Add(-time.Hour), x509.ExtKeyUsageServerAuth, AgentURI("cl-a"), "verify peer certificate"},
		{"agent 核对网关：通过", gw, p.gatewayTrust(), now, x509.ExtKeyUsageClientAuth, GatewayURI, ""},
		{"agent 核对网关：对端出示 agent 证书", agentA, p.gatewayTrust(), now, x509.ExtKeyUsageClientAuth, GatewayURI, "verify peer certificate"},
		{"agent 核对网关：agent 证书带着网关中间 CA", agentWithGatewayCA, p.gatewayTrust(), now, x509.ExtKeyUsageClientAuth, GatewayURI, "verify peer certificate"},
		{"agent 核对网关：信任材料里两类中间 CA 都有时按身份拒绝 agent 证书", agentA, gatewayTrustWithBoth, now, x509.ExtKeyUsageClientAuth, GatewayURI, "identity is matr:agent:cl-a, want matr:gateway"},
		{"agent 核对网关：对端出示主机证书", host, p.gatewayTrust(), now, x509.ExtKeyUsageClientAuth, GatewayURI, "verify peer certificate"},
		{"agent 核对网关：别的根签的网关证书", rogueGateway, p.gatewayTrust(), now, x509.ExtKeyUsageClientAuth, GatewayURI, "verify peer certificate"},
		{"agent 核对网关：agent 中间 CA 签的 matr:gateway", gatewayFromAgentCA, p.gatewayTrust(), now, x509.ExtKeyUsageClientAuth, GatewayURI, "verify peer certificate"},
		{"agent 核对网关：hub 时钟已过网关证书有效期", gw, p.gatewayTrust(), now.Add(pki.GatewayTunnelValidity + time.Hour), x509.ExtKeyUsageClientAuth, GatewayURI, "verify peer certificate"},
		{"peer 之间：网关证书当服务端证书", gw, p.gatewayTrust(), now, x509.ExtKeyUsageServerAuth, GatewayURI, ""},
		{"主机证书当服务端证书", host, Trust{Roots: p.roots, Intermediates: []*x509.Certificate{p.hostCA.Cert}}, now, x509.ExtKeyUsageServerAuth, pki.MachineURI(pki.KindHost, "h-1"), "verify peer certificate"},
		{"没有信任材料", gw, Trust{}, now, x509.ExtKeyUsageClientAuth, GatewayURI, "no platform roots"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyPeer(chainOf(t, tc.cert), tc.trust, tc.at, tc.usage, tc.want)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("应通过，得到 %v", err)
			case tc.wantErr != "" && err == nil:
				t.Fatal("应拒绝，却通过了")
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("错误 = %v，期望包含 %q", err, tc.wantErr)
			}
		})
	}
	if err := VerifyPeer(nil, p.agentTrust(), now, x509.ExtKeyUsageServerAuth, AgentURI("cl-a")); err == nil {
		t.Fatal("没有证书应拒绝")
	}
}

func TestNames(t *testing.T) {
	if got := AgentHost("cl-1"); got != "cl-1.agent.matrspace.invalid" {
		t.Fatalf("AgentHost = %q", got)
	}
	if AgentURI("cl-1") != "matr:agent:cl-1" || GatewayURI != "matr:gateway" {
		t.Fatalf("URI = %q %q", AgentURI("cl-1"), GatewayURI)
	}
}
