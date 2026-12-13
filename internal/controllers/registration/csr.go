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

package registration

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"matrspace.com/matrspace/internal/registration/token"
)

// MaxCSRLength 是 spec.csr 与 spec.publicKey 的长度上限（与 Enrollment CRD 的校验一致，RFC 0002 附录 B.2）。
const MaxCSRLength = 4096

// oidSubjectAltName 是主体备用名扩展的 OID；CSR 的 extensionRequest 里只允许它一项。
var oidSubjectAltName = asn1.ObjectIdentifier{2, 5, 29, 17}

// ValidateCSR 核对一个入网或续期请求里的 CSR（多集群规格 MC-05 第 5 步；RFC 0002 §4.3“只取公钥”）：
//
//   - csrPEM 恰是一个 CERTIFICATE REQUEST 块（前后只许空白），PKCS#10 自签名验得过，签名算法是 ECDSA
//     加 SHA-256/384/512；
//   - 公钥是 ECDSA P-256，且与 pubPEM（PUBLIC KEY 块，PKIX）逐字节相同：网关用 spec.publicKey 核对轮询签名，
//     签发用的却是 CSR 里的公钥，两者不同就成了“轮询的是一把钥匙、拿证书的是另一把”；
//   - 不带 DNS、IP、邮箱主体备用名；URI 主体备用名为空，或恰为 wantURISAN 这一个（wantURISAN 为空时不许带）；
//   - extensionRequest 里除主体备用名之外不带任何扩展：用途、基本约束之类一律由签发模板决定，CSR 请求了别的
//     用途即拒绝，而不是悄悄忽略（RFC 0002 §4.2 第 9 步）。
//
// 主题（Subject）不看：证书的主题由模板决定。主机注册控制器（生命周期规格 §7.2）以 "matr:host:<ID>" 调用。
func ValidateCSR(csrPEM, pubPEM, wantURISAN string) error {
	_, err := parseCSR(csrPEM, pubPEM, wantURISAN)
	return err
}

// parseCSR 做 ValidateCSR 的核对，返回解析出的 CSR（签发要用它的公钥，续期要用它的 DER）。
func parseCSR(csrPEM, pubPEM, wantURISAN string) (*x509.CertificateRequest, error) {
	if len(csrPEM) > MaxCSRLength || len(pubPEM) > MaxCSRLength {
		return nil, fmt.Errorf("csr and publicKey must be at most %d bytes", MaxCSRLength)
	}
	der, err := singlePEM(csrPEM, "CERTIFICATE REQUEST")
	if err != nil {
		return nil, fmt.Errorf("csr: %w", err)
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, fmt.Errorf("csr: %w", err)
	}
	switch csr.SignatureAlgorithm {
	case x509.ECDSAWithSHA256, x509.ECDSAWithSHA384, x509.ECDSAWithSHA512:
	default:
		return nil, fmt.Errorf("csr is signed with %s, want ECDSA with SHA-256/384/512", csr.SignatureAlgorithm)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("csr signature: %w", err)
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("csr public key must be ECDSA P-256")
	}
	spki, err := singlePEM(pubPEM, "PUBLIC KEY")
	if err != nil {
		return nil, fmt.Errorf("publicKey: %w", err)
	}
	if !bytes.Equal(spki, csr.RawSubjectPublicKeyInfo) {
		return nil, errors.New("csr public key differs from spec.publicKey")
	}
	if len(csr.DNSNames) > 0 || len(csr.IPAddresses) > 0 || len(csr.EmailAddresses) > 0 {
		return nil, errors.New("csr requests DNS, IP or email names; machine certificates carry none")
	}
	switch {
	case len(csr.URIs) == 0:
	case len(csr.URIs) == 1 && wantURISAN != "" && csr.URIs[0].String() == wantURISAN:
	default:
		uris := make([]string, 0, len(csr.URIs))
		for _, u := range csr.URIs {
			uris = append(uris, u.String())
		}
		if wantURISAN == "" {
			return nil, fmt.Errorf("csr requests URI names %v; none are allowed", uris)
		}
		return nil, fmt.Errorf("csr requests URI names %v; only %s is allowed", uris, wantURISAN)
	}
	for _, ext := range csr.Extensions {
		if !ext.Id.Equal(oidSubjectAltName) {
			return nil, fmt.Errorf("csr requests extension %s; only subjectAltName is allowed", ext.Id)
		}
	}
	return csr, nil
}

// singlePEM 解出恰好一个类型为 typ 的 PEM 块，块前后只许空白。
func singlePEM(s, typ string) ([]byte, error) {
	b, rest := pem.Decode([]byte(s))
	if b == nil {
		return nil, fmt.Errorf("no PEM block")
	}
	if b.Type != typ {
		return nil, fmt.Errorf("PEM block is %q, want %q", b.Type, typ)
	}
	if len(b.Headers) > 0 {
		return nil, errors.New("PEM block has headers")
	}
	if strings.TrimSpace(string(rest)) != "" {
		return nil, errors.New("trailing data after the PEM block")
	}
	return b.Bytes, nil
}

// parsePublicKeyPEM 解析一个 PKIX 公钥 PEM，只接受 ECDSA P-256。
func parsePublicKeyPEM(s string) (*ecdsa.PublicKey, error) {
	der, err := singlePEM(s, "PUBLIC KEY")
	if err != nil {
		return nil, err
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	pub, ok := k.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("public key must be ECDSA P-256")
	}
	return pub, nil
}

// VerifyRenewalProof 用 pubPEM（身份记录里的 PKIX 公钥）验证续期的持有证明 proofB64：签的是 csrDER 与 Enrollment
// 名 name（线格式见 token.ProofMessage；RFC 0002 §4.4 第 2、4 步）。该用哪一张证书的公钥由调用方按身份记录定
// （最后一张，它从未被网关见到时也接受上一张）。主机注册控制器（生命周期规格 §7.2）同样调用它。
func VerifyRenewalProof(pubPEM string, csrDER []byte, name, proofB64 string) error {
	pub, err := parsePublicKeyPEM(pubPEM)
	if err != nil {
		return fmt.Errorf("recorded public key: %w", err)
	}
	return token.VerifyProof(pub, csrDER, name, proofB64)
}
