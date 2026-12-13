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
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/timescale"
)

const testClusterID = "3f0c1a2e-7b4d-4c9a-9e21-5d6f7a8b9c0d"

// 生效时间：now − 5 分钟，向上取整到秒。
func wantNotBefore(now time.Time) time.Time {
	nb := now.Add(-ClockSkew)
	if t := nb.Truncate(time.Second); !t.Equal(nb) {
		return t.Add(time.Second).UTC()
	}
	return nb.UTC()
}

func TestRootTemplate(t *testing.T) {
	root, err := NewRoot(testNow)
	if err != nil {
		t.Fatal(err)
	}
	c := root.Cert
	switch {
	case !c.IsCA || !c.BasicConstraintsValid:
		t.Error("root is not a CA")
	case c.MaxPathLen != 1 || c.MaxPathLenZero:
		t.Errorf("root path length = %d (zero=%v), want 1", c.MaxPathLen, c.MaxPathLenZero)
	case c.KeyUsage != x509.KeyUsageCertSign|x509.KeyUsageCRLSign:
		t.Errorf("root key usage = %v", c.KeyUsage)
	case len(c.ExtKeyUsage) != 0:
		t.Errorf("root has extended key usages %v", c.ExtKeyUsage)
	case len(c.SubjectKeyId) == 0:
		t.Error("root has no subject key ID")
	case !c.NotBefore.Equal(wantNotBefore(testNow)) || !c.NotAfter.Equal(testNow.Add(RootValidity).Truncate(time.Second)):
		t.Errorf("root validity %s–%s", c.NotBefore, c.NotAfter)
	case c.Subject.CommonName != rootCommonName:
		t.Errorf("root CN %q", c.Subject.CommonName)
	}
	if err := c.CheckSignatureFrom(c); err != nil {
		t.Errorf("root is not self-signed: %v", err)
	}
	if k, ok := c.PublicKey.(*ecdsa.PublicKey); !ok || k.Curve != elliptic.P256() {
		t.Errorf("root key is %T, want ECDSA P-256", c.PublicKey)
	}
	if c.SerialNumber.Sign() <= 0 || c.SerialNumber.BitLen() > 128 {
		t.Errorf("serial %x is not a positive 128-bit number", c.SerialNumber)
	}
}

func TestIntermediateTemplates(t *testing.T) {
	p := newTestPKI(t, testNow)
	tests := []struct {
		kind Kind
		eku  []x509.ExtKeyUsage
	}{
		{KindServer, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}},
		{KindAgent, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}},
		{KindHost, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}},
		{KindGateway, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}},
		{KindExt, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			ca := p.ints[tt.kind]
			c := ca.Cert
			if !c.IsCA || !c.BasicConstraintsValid || !c.MaxPathLenZero || c.MaxPathLen != 0 {
				t.Errorf("want a CA with path length 0, got IsCA=%v MaxPathLen=%d zero=%v", c.IsCA, c.MaxPathLen, c.MaxPathLenZero)
			}
			if c.KeyUsage != x509.KeyUsageCertSign|x509.KeyUsageCRLSign {
				t.Errorf("key usage = %v", c.KeyUsage)
			}
			if !slices.Equal(c.ExtKeyUsage, tt.eku) {
				t.Errorf("extended key usages = %v, want %v", c.ExtKeyUsage, tt.eku)
			}
			if c.Subject.CommonName != "MatrSpace "+string(tt.kind)+" intermediate CA" {
				t.Errorf("CN %q", c.Subject.CommonName)
			}
			if !c.NotAfter.Equal(testNow.Add(IntermediateValidity).Truncate(time.Second)) {
				t.Errorf("not after %s", c.NotAfter)
			}
			if _, err := c.Verify(x509.VerifyOptions{Roots: p.roots(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, CurrentTime: testNow}); err != nil {
				t.Errorf("intermediate does not chain to the root: %v", err)
			}
			if ca.Kind != tt.kind || len(ca.Chain) != 1 || !ca.Chain[0].Equal(p.root.Cert) {
				t.Errorf("CA bookkeeping kind=%q chain=%d", ca.Kind, len(ca.Chain))
			}
		})
	}
}

