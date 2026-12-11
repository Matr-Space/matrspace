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

// Package pki 是平台 PKI（RFC 0002 §4.3–§4.7，决定 H-3；v0.3.0 计划 P0.7，决定 K-48、K-49、K-70、K-75）：
// 一个根 CA、五个中间 CA（服务端、agent、主机、网关、扩展服务），以及由中间 CA 签发的叶子证书的模板。
//
// 层级只有两层：根 CA（MaxPathLen 1）只签中间 CA，中间 CA（MaxPathLen 0）只签叶子。每类叶子只能由对应的
// 中间 CA 签发，SignLeaf 逐项核对模板与签发者，所以一种证书在密码学上当不了另一种，模板写错也签不出别的
// 类型（RFC 0002 §4.3 的两条理由之二）。
//
// 本包只处理证书与 hub 主机上的文件（dir.go）；hub 里的 Secret 与 ConfigMap 由子包 hubpki 写。根 CA 的
// 私钥不进 etcd：它只在 hub 主机的文件系统上（matrctl 引导的 hub），或由用户离线保管（用 Helm 装的 hub，
// matrctl pki import）。
package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"
)

// Kind 是中间 CA 的种类；签发的叶子按签发它的中间 CA 归类。
type Kind string

// 五个中间 CA（RFC 0002 §4.3；扩展服务中间 CA 按裁定 x-02 并进这一层级）。
const (
	KindServer  Kind = "server"
	KindAgent   Kind = "agent"
	KindHost    Kind = "host"
	KindGateway Kind = "gateway"
	KindExt     Kind = "ext"
)

// Kinds 是全部中间 CA 的种类，顺序即 matrctl 输出与归档里的顺序。
var Kinds = []Kind{KindServer, KindAgent, KindHost, KindGateway, KindExt}

// Valid 报告 k 是不是五种之一。
func (k Kind) Valid() bool {
	for _, x := range Kinds {
		if k == x {
			return true
		}
	}
	return false
}

// machine 报告 k 签发的是不是机器身份证书（URI SAN matr:<kind>[:<ID>]，网关的 mTLS 验证器据此认出主体）。
func (k Kind) machine() bool { return k == KindAgent || k == KindHost || k == KindGateway }

// 有效期（RFC 0002 §4.3 的证书表；agent 的上下限见 §4.4 与 Cluster.spec.agent.certificateValidity）。
const (
	RootValidity          = 10 * 365 * 24 * time.Hour
	IntermediateValidity  = 3 * 365 * 24 * time.Hour
	IngressValidity       = 365 * 24 * time.Hour
	RegistryValidity      = 365 * 24 * time.Hour
	GatewayTunnelValidity = 30 * 24 * time.Hour
	DefaultAgentValidity  = 30 * 24 * time.Hour
	MinAgentValidity      = 7 * 24 * time.Hour
	MaxAgentValidity      = 90 * 24 * time.Hour
	DefaultHostValidity   = 30 * 24 * time.Hour

	// ClockSkew 是生效时间往前拨的量，容忍时钟偏差（RFC 0002 §4.3 共同项）。
	ClockSkew = 5 * time.Minute
)

// organization 是平台签出的证书主体里的组织名。
const organization = "MatrSpace"

// CA 是一个可签发的 CA：根 CA 或中间 CA。
type CA struct {
	// Kind 是中间 CA 的种类；根 CA 为空。
	Kind Kind
	Cert *x509.Certificate
	// Key 是私钥。根 CA 由用户离线保管（pki import 的目录）时为 nil：这时能用它核对，不能用它签。
	Key crypto.Signer
	// Chain 是上级证书，不含自己：中间 CA 为 [根]，根 CA 为空。
	Chain []*x509.Certificate
}

// Leaf 是一张叶子证书与它的私钥。
type Leaf struct {
	Cert *x509.Certificate
	Key  crypto.Signer
	// Chain 是签发它的中间 CA（不含根）。服务端要把它随叶子一起发出，客户端只信任根时才验得过。
	Chain []*x509.Certificate
}

// CertPEM 返回叶子加中间 CA 的 PEM（kubernetes.io/tls Secret 的 tls.crt、文件 tls.crt 的内容）。
func (l *Leaf) CertPEM() []byte {
	return EncodeCertsPEM(append([]*x509.Certificate{l.Cert}, l.Chain...)...)
}

