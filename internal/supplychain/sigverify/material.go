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

package sigverify

import (
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Key 是一把受信的公钥。
type Key struct {
	// ID 是钥匙标识，只用于结果与错误信息（如 matrspace-root-2026、TrustRoot 里的标识）。
	ID string
	// PublicKey 是公钥（ECDSA、RSA、Ed25519 由 sigstore-go 支持；平台自己的钥匙一律 ECDSA P-256）。
	PublicKey crypto.PublicKey
	// NotBefore、NotAfter 是有效期，零值表示不限。发布验签用不限的钥匙（设计 4.10：已镜像的版本永远
	// 可以校验）；扩展的 TrustRoot 按 RFC 0003 §4.5 写有效期。
	NotBefore, NotAfter time.Time
}

// CertificateAuthority 是一个私有 CA：根证书与签发签名证书的中间证书。中间证书必须写在这里：bundle 里
// 带的证书链不被接受（决定 H-6，RFC 0003 §4.2 第 ② ③ 条）。
type CertificateAuthority struct {
	Root          *x509.Certificate
	Intermediates []*x509.Certificate
}

// Identity 是 CA 型信任根可接受的签名证书主体（RFC 0003 §4.2 identities[]）。四项只写一项：SAN 或主题的
// 精确值，或整串匹配的正则（自动加首尾锚定）。SAN 只指电子邮件或 URI 型（RFC 0003 §4.2 第 ① 条，决定
// H-6）：只和证书的电子邮件与 URI 型 SAN 比，DNS 型 SAN 不参与（企业 CA 签的服务器证书也带 DNS 名，
// 不能让它们冒充代码签名身份）；精确值既不像电子邮件也不是带 scheme 的 URI 时材料不可用。
// 主题按 x509 Name.String() 的写法，如 "CN=acme codesign,O=Acme"。
type Identity struct {
	SAN           string
	SANRegExp     string
	Subject       string
	SubjectRegExp string
}

// Material 是验签的信任材料：公钥，或私有 CA 加可接受的身份，两种可以同时给出。bundle 带的是公钥提示
// 时只用 Keys，带的是证书时只用 CertificateAuthorities 与 Identities。
type Material struct {
	Keys                   []Key
	CertificateAuthorities []CertificateAuthority
	Identities             []Identity
}

// KeyMaterial 返回不限有效期的公钥材料（发布验签的形态）。
func KeyMaterial(keys ...crypto.PublicKey) Material {
	var m Material
	for i, k := range keys {
		m.Keys = append(m.Keys, Key{ID: fmt.Sprintf("key-%d", i), PublicKey: k})
	}
	return m
}

type compiledIdentity struct {
	id Identity
	re *regexp.Regexp
}

// validate 检查材料并编译身份正则。CA 型材料没有身份或正则写错时不可用（RFC 0003 §4.2：Ready=False）。
func (m Material) validate() ([]compiledIdentity, error) {
	if len(m.Keys) == 0 && len(m.CertificateAuthorities) == 0 {
		return nil, errors.New("sigverify: no trusted keys or certificate authorities")
	}
	for i, k := range m.Keys {
		if k.PublicKey == nil {
			return nil, fmt.Errorf("sigverify: key %d (%s) is empty", i, k.ID)
		}
		if !k.NotBefore.IsZero() && !k.NotAfter.IsZero() && k.NotAfter.Before(k.NotBefore) {
			return nil, fmt.Errorf("sigverify: key %s: notAfter is before notBefore", k.ID)
		}
	}
	for i, ca := range m.CertificateAuthorities {
		if ca.Root == nil {
			return nil, fmt.Errorf("sigverify: certificate authority %d has no root", i)
		}
	}
	if len(m.CertificateAuthorities) == 0 {
		if len(m.Identities) > 0 {
			return nil, errors.New("sigverify: identities given without certificate authorities")
		}
		return nil, nil
	}
	if len(m.Identities) == 0 {
		return nil, errors.New("sigverify: certificate authorities need at least one identity")
	}
	var out []compiledIdentity
	for i, id := range m.Identities {
		set := 0
		for _, v := range []string{id.SAN, id.SANRegExp, id.Subject, id.SubjectRegExp} {
			if v != "" {
				set++
			}
		}
		if set != 1 {
			return nil, fmt.Errorf("sigverify: identity %d must set exactly one of san, sanRegExp, subject, subjectRegExp", i)
		}
		if id.SAN != "" && !emailOrURI(id.SAN) {
			return nil, fmt.Errorf("sigverify: identity %d: san %q is neither an email address nor a URI", i, id.SAN)
		}
		ci := compiledIdentity{id: id}
		if re := id.SANRegExp + id.SubjectRegExp; re != "" {
			c, err := regexp.Compile("^(?:" + re + ")$")
			if err != nil {
				return nil, fmt.Errorf("sigverify: identity %d: %w", i, err)
			}
			ci.re = c
		}
		out = append(out, ci)
	}
	return out, nil
}

// matchIdentity 是验签之后由我们自己做的身份核对：主题或 SAN 的精确值或整串正则（RFC 0003 §4.2）。
// sigstore-go 的 CertificateIdentity 只按 SAN 且要求 Fulcio 的 issuer 扩展，私有 CA 下不用它（验证 10 §5.7）。
func matchIdentity(ids []compiledIdentity, c *x509.Certificate) error {
	sans := identitySANs(c)
	subj := c.Subject.String()
	for _, ci := range ids {
		switch {
		case ci.id.SAN != "":
			for _, s := range sans {
				if s == ci.id.SAN {
					return nil
				}
			}
		case ci.id.SANRegExp != "":
			for _, s := range sans {
				if ci.re.MatchString(s) {
					return nil
				}
			}
		case ci.id.Subject != "":
			if subj == ci.id.Subject {
				return nil
			}
		case ci.id.SubjectRegExp != "":
			if ci.re.MatchString(subj) {
				return nil
			}
		}
	}
	return fmt.Errorf("identity mismatch: subject=%q sans=%v", subj, sans)
}

// checkCodeSigning 要求签名证书的扩展密钥用途明确含 codeSigning。sigstore-go 交给 x509.Verify 核对，
// 后者把“没有 EKU 扩展”与 anyExtendedKeyUsage 都当作允许，所以由我们补上（验证 10 §5.7，RFC 0003 §4.2）。
func checkCodeSigning(c *x509.Certificate) error {
	for _, u := range c.ExtKeyUsage {
		if u == x509.ExtKeyUsageCodeSigning {
			return nil
		}
	}
	return fmt.Errorf("signing certificate lacks the codeSigning extended key usage (has %s)", ekuString(c))
}

func ekuString(c *x509.Certificate) string {
	if len(c.ExtKeyUsage) == 0 && len(c.UnknownExtKeyUsage) == 0 {
		return "none"
	}
	var s []string
	for _, u := range c.ExtKeyUsage {
		switch u {
		case x509.ExtKeyUsageCodeSigning:
			s = append(s, "codeSigning")
		case x509.ExtKeyUsageServerAuth:
			s = append(s, "serverAuth")
		case x509.ExtKeyUsageClientAuth:
			s = append(s, "clientAuth")
		case x509.ExtKeyUsageAny:
			s = append(s, "any")
		default:
			s = append(s, fmt.Sprintf("eku(%d)", u))
		}
	}
	for _, oid := range c.UnknownExtKeyUsage {
		s = append(s, oid.String())
	}
	return strings.Join(s, ",")
}

// identitySANs 是可以当作身份比对的 SAN：电子邮件与 URI 型。
func identitySANs(c *x509.Certificate) []string {
	var s []string
	s = append(s, c.EmailAddresses...)
	for _, u := range c.URIs {
		s = append(s, u.String())
	}
	return s
}

// certSANs 是报告里列出的全部 SAN，DNS 型也列上，便于看清证书是什么。
func certSANs(c *x509.Certificate) []string {
	return append(identitySANs(c), c.DNSNames...)
}

// emailOrURI 判断身份里的 SAN 精确值是电子邮件（含 @）还是带 scheme 的 URI（如 spiffe://…、urn:…）。
// 只是尽早报错：真正的约束在 matchIdentity，DNS 型 SAN 根本不参与比对。
func emailOrURI(s string) bool {
	if strings.Contains(s, "@") {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme != ""
}