// 中间 CA 不晚于根到期：链上任何一张过期就整条验不过。
func TestIntermediateCappedByRoot(t *testing.T) {
	root, err := NewRoot(testNow.Add(-RootValidity + 24*time.Hour)) // 根只剩一天多
	if err != nil {
		t.Fatal(err)
	}
	ca, err := IssueIntermediate(root, KindAgent, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !ca.Cert.NotAfter.Equal(root.Cert.NotAfter) {
		t.Fatalf("intermediate not after %s, root %s", ca.Cert.NotAfter, root.Cert.NotAfter)
	}
	if _, err := IssueIntermediate(&CA{Cert: root.Cert}, KindAgent, testNow); err == nil {
		t.Fatal("issuing without the root key should fail")
	}
	if _, err := IssueIntermediate(root, Kind("nope"), testNow); err == nil {
		t.Fatal("unknown kind should fail")
	}
}

func TestLeafTemplates(t *testing.T) {
	p := newTestPKI(t, testNow)
	ingress := mustNames(t, "hub.example.test", "10.0.0.5")
	auth := mustNames(t, "auth.example.test")
	tests := []struct {
		name      string
		tmpl      LeafTemplate
		uri       string
		dns       []string
		ips       []string
		eku       []x509.ExtKeyUsage
		forbidden x509.ExtKeyUsage // 不能通过的用途
		// validity 是协议规定的有效期（模板里的原值）；compressed 表示测试构建里签进证书的是
		// timescale.Scale(validity)（internal/timescale 包文档“经过 Scale”一栏），生产构建里两者相同。
		validity   time.Duration
		compressed bool
	}{
		{name: "agent", tmpl: AgentTemplate(testClusterID, DefaultAgentValidity), uri: "matr:agent:" + testClusterID,
			eku: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, forbidden: x509.ExtKeyUsageCodeSigning, validity: 30 * 24 * time.Hour, compressed: true},
		{name: "host", tmpl: HostTemplate("node-7", DefaultHostValidity), uri: "matr:host:node-7",
			eku: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, forbidden: x509.ExtKeyUsageServerAuth, validity: 30 * 24 * time.Hour, compressed: true},
		{name: "gateway tunnel", tmpl: GatewayTunnelTemplate(), uri: "matr:gateway",
			eku: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, forbidden: x509.ExtKeyUsageCodeSigning, validity: 30 * 24 * time.Hour, compressed: true},
		{name: "ingress with auth origin", tmpl: IngressTemplate(ingress, auth), dns: []string{"hub.example.test", "auth.example.test"}, ips: []string{"10.0.0.5"},
			eku: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, forbidden: x509.ExtKeyUsageClientAuth, validity: 365 * 24 * time.Hour},
		{name: "registry", tmpl: RegistryTemplate(mustNames(t, "registry.example.test", "10.0.0.6", "localhost", "127.0.0.1")),
			dns: []string{"registry.example.test", "localhost"}, ips: []string{"10.0.0.6", "127.0.0.1"},
			eku: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, forbidden: x509.ExtKeyUsageClientAuth, validity: 365 * 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issuer := p.ints[tt.tmpl.Issuer]
			leaf, err := IssueLeaf(issuer, tt.tmpl, testNow)
			if err != nil {
				t.Fatal(err)
			}
			c := leaf.Cert
			if c.IsCA || c.KeyUsage != x509.KeyUsageDigitalSignature {
				t.Errorf("IsCA=%v key usage=%v, want a leaf with digitalSignature only", c.IsCA, c.KeyUsage)
			}
			if !slices.Equal(c.ExtKeyUsage, tt.eku) {
				t.Errorf("extended key usages = %v, want %v", c.ExtKeyUsage, tt.eku)
			}
			var uris []string
			for _, u := range c.URIs {
				uris = append(uris, u.String())
			}
			if tt.uri == "" && len(uris) != 0 || tt.uri != "" && !slices.Equal(uris, []string{tt.uri}) {
				t.Errorf("URIs = %v, want %q", uris, tt.uri)
			}
			if tt.uri != "" && c.Subject.CommonName != tt.uri {
				t.Errorf("CN %q, want the URI", c.Subject.CommonName)
			}
			var ips []string
			for _, ip := range c.IPAddresses {
				ips = append(ips, ip.String())
			}
			if !slices.Equal(c.DNSNames, tt.dns) || !slices.Equal(ips, tt.ips) {
				t.Errorf("DNS %v IP %v, want %v %v", c.DNSNames, ips, tt.dns, tt.ips)
			}
			issued := tt.validity
			if tt.compressed {
				issued = timescale.Scale(tt.validity)
			}
			if tt.tmpl.Validity != tt.validity || tt.tmpl.IssuedValidity() != issued {
				t.Errorf("template validity %s, issued %s; want %s, issued %s", tt.tmpl.Validity, tt.tmpl.IssuedValidity(), tt.validity, issued)
			}
			if !c.NotBefore.Equal(wantNotBefore(testNow)) || !c.NotAfter.Equal(testNow.Add(issued).Truncate(time.Second)) {
				t.Errorf("validity %s–%s", c.NotBefore, c.NotAfter)
			}
			if c.SerialNumber.Sign() <= 0 || c.SerialNumber.BitLen() > 128 {
				t.Errorf("serial %x", c.SerialNumber)
			}
			inter := x509.NewCertPool()
			inter.AddCert(issuer.Cert)
			for _, u := range tt.eku {
				chains, err := c.Verify(x509.VerifyOptions{Roots: p.roots(), Intermediates: inter, CurrentTime: testNow, KeyUsages: []x509.ExtKeyUsage{u}})
				if err != nil {
					t.Errorf("verify for %v: %v", u, err)
				} else if len(chains[0]) != 3 {
					t.Errorf("chain length %d, want leaf → intermediate → root", len(chains[0]))
				}
			}
			if _, err := c.Verify(x509.VerifyOptions{Roots: p.roots(), Intermediates: inter, CurrentTime: testNow, KeyUsages: []x509.ExtKeyUsage{tt.forbidden}}); err == nil {
				t.Errorf("verify for %v should fail", tt.forbidden)
			}
			for _, name := range append(slices.Clone(tt.dns), tt.ips...) {
				if _, err := c.Verify(x509.VerifyOptions{Roots: p.roots(), Intermediates: inter, CurrentTime: testNow, DNSName: name}); err != nil {
					t.Errorf("verify name %s: %v", name, err)
				}
			}
			if !bytes.HasPrefix(leaf.CertPEM(), EncodeCertsPEM(c)) || !bytes.HasSuffix(leaf.CertPEM(), EncodeCertsPEM(issuer.Cert)) {
				t.Error("CertPEM is not leaf followed by its intermediate")
			}
		})
	}
}

