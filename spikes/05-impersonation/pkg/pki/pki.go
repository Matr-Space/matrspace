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

// Package pki 为原型生成一次性的开发证书：一个 CA，网关服务端证书，隧道内层的网关客户端证书，
// 每个集群一张 agent 证书（外层作客户端证书、内层作服务端证书），以及断言签名密钥。
// 只用于验证，证书与私钥不提交。
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// AgentDNS 返回 agent 证书里的 DNS 名，网关在内层 TLS 上按它核对集群 ID。
func AgentDNS(clusterID string) string { return clusterID + ".agent.matr.invalid" }

// Generate 在 dir 下生成全部文件。
func Generate(dir string, clusterIDs []string, extraIPs []string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "v05-dev-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(30 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return err
	}
	caCert, _ := x509.ParseCertificate(caDER)
	if err := writePair(dir, "ca", caDER, caKey); err != nil {
		return err
	}
	serial := int64(2)
	issue := func(name, cn string, dns []string, ips []net.IP, usages []x509.ExtKeyUsage) error {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		t := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(30 * 24 * time.Hour),
			DNSNames:     dns,
			IPAddresses:  ips,
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  usages,
		}
		serial++
		der, err := x509.CreateCertificate(rand.Reader, t, caCert, &k.PublicKey, caKey)
		if err != nil {
			return err
		}
		return writePair(dir, name, der, k)
	}
	ips := []net.IP{net.ParseIP("127.0.0.1")}
	for _, s := range extraIPs {
		if ip := net.ParseIP(s); ip != nil {
			ips = append(ips, ip)
		}
	}
	if err := issue("gateway", "v05-gateway", []string{"localhost"}, ips, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}); err != nil {
		return err
	}
	if err := issue("tunnel-client", "matr:gateway", nil, nil, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}); err != nil {
		return err
	}
	for _, id := range clusterIDs {
		if err := issue("agent-"+id, "matr:agent:"+id, []string{AgentDNS(id)}, nil,
			[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}); err != nil {
			return err
		}
	}
	ak, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	akDER, _ := x509.MarshalECPrivateKey(ak)
	if err := os.WriteFile(filepath.Join(dir, "assertion.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: akDER}), 0o600); err != nil {
		return err
	}
	pubDER, _ := x509.MarshalPKIXPublicKey(&ak.PublicKey)
	return os.WriteFile(filepath.Join(dir, "assertion.pub"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), 0o644)
}

func writePair(dir, name string, der []byte, k *ecdsa.PrivateKey) error {
	if err := os.WriteFile(filepath.Join(dir, name+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	return os.WriteFile(filepath.Join(dir, name+".key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600)
}

// LoadPair 读证书与私钥。
func LoadPair(dir, name string) (tls.Certificate, error) {
	return tls.LoadX509KeyPair(filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key"))
}

// LoadPool 读 CA。
func LoadPool(path string) (*x509.CertPool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p := x509.NewCertPool()
	if !p.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("%s 里没有证书", path)
	}
	return p, nil
}

// LoadSigningKey 读断言签名私钥。
func LoadSigningKey(path string) (*ecdsa.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("没有 PEM 块")
	}
	return x509.ParseECPrivateKey(blk.Bytes)
}

// LoadPublicKey 读断言验签公钥。
func LoadPublicKey(path string) (*ecdsa.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("没有 PEM 块")
	}
	k, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("不是 ECDSA 公钥")
	}
	return ek, nil
}