// KeyPEM 返回私钥的 PEM（PKCS#8）。
func (l *Leaf) KeyPEM() ([]byte, error) { return EncodeKeyPEM(l.Key) }

// EncodeCertsPEM 把证书依次编码成 PEM。
func EncodeCertsPEM(certs ...*x509.Certificate) []byte {
	var out []byte
	for _, c := range certs {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	return out
}

// ParseCertsPEM 解析 PEM 里的全部证书。没有证书、或夹着别的 PEM 块（比如误放进来的私钥）时报错。
func ParseCertsPEM(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("unexpected PEM block %q in certificate data", b.Type)
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, c)
	}
	if len(certs) == 0 {
		return nil, errors.New("no certificate in PEM data")
	}
	return certs, nil
}

// EncodeKeyPEM 把私钥编码成 PKCS#8 PEM。
func EncodeKeyPEM(key crypto.Signer) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ParseKeyPEM 解析一个私钥：PKCS#8（PRIVATE KEY）、SEC 1（EC PRIVATE KEY，v0.3.0-alpha.1 写的 ca.key 就是这种）
// 或 PKCS#1（RSA PRIVATE KEY，用户自备的根 CA 可能是 RSA）。
func ParseKeyPEM(data []byte) (crypto.Signer, error) {
	b, _ := pem.Decode(data)
	if b == nil {
		return nil, errors.New("no PEM block in private key data")
	}
	var (
		key any
		err error
	)
	switch b.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(b.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(b.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(b.Bytes)
	default:
		return nil, fmt.Errorf("unsupported private key PEM block %q (encrypted keys are not supported)", b.Type)
	}
	if err != nil {
		return nil, err
	}
	s, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("private key of type %T cannot sign", key)
	}
	return s, nil
}

// keyMatches 报告私钥与证书的公钥是否成对。
func keyMatches(key crypto.Signer, cert *x509.Certificate) bool {
	pub, ok := key.Public().(interface{ Equal(crypto.PublicKey) bool })
	return ok && pub.Equal(cert.PublicKey)
}

// newKey 生成平台签出的证书一律使用的 ECDSA P-256 私钥。
func newKey() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// checkSigningKey 核对叶子的公钥是 ECDSA P-256（RFC 0002 §4.3 共同项）。
func checkSigningKey(pub crypto.PublicKey) error {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() {
			return fmt.Errorf("ECDSA key on curve %s, want P-256", k.Curve.Params().Name)
		}
		return nil
	case *rsa.PublicKey:
		return errors.New("RSA key, want ECDSA P-256")
	default:
		return fmt.Errorf("key of type %T, want ECDSA P-256", pub)
	}
}

// serialNumber 返回 128 位的随机正整数（RFC 0002 §4.3 共同项）。
func serialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	for {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return nil, err
		}
		if n.Sign() > 0 {
			return n, nil
		}
	}
}

// notBefore 返回生效时间：max(now − ClockSkew, floor)，向上取整到秒。
//
// 证书里的时间只精确到秒（编码时截掉小数）。吊销后重签取 max(now−5m, spec.agent.certificatesNotBefore)，
// 网关按“生效时间不早于 certificatesNotBefore”复查（RFC 0002 §4.5 第 3 条）；不向上取整的话，刚签的
// 证书会因为被截掉的那几百毫秒被拒。
func notBefore(now, floor time.Time) time.Time {
	nb := now.Add(-ClockSkew)
	if floor.After(nb) {
		nb = floor
	}
	if t := nb.Truncate(time.Second); !t.Equal(nb) {
		nb = t.Add(time.Second)
	}
	return nb.UTC()
}

// notAfter 返回 from+validity，不晚于签发者自己的到期时间：链上任何一张过期，整条链就验不过，
// 写一个签发者撑不到的到期时间没有意义。
func notAfter(from time.Time, validity time.Duration, issuer *x509.Certificate) time.Time {
	na := from.Add(validity).UTC()
	if issuer != nil && issuer.NotAfter.Before(na) {
		na = issuer.NotAfter
	}
	return na
}