// 根只签中间 CA、中间 CA 只签叶子：中间 CA 下面再挂一层 CA 时链验不过。alpha.1 的根（路径长度 0）
// 签不了中间 CA；同一把私钥重签之后，原来那张中间 CA 证书不用重签就能验过，SPKI 指纹不变（决定 K-70）。
func TestPathLength(t *testing.T) {
	p := newTestPKI(t, testNow)
	agent := p.ints[KindAgent]
	sub, subKey := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "rogue sub-CA"}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}, agent.Cert, agent.Key)
	leaf, _ := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "leaf"}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}, sub, subKey)
	inter := x509.NewCertPool()
	inter.AddCert(agent.Cert)
	inter.AddCert(sub)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: p.roots(), Intermediates: inter, CurrentTime: testNow,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("a CA below an intermediate CA must not verify")
	}

	// alpha.1 的根：路径长度 0。
	alphaRoot, alphaKey := rawCert(t, &x509.Certificate{
		Subject:   pkix.Name{CommonName: rootCommonName, Organization: []string{organization}},
		NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(RootValidity),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
	}, nil, nil)
	if err := checkRoot(alphaRoot); err == nil {
		t.Fatal("a path-length-0 root must be rejected as a platform root")
	}
	server, err := IssueIntermediate(&CA{Cert: alphaRoot, Key: alphaKey}, KindServer, testNow)
	if err == nil {
		t.Fatalf("issuing an intermediate under a path-length-0 root should be refused, got %v", server.Cert.Subject)
	}
	// 绕过检查硬签一张中间 CA，确认 alpha.1 的根下面确实验不过。
	inter2, inter2Key := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: IntermediateCommonName(KindServer)}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, alphaRoot, alphaKey)
	srv, _ := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "matr-apiserver"}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"hub.example.test"},
	}, inter2, inter2Key)
	verify := func(root *x509.Certificate) error {
		roots, ints := x509.NewCertPool(), x509.NewCertPool()
		roots.AddCert(root)
		ints.AddCert(inter2)
		_, err := srv.Verify(x509.VerifyOptions{Roots: roots, Intermediates: ints, DNSName: "hub.example.test", CurrentTime: testNow})
		return err
	}
	if verify(alphaRoot) == nil {
		t.Fatal("chain under the alpha.1 root should not verify")
	}
	resigned, err := ResignRoot(alphaRoot, alphaKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := verify(resigned); err != nil {
		t.Fatalf("chain under the re-signed root: %v", err)
	}
	if resigned.MaxPathLen != 1 || resigned.MaxPathLenZero {
		t.Errorf("re-signed root path length %d", resigned.MaxPathLen)
	}
	if SPKIFingerprint(resigned) != SPKIFingerprint(alphaRoot) || !bytes.Equal(resigned.RawSubject, alphaRoot.RawSubject) ||
		!bytes.Equal(resigned.SubjectKeyId, alphaRoot.SubjectKeyId) || !resigned.NotAfter.Equal(alphaRoot.NotAfter) ||
		!resigned.NotBefore.Equal(alphaRoot.NotBefore) {
		t.Error("re-signing must keep the public key, subject, key ID and validity")
	}
	if resigned.SerialNumber.Cmp(alphaRoot.SerialNumber) == 0 {
		t.Error("re-signed root reuses the serial number")
	}
	other, _ := newKey()
	if _, err := ResignRoot(alphaRoot, other); err == nil {
		t.Error("re-signing with a different key should fail")
	}
}

