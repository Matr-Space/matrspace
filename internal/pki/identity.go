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
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// fingerprintPrefix 是 SPKI 指纹的前缀（多集群规格 §6 线格式）。
const fingerprintPrefix = "sha256:"

// SPKIFingerprint 返回证书公钥（SubjectPublicKeyInfo DER）的 SHA-256："sha256:" 加 64 位小写十六进制。
// 钉的是公钥而不是整张证书：根证书用同一把私钥重签（决定 K-70）时指纹不变（RFC 0002 §4.3）。
// 安装命令里的 --ingress-fingerprint 就是它；它与发版签名根的 --root-fingerprint 是两回事（决定 K-53）。
func SPKIFingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return fingerprintPrefix + hex.EncodeToString(sum[:])
}

var fingerprintRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// NormalizeFingerprint 校验并规范化一个 SPKI 指纹：去掉首尾空白、十六进制转小写。
func NormalizeFingerprint(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > len(fingerprintPrefix) && strings.EqualFold(s[:len(fingerprintPrefix)], fingerprintPrefix) {
		s = fingerprintPrefix + strings.ToLower(s[len(fingerprintPrefix):])
	}
	if !fingerprintRE.MatchString(s) {
		return "", fmt.Errorf("invalid SPKI fingerprint %q (want sha256:<64 lowercase hex digits>)", s)
	}
	return s, nil
}

// idRE 是集群 ID 与主机 ID 的字符集：小写字母、数字与连字符，1–63 个字符（集群 ID 是小写的 UUIDv4）。
var idRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// parseIdentityURI 解析 matr:agent:<ID>、matr:host:<ID>、matr:gateway。这类 URI 是不透明 URI，
// Go 解析后 Host 为空、内容全在 Opaque 里。
func parseIdentityURI(u *url.URL) (Kind, string, error) {
	if u.Scheme != "matr" || u.Opaque == "" || u.Host != "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", "", fmt.Errorf("not a machine identity URI: %q", u.String())
	}
	kind, id, hasID := strings.Cut(u.Opaque, ":")
	switch Kind(kind) {
	case KindGateway:
		if hasID {
			return "", "", fmt.Errorf("gateway identity takes no ID: %q", u.String())
		}
		return KindGateway, "", nil
	case KindAgent, KindHost:
		if !idRE.MatchString(id) {
			return "", "", fmt.Errorf("invalid %s ID in %q", kind, u.String())
		}
		return Kind(kind), id, nil
	}
	return "", "", fmt.Errorf("unknown machine identity kind in %q", u.String())
}

// IdentityFromCert 取机器身份证书唯一的 URI 主体备用名 matr:<种类>[:<ID>]，返回种类与 ID（网关的 ID 为空）。
// 证书带别的主体备用名（DNS、IP、邮箱）或多于一个 URI 时报错：模板从不签这样的证书。
func IdentityFromCert(c *x509.Certificate) (Kind, string, error) {
	if len(c.DNSNames) > 0 || len(c.IPAddresses) > 0 || len(c.EmailAddresses) > 0 {
		return "", "", errors.New("machine certificate carries DNS, IP or email names")
	}
	if len(c.URIs) != 1 {
		return "", "", fmt.Errorf("machine certificate must carry exactly one URI name, has %d", len(c.URIs))
	}
	return parseIdentityURI(c.URIs[0])
}

// VerifyMachineChain 核对一条机器身份的客户端证书链，返回 ID 与叶子。
//
//   - 只用 intermediates（hub 认可的这一种中间 CA，取自信任包）与 roots 建链，对端随叶子发来的其余证书一律
//     不用：对端塞进别的中间 CA（比如主机中间 CA）也拼不出链；
//   - 链必须恰为“叶子 → intermediates 之一 → 根”，根直接签的证书不算；
//   - 按 at 判断有效期（网关用 hub 时钟，不加容忍），用途为客户端认证（中间 CA 上的 EKU 沿链嵌套检查）；
//   - URI 主体备用名的种类必须是 kind：agent 证书当不了网关证书，反之亦然。
//
// 吊销、集群是否存在、certificatesNotBefore 之类按请求的复查由调用方做（RFC 0002 §4.5）。
func VerifyMachineChain(certs []*x509.Certificate, intermediates []*x509.Certificate, roots *x509.CertPool, at time.Time, kind Kind) (string, *x509.Certificate, error) {
	if !kind.machine() {
		return "", nil, fmt.Errorf("%q is not a machine identity kind", kind)
	}
	if len(certs) == 0 {
		return "", nil, errors.New("no client certificate")
	}
	if roots == nil {
		return "", nil, errors.New("no platform roots")
	}
	leaf := certs[0]
	pool := x509.NewCertPool()
	for _, c := range intermediates {
		pool.AddCert(c)
	}
	chains, err := leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: pool,
		CurrentTime:   at,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return "", nil, fmt.Errorf("verify %s certificate: %w", kind, err)
	}
	viaIntermediate := false
	for _, ch := range chains {
		if len(ch) == 3 && containsCert(intermediates, ch[1]) {
			viaIntermediate = true
			break
		}
	}
	if !viaIntermediate {
		return "", nil, fmt.Errorf("%s certificate is not issued by a %s intermediate CA", kind, kind)
	}
	got, id, err := IdentityFromCert(leaf)
	if err != nil {
		return "", nil, err
	}
	if got != kind {
		return "", nil, fmt.Errorf("certificate identity is %s, want %s", got, kind)
	}
	return id, leaf, nil
}

func containsCert(set []*x509.Certificate, c *x509.Certificate) bool {
	for _, x := range set {
		if x.Equal(c) {
			return true
		}
	}
	return false
}
