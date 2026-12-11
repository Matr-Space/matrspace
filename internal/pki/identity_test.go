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

package pki

import (
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"net"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestVerifyMachineChain(t *testing.T) {
	p := newTestPKI(t, testNow)
	other := newTestPKI(t, testNow) // 另一套 PKI：别的 CA
	issue := func(pk *testPKI, tmpl LeafTemplate) *x509.Certificate {
		t.Helper()
		l, err := IssueLeaf(pk.ints[tmpl.Issuer], tmpl, testNow)
		if err != nil {
			t.Fatal(err)
		}
		return l.Cert
	}
	agentCert := issue(p, AgentTemplate(testClusterID, DefaultAgentValidity))
	hostCert := issue(p, HostTemplate("node-1", DefaultHostValidity))
	gwCert := issue(p, GatewayTunnelTemplate())
	ingressCert := issue(p, IngressTemplate(mustNames(t, "hub.example.test"), Names{}))
	foreignAgent := issue(other, AgentTemplate(testClusterID, DefaultAgentValidity))
	rootSigned, _ := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "matr:agent:" + testClusterID}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:        []*url.URL{{Scheme: "matr", Opaque: "agent:" + testClusterID}},
	}, p.root.Cert, p.root.Key)
	// 用 agent 中间 CA 硬签一张多带 DNS 名的 agent 证书（模板签不出）。
	agentWithDNS, _ := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "matr:agent:" + testClusterID}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:        []*url.URL{{Scheme: "matr", Opaque: "agent:" + testClusterID}},
		DNSNames:    []string{"evil.example.test"},
	}, p.ints[KindAgent].Cert, p.ints[KindAgent].Key)

	agentInts := []*x509.Certificate{p.ints[KindAgent].Cert}
	tests := []struct {
		name   string
		chain  []*x509.Certificate
		ints   []*x509.Certificate
		roots  *x509.CertPool
		at     time.Time
		kind   Kind
		ok     bool
		wantID string
	}{
		{name: "agent", chain: []*x509.Certificate{agentCert}, ints: agentInts, kind: KindAgent, ok: true, wantID: testClusterID},
		{name: "agent with its intermediate attached", chain: []*x509.Certificate{agentCert, p.ints[KindAgent].Cert}, ints: agentInts, kind: KindAgent, ok: true, wantID: testClusterID},
		{name: "host", chain: []*x509.Certificate{hostCert}, ints: []*x509.Certificate{p.ints[KindHost].Cert}, kind: KindHost, ok: true, wantID: "node-1"},
		{name: "gateway", chain: []*x509.Certificate{gwCert}, ints: []*x509.Certificate{p.ints[KindGateway].Cert}, kind: KindGateway, ok: true},
		{name: "another platform's CA", chain: []*x509.Certificate{foreignAgent}, ints: agentInts, kind: KindAgent},
		{name: "another platform's intermediate offered by the peer", chain: []*x509.Certificate{foreignAgent, other.ints[KindAgent].Cert}, ints: agentInts, kind: KindAgent},
		{name: "host certificate with its intermediate where an agent is expected", chain: []*x509.Certificate{hostCert, p.ints[KindHost].Cert}, ints: agentInts, kind: KindAgent},
		{name: "agent certificate as a gateway certificate", chain: []*x509.Certificate{agentCert}, ints: []*x509.Certificate{p.ints[KindGateway].Cert}, kind: KindGateway},
		{name: "agent certificate with the agent CA but kind gateway", chain: []*x509.Certificate{agentCert}, ints: agentInts, kind: KindGateway},
		{name: "gateway certificate as an agent certificate", chain: []*x509.Certificate{gwCert}, ints: []*x509.Certificate{p.ints[KindGateway].Cert}, kind: KindAgent},
		{name: "ingress certificate as a machine certificate", chain: []*x509.Certificate{ingressCert}, ints: []*x509.Certificate{p.ints[KindServer].Cert}, kind: KindAgent},
		{name: "issued directly by the root", chain: []*x509.Certificate{rootSigned}, ints: agentInts, kind: KindAgent},
		{name: "extra DNS name", chain: []*x509.Certificate{agentWithDNS}, ints: agentInts, kind: KindAgent},
		{name: "expired", chain: []*x509.Certificate{agentCert}, ints: agentInts, at: agentCert.NotAfter.Add(time.Second), kind: KindAgent},
		{name: "not yet valid", chain: []*x509.Certificate{agentCert}, ints: agentInts, at: agentCert.NotBefore.Add(-time.Second), kind: KindAgent},
		{name: "wrong roots", chain: []*x509.Certificate{agentCert}, ints: agentInts, roots: other.roots(), kind: KindAgent},
		{name: "no certificate", ints: agentInts, kind: KindAgent},
		{name: "server is not a machine kind", chain: []*x509.Certificate{ingressCert}, ints: []*x509.Certificate{p.ints[KindServer].Cert}, kind: KindServer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := tt.at
			if at.IsZero() {
				at = testNow
			}
			roots := tt.roots
			if roots == nil {
				roots = p.roots()
			}
			id, leaf, err := VerifyMachineChain(tt.chain, tt.ints, roots, at, tt.kind)
			if tt.ok != (err == nil) {
				t.Fatalf("err = %v, want ok=%v", err, tt.ok)
			}
			if tt.ok && (id != tt.wantID || leaf != tt.chain[0]) {
				t.Fatalf("id = %q, want %q", id, tt.wantID)
			}
		})
	}
}

