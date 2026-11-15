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

package oci

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// LeafSpec 描述一张测试用的签名证书。
type LeafSpec struct {
	Name     string
	EKU      []x509.ExtKeyUsage // nil 表示不带扩展密钥用途扩展
	Emails   []string
	DNS      []string
	Validity [2]time.Duration // 相对现在的起止
	Rogue    bool             // 由另一个不受信的根签发
}

// DefaultLeaves 是验证 10 用到的几类证书。
func DefaultLeaves() []LeafSpec {
	yr := 365 * 24 * time.Hour
	return []LeafSpec{
		{Name: "codesign", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}, Emails: []string{"release@acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}},
		{Name: "serverauth", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, Emails: []string{"release@acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}},
		{Name: "noeku", EKU: nil, Emails: []string{"release@acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}},
		{Name: "anyeku", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, Emails: []string{"release@acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}},
		{Name: "other", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}, Emails: []string{"intern@acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}},
		{Name: "expired", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}, Emails: []string{"release@acme.example"}, Validity: [2]time.Duration{-48 * time.Hour, -24 * time.Hour}},
		{Name: "dnsonly", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}, DNS: []string{"release.acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}},
		{Name: "rogue", EKU: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}, Emails: []string{"release@acme.example"}, Validity: [2]time.Duration{-time.Hour, yr}, Rogue: true},
	}
}

func writePEM(path, typ string, der []byte) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600)
}

func newKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

type ca struct {
	cert *x509.Certificate
	key  crypto.Signer
}

func mkCA(cn string, parent *ca) (*ca, error) {
	k, err := newKey()
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Acme Spike"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	pc, pk := tpl, crypto.Signer(k)
	if parent != nil {
		pc, pk = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, pc, &k.PublicKey, pk)
	if err != nil {
		return nil, err
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &ca{cert: c, key: k}, nil
}

// GeneratePKI 生成私有根 CA、中间 CA 与 DefaultLeaves 的各张证书，写到 dir。
func GeneratePKI(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	rootCA, err := mkCA("Acme Spike Root CA", nil)
	if err != nil {
		return err
	}
	intCA, err := mkCA("Acme Spike Code Signing CA", rootCA)
	if err != nil {
		return err
	}
	rogueRoot, err := mkCA("Rogue Root CA", nil)
	if err != nil {
		return err
	}
	for name, c := range map[string]*ca{"root": rootCA, "intermediate": intCA, "rogue-root": rogueRoot} {
		if err := writePEM(filepath.Join(dir, name+".pem"), "CERTIFICATE", c.cert.Raw); err != nil {
			return err
		}
	}
	chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: intCA.cert.Raw}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootCA.cert.Raw})...)
	if err := os.WriteFile(filepath.Join(dir, "chain.pem"), chain, 0o600); err != nil {
		return err
	}
	for _, l := range DefaultLeaves() {
		k, err := newKey()
		if err != nil {
			return err
		}
		tpl := &x509.Certificate{
			SerialNumber:   serial(),
			Subject:        pkix.Name{CommonName: "acme " + l.Name, Organization: []string{"Acme Spike"}},
			NotBefore:      time.Now().Add(l.Validity[0]),
			NotAfter:       time.Now().Add(l.Validity[1]),
			KeyUsage:       x509.KeyUsageDigitalSignature,
			ExtKeyUsage:    l.EKU,
			EmailAddresses: l.Emails,
			DNSNames:       l.DNS,
		}
		issuer := intCA
		if l.Rogue {
			issuer = rogueRoot
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, issuer.cert, &k.PublicKey, issuer.key)
		if err != nil {
			return err
		}
		if err := writePEM(filepath.Join(dir, "leaf-"+l.Name+".pem"), "CERTIFICATE", der); err != nil {
			return err
		}
		kd, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return err
		}
		if err := writePEM(filepath.Join(dir, "leaf-"+l.Name+".key"), "PRIVATE KEY", kd); err != nil {
			return err
		}
	}
	return nil
}
