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
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"time"
)

// rootCommonName 是平台根 CA 的 CN。
const rootCommonName = "MatrSpace root CA"

// NewRoot 生成平台根 CA：自签、10 年、MaxPathLen 1（只签中间 CA）、KeyUsage 只有 CertSign 与 CRLSign。
func NewRoot(now time.Time) (*CA, error) {
	key, err := newKey()
	if err != nil {
		return nil, err
	}
	sn, err := serialNumber()
	if err != nil {
		return nil, err
	}
	nb := notBefore(now, time.Time{})
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: rootCommonName, Organization: []string{organization}},
		NotBefore:             nb,
		NotAfter:              notAfter(now, RootValidity, nil),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{Cert: cert, Key: key}, nil
}

// ResignRoot 用同一把私钥重签根证书，只把路径长度约束放宽到 1（决定 K-70，多集群规格 C5）。
//
// v0.3.0-alpha.1 的根 CA 是 MaxPathLenZero，签不了中间 CA。重签保留主体（原样的 DER）、主体密钥标识、
// 有效期与公钥，所以 SPKI 指纹不变，已经钉住指纹的地方不受影响；但浏览器里导入过的旧根仍是路径长度 0，
// 新链在它下面验不过，用户要重新导入 ca.crt（写进发行说明）。
func ResignRoot(old *x509.Certificate, key crypto.Signer) (*x509.Certificate, error) {
	if !keyMatches(key, old) {
		return nil, errors.New("root CA private key does not match the root certificate")
	}
	sn, err := serialNumber()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		RawSubject:            old.RawSubject,
		SubjectKeyId:          old.SubjectKeyId,
		NotBefore:             old.NotBefore,
		NotAfter:              old.NotAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// pathLenZero 报告 CA 证书是否带“路径长度 0”的约束，即签不了中间 CA。
func pathLenZero(c *x509.Certificate) bool { return c.MaxPathLen == 0 && c.MaxPathLenZero }

// checkRoot 核对一张证书能当平台根：自签的 CA、可签证书、路径长度允许下面再有一层。
// 路径长度为 0 时返回 errRootPathLenZero，调用方据此决定重签（自己的根）还是拒绝（用户导入的根）。
func checkRoot(c *x509.Certificate) error {
	if !c.BasicConstraintsValid || !c.IsCA {
		return errors.New("root certificate is not a CA certificate")
	}
	if c.KeyUsage != 0 && c.KeyUsage&x509.KeyUsageCertSign == 0 {
		return errors.New("root certificate lacks the certificate-signing key usage")
	}
	if err := c.CheckSignatureFrom(c); err != nil {
		return fmt.Errorf("root certificate is not self-signed: %w", err)
	}
	if pathLenZero(c) {
		return errRootPathLenZero
	}
	return nil
}

var errRootPathLenZero = errors.New("root certificate has path length constraint 0 and cannot sign intermediate CAs")