// 中间 CA 上的 EKU 沿链限制下级：主机中间 CA 只有客户端认证，它下面的证书当不了服务端证书。
func TestIntermediateEKUConstrainsLeaves(t *testing.T) {
	p := newTestPKI(t, testNow)
	host := p.ints[KindHost]
	srv, _ := rawCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "x"}, NotBefore: testNow.Add(-time.Hour), NotAfter: testNow.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"x.example.test"},
	}, host.Cert, host.Key)
	inter := x509.NewCertPool()
	inter.AddCert(host.Cert)
	if _, err := srv.Verify(x509.VerifyOptions{Roots: p.roots(), Intermediates: inter, CurrentTime: testNow}); err == nil {
		t.Fatal("a server certificate under the host intermediate must not verify")
	}
}

func TestSignLeafRejects(t *testing.T) {
	p := newTestPKI(t, testNow)
	p256, _ := newKey()
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	agent := AgentTemplate(testClusterID, DefaultAgentValidity)
	withDNS := agent
	withDNS.DNSNames = []string{"agent.example.test"}
	wrongURI := agent
	wrongURI.URI = "matr:host:" + testClusterID
	serverWithURI := IngressTemplate(mustNames(t, "hub.example.test"), Names{})
	serverWithURI.URI = "matr:agent:" + testClusterID
	hostServerAuth := HostTemplate("node-1", DefaultHostValidity)
	hostServerAuth.ExtKeyUsage = append(hostServerAuth.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
	badDNS := IngressTemplate(Names{DNS: []string{"https://hub.example.test"}}, Names{})
	shortGateway := GatewayTunnelTemplate()
	shortGateway.Validity = 6 * 24 * time.Hour
	longGateway := GatewayTunnelTemplate()
	longGateway.Validity = 91 * 24 * time.Hour
	tests := []struct {
		name string
		ca   *CA
		pub  any
		tmpl LeafTemplate
	}{
		{"agent certificate from the gateway CA", p.ints[KindGateway], p256.Public(), agent},
		{"gateway certificate from the agent CA", p.ints[KindAgent], p256.Public(), GatewayTunnelTemplate()},
		{"ingress certificate from the ext CA", p.ints[KindExt], p256.Public(), IngressTemplate(mustNames(t, "hub.example.test"), Names{})},
		{"agent certificate from the root", p.root, p256.Public(), agent},
		{"RSA key", p.ints[KindAgent], rsaKey.Public(), agent},
		{"P-384 key", p.ints[KindAgent], p384.Public(), agent},
		{"agent validity below 7 days", p.ints[KindAgent], p256.Public(), AgentTemplate(testClusterID, 6*24*time.Hour)},
		{"agent validity above 90 days", p.ints[KindAgent], p256.Public(), AgentTemplate(testClusterID, 91*24*time.Hour)},
		{"host validity above 90 days", p.ints[KindHost], p256.Public(), HostTemplate("node-1", 91*24*time.Hour)},
		{"host validity below 7 days", p.ints[KindHost], p256.Public(), HostTemplate("node-1", 6*24*time.Hour)},
		{"gateway validity below 7 days", p.ints[KindGateway], p256.Public(), shortGateway},
		{"gateway validity above 90 days", p.ints[KindGateway], p256.Public(), longGateway},
		// 测试构建里 30 天压缩后的取值：调用方先 Scale 再传进来就会被压缩两次，任何构建里都拒绝。
		{"agent validity already compressed", p.ints[KindAgent], p256.Public(), AgentTemplate(testClusterID, 10*time.Minute)},
		{"host validity already compressed", p.ints[KindHost], p256.Public(), HostTemplate("node-1", 10*time.Minute)},
		{"agent certificate with a DNS name", p.ints[KindAgent], p256.Public(), withDNS},
		{"agent template carrying a host URI", p.ints[KindAgent], p256.Public(), wrongURI},
		{"uppercase cluster ID", p.ints[KindAgent], p256.Public(), AgentTemplate(strings.ToUpper(testClusterID), DefaultAgentValidity)},
		{"empty cluster ID", p.ints[KindAgent], p256.Public(), AgentTemplate("", DefaultAgentValidity)},
		{"server certificate with an identity URI", p.ints[KindServer], p256.Public(), serverWithURI},
		{"server certificate without names", p.ints[KindServer], p256.Public(), RegistryTemplate(Names{})},
		{"server certificate with an invalid DNS name", p.ints[KindServer], p256.Public(), badDNS},
		{"usage outside the intermediate's EKU", p.ints[KindHost], p256.Public(), hostServerAuth},
		{"CA without its private key", &CA{Kind: KindAgent, Cert: p.ints[KindAgent].Cert}, p256.Public(), agent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if c, err := SignLeaf(tt.ca, tt.pub, tt.tmpl, testNow); err == nil {
				t.Fatalf("SignLeaf should fail, issued %v", c.URIs)
			}
		})
	}
}

