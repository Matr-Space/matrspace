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
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"slices"
	"time"
)

// IntermediateEKU 返回中间 CA 上的扩展密钥用途。中间 CA 上的 EKU 限制它签出的证书：Go 的 x509.Verify 沿链
// 嵌套检查，所以主机中间 CA（只有客户端认证）签出的证书当不了服务端证书。
//
//   - server：服务端认证（入口证书、仓库证书）；
//   - agent：客户端认证与服务端认证（agent 证书在隧道内的 TLS 里当服务端证书，RFC 0002 §9.5）；
//   - host：客户端认证；
//   - gateway：客户端认证与服务端认证（peer 之间拿隧道证书做双向 TLS，决定 K-75）；
//   - ext：服务端认证与客户端认证（扩展后端与 webhook 的服务证书、网关访问后端的客户端证书）。
func IntermediateEKU(k Kind) []x509.ExtKeyUsage {
	switch k {
	case KindServer:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	case KindAgent, KindGateway:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
	case KindHost:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	case KindExt:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	}
	return nil
}

// IntermediateCommonName 返回中间 CA 的 CN。
func IntermediateCommonName(k Kind) string { return fmt.Sprintf("MatrSpace %s intermediate CA", k) }

// IssueIntermediate 用根 CA 签出一个中间 CA：3 年（不晚于根）、MaxPathLenZero、EKU 按 IntermediateEKU。
func IssueIntermediate(root *CA, k Kind, now time.Time) (*CA, error) {
	if !k.Valid() {
		return nil, fmt.Errorf("unknown intermediate CA kind %q", k)
	}
	if root == nil || root.Kind != "" {
		return nil, errors.New("intermediate CAs are signed by the root CA only")
	}
	if root.Key == nil {
		return nil, errors.New("root CA private key is not available (the root is kept offline)")
	}
	if err := checkRoot(root.Cert); err != nil {
		return nil, err
	}
	key, err := newKey()
	if err != nil {
		return nil, err
	}
	sn, err := serialNumber()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: IntermediateCommonName(k), Organization: []string{organization}},
		NotBefore:             notBefore(now, time.Time{}),
		NotAfter:              notAfter(now, IntermediateValidity, root.Cert),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		ExtKeyUsage:           IntermediateEKU(k),
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, root.Cert, key.Public(), root.Key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{Kind: k, Cert: cert, Key: key, Chain: []*x509.Certificate{root.Cert}}, nil
}

// checkIntermediate 核对一个读回来的中间 CA：种类对得上、是路径长度 0 的 CA、EKU 与 IntermediateEKU 一致、
// 由 root 签发、私钥与证书成对（key 为 nil 时不核对私钥）。
func checkIntermediate(ca *CA, root *x509.Certificate) error {
	c := ca.Cert
	if !c.BasicConstraintsValid || !c.IsCA || !pathLenZero(c) {
		return fmt.Errorf("%s intermediate CA must be a CA certificate with path length 0", ca.Kind)
	}
	if c.KeyUsage&x509.KeyUsageCertSign == 0 {
		return fmt.Errorf("%s intermediate CA lacks the certificate-signing key usage", ca.Kind)
	}
	want, got := slices.Clone(IntermediateEKU(ca.Kind)), slices.Clone(c.ExtKeyUsage)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) || len(c.UnknownExtKeyUsage) > 0 {
		return fmt.Errorf("%s intermediate CA has extended key usages %v, want %v", ca.Kind, c.ExtKeyUsage, IntermediateEKU(ca.Kind))
	}
	if err := c.CheckSignatureFrom(root); err != nil {
		return fmt.Errorf("%s intermediate CA is not signed by the root CA: %w", ca.Kind, err)
	}
	if ca.Key != nil && !keyMatches(ca.Key, c) {
		return fmt.Errorf("%s intermediate CA private key does not match its certificate", ca.Kind)
	}
	return nil
}