func TestIdentityFromCert(t *testing.T) {
	mk := func(uris []string, dns []string, ips []net.IP) *x509.Certificate {
		c := &x509.Certificate{DNSNames: dns, IPAddresses: ips}
		for _, s := range uris {
			u, err := url.Parse(s)
			if err != nil {
				t.Fatal(err)
			}
			c.URIs = append(c.URIs, u)
		}
		return c
	}
	tests := []struct {
		name     string
		cert     *x509.Certificate
		wantKind Kind
		wantID   string
		wantErr  bool
	}{
		{name: "agent", cert: mk([]string{"matr:agent:" + testClusterID}, nil, nil), wantKind: KindAgent, wantID: testClusterID},
		{name: "host", cert: mk([]string{"matr:host:node-1"}, nil, nil), wantKind: KindHost, wantID: "node-1"},
		{name: "gateway", cert: mk([]string{"matr:gateway"}, nil, nil), wantKind: KindGateway},
		{name: "gateway with an ID", cert: mk([]string{"matr:gateway:x"}, nil, nil), wantErr: true},
		{name: "agent without an ID", cert: mk([]string{"matr:agent:"}, nil, nil), wantErr: true},
		{name: "uppercase ID", cert: mk([]string{"matr:agent:ABC"}, nil, nil), wantErr: true},
		{name: "ID with a slash", cert: mk([]string{"matr:agent:a/b"}, nil, nil), wantErr: true},
		{name: "unknown kind", cert: mk([]string{"matr:user:alice"}, nil, nil), wantErr: true},
		{name: "other scheme", cert: mk([]string{"spiffe://matr/agent/x"}, nil, nil), wantErr: true},
		{name: "hierarchical URI", cert: mk([]string{"matr://agent/x"}, nil, nil), wantErr: true},
		{name: "with a query", cert: mk([]string{"matr:agent:x?y=1"}, nil, nil), wantErr: true},
		{name: "two URIs", cert: mk([]string{"matr:agent:a", "matr:agent:b"}, nil, nil), wantErr: true},
		{name: "no URI", cert: mk(nil, nil, nil), wantErr: true},
		{name: "extra DNS name", cert: mk([]string{"matr:agent:a"}, []string{"a.example.test"}, nil), wantErr: true},
		{name: "extra IP", cert: mk([]string{"matr:agent:a"}, nil, []net.IP{net.ParseIP("10.0.0.1")}), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, id, err := IdentityFromCert(tt.cert)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && (kind != tt.wantKind || id != tt.wantID) {
				t.Fatalf("got %q %q", kind, id)
			}
		})
	}
	for _, k := range []Kind{KindAgent, KindHost} {
		if got := MachineURI(k, "x"); got != "matr:"+string(k)+":x" {
			t.Errorf("MachineURI(%s) = %q", k, got)
		}
	}
	if MachineURI(KindGateway, "ignored") != "matr:gateway" {
		t.Error("gateway URI has no ID")
	}
}

func TestSPKIFingerprint(t *testing.T) {
	root, err := NewRoot(testNow)
	if err != nil {
		t.Fatal(err)
	}
	fp := SPKIFingerprint(root.Cert)
	if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(fp) {
		t.Fatalf("fingerprint %q", fp)
	}
	sum := sha256.Sum256(root.Cert.RawSubjectPublicKeyInfo)
	if fp != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatal("fingerprint is not the SHA-256 of the SubjectPublicKeyInfo")
	}
	resigned, err := ResignRoot(root.Cert, root.Key)
	if err != nil {
		t.Fatal(err)
	}
	if SPKIFingerprint(resigned) != fp || resigned.Equal(root.Cert) {
		t.Fatal("re-signing changes the certificate but not the fingerprint")
	}
	if got, err := NormalizeFingerprint("  SHA256:" + strings.ToUpper(fp[7:]) + "\n"); err != nil || got != fp {
		t.Fatalf("NormalizeFingerprint = %q, %v", got, err)
	}
	for _, bad := range []string{"", fp[7:], "sha1:" + fp[7:], fp + "00", "sha256:" + strings.Repeat("g", 64)} {
		if _, err := NormalizeFingerprint(bad); err == nil {
			t.Errorf("NormalizeFingerprint(%q) should fail", bad)
		}
	}
}
