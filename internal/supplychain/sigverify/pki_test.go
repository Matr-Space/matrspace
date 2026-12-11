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

package sigverify_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/supplychain/sign"
)

// 测试用的私有 CA 与签名证书（移植自验证 10 原型的 pki.go）。全部在测试运行时生成，只在内存里。

type leafSpec struct {
	name     string
	eku      []x509.ExtKeyUsage // nil 表示不带扩展密钥用途扩展
	emails   []string
	dns      []string
	validity [2]time.Duration // 相对现在的起止
	rogue    bool             // 由另一个不受信的根签发
}

// 验证 10 §5.7 的几类叶证书。
func leafSpecs() []leafSpec {
	yr := 365 * 24 * time.Hour
	ok := [2]time.Duration{-time.Hour, yr}
	codeSigning := []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}
	return []leafSpec{
		{name: "codesign", eku: codeSigning, emails: []string{"release@acme.example"}, validity: ok},
		{name: "serverauth", eku: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, emails: []string{"release@acme.example"}, validity: ok},
		{name: "noeku", emails: []string{"release@acme.example"}, validity: ok},
		{name: "anyeku", eku: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, emails: []string{"release@acme.example"}, validity: ok},
		{name: "other", eku: codeSigning, emails: []string{"intern@acme.example"}, validity: ok},
		{name: "expired", eku: codeSigning, emails: []string{"release@acme.example"}, validity: [2]time.Duration{-48 * time.Hour, -24 * time.Hour}},
		{name: "dnsonly", eku: codeSigning, dns: []string{"release.acme.example"}, validity: ok},
		// 电子邮件 SAN 是别人，另带一个像发布身份的 DNS SAN（RFC 0003 §4.2 第 ① 条：DNS 型不算身份）。
		{name: "dnsextra", eku: codeSigning, emails: []string{"intern@acme.example"}, dns: []string{"release.acme.example"}, validity: ok},
		{name: "rogue", eku: codeSigning, emails: []string{"release@acme.example"}, validity: ok, rogue: true},
	}
}

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

type testLeaf struct {
	cert *x509.Certificate
	kp   *sign.Keypair
}

type testPKI struct {
	root, intermediate, rogue *testCA
	leaves                    map[string]testLeaf
}

func serial(t *testing.T) *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func newKeypair(t *testing.T) *sign.Keypair {
	t.Helper()
	kp, err := sign.NewKeypair(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	return kp
}

func mkCA(t *testing.T, cn string, parent *testCA) *testCA {
	t.Helper()
	k := newKey(t)
	tpl := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Acme Test"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	issuer, issuerKey := tpl, k
	if parent != nil {
		issuer, issuerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, issuer, &k.PublicKey, issuerKey)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: c, key: k}
}

func newTestPKI(t *testing.T) *testPKI {
	t.Helper()
	p := &testPKI{leaves: map[string]testLeaf{}}
	p.root = mkCA(t, "Acme Test Root CA", nil)
	p.intermediate = mkCA(t, "Acme Test Code Signing CA", p.root)
	p.rogue = mkCA(t, "Rogue Root CA", nil)
	for _, l := range leafSpecs() {
		k := newKey(t)
		tpl := &x509.Certificate{
			SerialNumber:   serial(t),
			Subject:        pkix.Name{CommonName: "acme " + l.name, Organization: []string{"Acme Test"}},
			NotBefore:      time.Now().Add(l.validity[0]),
			NotAfter:       time.Now().Add(l.validity[1]),
			KeyUsage:       x509.KeyUsageDigitalSignature,
			ExtKeyUsage:    l.eku,
			EmailAddresses: l.emails,
			DNSNames:       l.dns,
		}
		issuer := p.intermediate
		if l.rogue {
			issuer = p.rogue
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, issuer.cert, &k.PublicKey, issuer.key)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		kp, err := sign.NewKeypair(k)
		if err != nil {
			t.Fatal(err)
		}
		p.leaves[l.name] = testLeaf{cert: c, kp: kp}
	}
	return p
}