// 吊销后重签：生效时间取 max(now − 5m, NotBeforeFloor)，向上取整到秒，编码之后仍不早于 floor（RFC 0002 §4.5）。
func TestNotBeforeFloor(t *testing.T) {
	p := newTestPKI(t, testNow)
	tests := []struct {
		name  string
		floor time.Time
		want  time.Time
	}{
		{"no floor", time.Time{}, time.Date(2026, 12, 11, 8, 25, 1, 0, time.UTC)},
		{"floor before now−5m is ignored", testNow.Add(-time.Hour), time.Date(2026, 12, 11, 8, 25, 1, 0, time.UTC)},
		{"floor with a fraction rounds up", testNow.Add(-time.Minute).Add(200 * time.Millisecond), time.Date(2026, 12, 11, 8, 29, 1, 0, time.UTC)},
		{"whole-second floor is kept", time.Date(2026, 12, 11, 8, 29, 0, 0, time.UTC), time.Date(2026, 12, 11, 8, 29, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := AgentTemplate(testClusterID, DefaultAgentValidity)
			tmpl.NotBeforeFloor = tt.floor
			l, err := IssueLeaf(p.ints[KindAgent], tmpl, testNow)
			if err != nil {
				t.Fatal(err)
			}
			if !l.Cert.NotBefore.Equal(tt.want) {
				t.Fatalf("not before %s, want %s", l.Cert.NotBefore, tt.want)
			}
			if !tt.floor.IsZero() && l.Cert.NotBefore.Before(tt.floor) {
				t.Fatalf("not before %s is earlier than the floor %s", l.Cert.NotBefore, tt.floor)
			}
		})
	}
}

func TestLeafNotAfterCappedByIssuer(t *testing.T) {
	// 中间 CA 只剩签出有效期的三分之一：生产构建里是 10 天，测试构建里按压缩后的 10 分钟算是 200 秒。
	tmpl := AgentTemplate(testClusterID, DefaultAgentValidity)
	p := newTestPKI(t, testNow.Add(-IntermediateValidity+tmpl.IssuedValidity()/3))
	l, err := IssueLeaf(p.ints[KindAgent], tmpl, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !l.Cert.NotAfter.Equal(p.ints[KindAgent].Cert.NotAfter) {
		t.Fatalf("leaf not after %s, intermediate %s", l.Cert.NotAfter, p.ints[KindAgent].Cert.NotAfter)
	}
}

func TestParseNames(t *testing.T) {
	n, err := ParseNames("Hub.Example.Test", "10.0.0.5", "[fd00::1]", " ", "hub.example.test", "10.0.0.5", "*.apps.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(n.DNS, []string{"hub.example.test", "*.apps.example.test"}) || len(n.IPs) != 2 ||
		!n.IPs[1].Equal(net.ParseIP("fd00::1")) {
		t.Fatalf("got %+v", n)
	}
	for _, bad := range []string{"https://hub.example.test", "hub.example.test:30443", "-x.example.test", "a..b", "a.*.b", "sp ace.test", "ümlaut.test"} {
		if _, err := ParseNames(bad); err == nil {
			t.Errorf("ParseNames(%q) should fail", bad)
		}
	}
	u, err := NamesFromURL("https://auth.example.test:30443/login")
	if err != nil || !slices.Equal(u.DNS, []string{"auth.example.test"}) {
		t.Fatalf("NamesFromURL: %+v %v", u, err)
	}
	if u, err := NamesFromURL("https://[fd00::2]:30443"); err != nil || len(u.IPs) != 1 {
		t.Fatalf("NamesFromURL IPv6: %+v %v", u, err)
	}
	if _, err := NamesFromURL("/relative"); err == nil {
		t.Fatal("a URL without host should fail")
	}
	if !mustNames(t, "a.test", "10.0.0.1").Equal(mustNames(t, "10.0.0.1", "A.test")) || mustNames(t, "a.test").Equal(mustNames(t, "b.test")) {
		t.Fatal("Equal compares as sets")
	}
}

func TestKeyPEM(t *testing.T) {
	ec, _ := newKey()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []interface {
		Public() crypto.PublicKey
		Equal(crypto.PrivateKey) bool
	}{ec, rsaKey} {
		data, err := EncodeKeyPEM(k.(crypto.Signer))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(data, []byte("-----BEGIN PRIVATE KEY-----")) {
			t.Errorf("want PKCS#8, got %q", data[:30])
		}
		got, err := ParseKeyPEM(data)
		if err != nil || !k.Equal(got) {
			t.Fatalf("PKCS#8 round trip of %T: %v", k, err)
		}
	}
	sec1, err := x509.MarshalECPrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	for typ, der := range map[string][]byte{"EC PRIVATE KEY": sec1, "RSA PRIVATE KEY": x509.MarshalPKCS1PrivateKey(rsaKey)} {
		if _, err := ParseKeyPEM(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})); err != nil {
			t.Errorf("%s: %v", typ, err)
		}
	}
	if _, err := ParseKeyPEM(pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{1}})); err == nil {
		t.Error("encrypted keys are not supported")
	}
	if _, err := ParseCertsPEM(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1})); err == nil {
		t.Error("a key in a certificate file should be rejected")
	}
	if _, err := ParseCertsPEM([]byte("no PEM here")); err == nil {
		t.Error("data without a certificate should be rejected")
	}
}
