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

// Package jws 是集群断言的签发与校验：JWS Compact 序列化，算法 ES256（ECDSA P-256 加 SHA-256，签名是
// 定长 64 字节的 r‖s，RFC 7518 §3.4），只用标准库。
//
// 断言的契约（头名、声明集、受众、rth）在上一级的 internal/assertion；本包只实现其中的 Issuer 与
// Verifier 两个接口，外加公钥的 JWK 表示（jwk.go）。网关与 agent 都引用本包，彼此仍不相互引用。
//
// 设计依据：RFC 0001 §6.1（显式类型、算法一律 ES256）、§6.6（断言的七项检查）、§7.1（assertion 用途的
// 密钥）；RFC 0002 §9.5。JOSE 头固定为
// {"alg":"ES256","kid":"assertion-<hex12(sha256(SPKI))>","typ":"matr-assertion+jwt"}，不接受其他 alg、
// typ 与头参数（决定 K-2，取代决定 R-4 的 EdDSA）。声明里不认识的忽略，认识的类型与取值严格检查，
// 必带声明缺了或为 null 即拒绝（决定 K-5）。公钥集在单集群模式下取自进程内的密钥环，多集群时经
// /agent/v1/jwks 刷新（v0.3.0 计划 P2.4）。
package jws

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/assertion"
)

// Type 是断言的 JOSE typ（RFC 0001 §6.1）。
const Type = "matr-assertion+jwt"

// Algorithm 是断言唯一接受的签名算法（RFC 0001 §6.1，决定 K-2）。
const Algorithm = "ES256"

// signatureSize 是 ES256 签名的字节数：r 与 s 各 32 字节，大端定长（RFC 7518 §3.4）。
const signatureSize = 64

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	Typ string `json:"typ"`
}

// b64 解码时拒绝非规范的编码（末尾多余的位不为零），一个值只有一种写法。
var b64 = base64.RawURLEncoding.Strict()

// SigningKey 给出当前在用的签名密钥与它的标识。internal/authserver 的 SigningRing 满足它；轮换时
// 换在用密钥不用改签发方（RFC 0001 §7.4）。
type SigningKey interface {
	Active() (signer crypto.Signer, keyID string, err error)
}

// SingleKey 是只有一把密钥的 SigningKey，供测试与不轮换的场合使用。
type SingleKey struct {
	ID     string
	Signer crypto.Signer
}

// Active 实现 SigningKey。
func (k SingleKey) Active() (crypto.Signer, string, error) {
	if k.Signer == nil || k.ID == "" {
		return nil, "", errors.New("jws: no signing key")
	}
	return k.Signer, k.ID, nil
}

// Issuer 用 assertion 用途的 P-256 私钥签发断言，实现 assertion.Issuer。
type Issuer struct {
	// Key 给出在用的签名私钥与密钥标识；私钥必须是 P-256 的 ECDSA 密钥。
	Key SigningKey
	// Now 供测试替换时钟；为空时取 time.Now。
	Now func() time.Time
}

var _ assertion.Issuer = (*Issuer)(nil)

// Issue 补齐 ver、iat、exp（调用方没给时），签名并返回。jti 必须由调用方给出：它同时用作
// Audit-ID（RFC 0001 §3.3）。
func (i *Issuer) Issue(_ context.Context, c assertion.Claims) (assertion.Signed, error) {
	if i.Key == nil {
		return assertion.Signed{}, errors.New("jws: issuer has no signing key")
	}
	signer, kid, err := i.Key.Active()
	if err != nil {
		return assertion.Signed{}, fmt.Errorf("jws: signing key: %w", err)
	}
	if kid == "" {
		return assertion.Signed{}, errors.New("jws: signing key has no key id")
	}
	if _, err := p256(signer.Public()); err != nil {
		return assertion.Signed{}, err
	}
	if c.ID == "" {
		return assertion.Signed{}, errors.New("jws: claims.jti is required")
	}
	now := time.Now
	if i.Now != nil {
		now = i.Now
	}
	t := now()
	c.Version = assertion.Version
	if c.IssuedAt == 0 {
		c.IssuedAt = t.Unix()
	}
	if c.ExpiresAt == 0 {
		c.ExpiresAt = t.Add(assertion.Lifetime).Unix()
	}
	if c.Groups == nil {
		c.Groups = []string{} // groups 是必带声明：没有组也写 []，不写 null
	}
	h, err := json.Marshal(header{Alg: Algorithm, Kid: kid, Typ: Type})
	if err != nil {
		return assertion.Signed{}, err
	}
	p, err := json.Marshal(c)
	if err != nil {
		return assertion.Signed{}, err
	}
	signingInput := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sig, err := sign(signer, signingInput)
	if err != nil {
		return assertion.Signed{}, err
	}
	return assertion.Signed{
		Token:     signingInput + "." + b64.EncodeToString(sig),
		ID:        c.ID,
		ExpiresAt: time.Unix(c.ExpiresAt, 0),
	}, nil
}

// sign 对签名输入做 SHA-256，用 crypto.Signer 签名（外部密钥管理也只给这个接口，RFC 0001 §7.2），再把
// ASN.1 DER 的 (r, s) 转成 JWS 的定长 r‖s。
func sign(signer crypto.Signer, signingInput string) ([]byte, error) {
	sum := sha256.Sum256([]byte(signingInput))
	der, err := signer.Sign(rand.Reader, sum[:], crypto.SHA256)
	if err != nil {
		return nil, fmt.Errorf("jws: sign: %w", err)
	}
	var rs struct{ R, S *big.Int }
	rest, err := asn1.Unmarshal(der, &rs)
	if err != nil || len(rest) != 0 || !inP256Range(rs.R) || !inP256Range(rs.S) {
		return nil, errors.New("jws: signer returned a malformed ECDSA signature")
	}
	sig := make([]byte, signatureSize)
	rs.R.FillBytes(sig[:signatureSize/2])
	rs.S.FillBytes(sig[signatureSize/2:])
	return sig, nil
}

func inP256Range(v *big.Int) bool {
	return v != nil && v.Sign() > 0 && v.Cmp(elliptic.P256().Params().N) < 0
}

// p256 确认公钥是 P-256 的 ECDSA 公钥：ES256 只能用这一条曲线（RFC 7518 §3.4）。
func p256(pub crypto.PublicKey) (*ecdsa.PublicKey, error) {
	k, ok := pub.(*ecdsa.PublicKey)
	if !ok || k == nil || k.Curve != elliptic.P256() {
		return nil, fmt.Errorf("jws: key is %T, not an ECDSA P-256 key", pub)
	}
	return k, nil
}

// KeySet 按 kid 查验签公钥。多集群的 agent 的实现在未知 kid 时触发一次限流的公钥集刷新（RFC 0001
// §6.6 第 1 项；v0.3.0 计划 P2.4）。
type KeySet interface {
	PublicKey(kid string) (*ecdsa.PublicKey, bool)
}

// StaticKeys 是固定的公钥集。
type StaticKeys map[string]*ecdsa.PublicKey

// PublicKey 实现 KeySet。
func (s StaticKeys) PublicKey(kid string) (*ecdsa.PublicKey, bool) {
	k, ok := s[kid]
	return k, ok
}

// NewStaticKeys 把密钥环的公钥（kid → 公钥）转成 StaticKeys；有一把不是 P-256 的 ECDSA 公钥即报错。
func NewStaticKeys(keys map[string]crypto.PublicKey) (StaticKeys, error) {
	out := make(StaticKeys, len(keys))
	for kid, pub := range keys {
		k, err := p256(pub)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", kid, err)
		}
		out[kid] = k
	}
	return out, nil
}

// 校验失败的原因。agent 只把原因写进日志与审计，响应里只说“断言无效”。
var (
	ErrMalformed   = errors.New("assertion malformed")
	ErrHeader      = errors.New("assertion header not accepted")
	ErrUnknownKey  = errors.New("assertion key id unknown")
	ErrSignature   = errors.New("assertion signature invalid")
	ErrVersion     = errors.New("assertion version unsupported")
	ErrIssuer      = errors.New("assertion issuer mismatch")
	ErrAudience    = errors.New("assertion audience mismatch")
	ErrExpired     = errors.New("assertion expired or not yet valid")
	ErrLifetime    = errors.New("assertion lifetime too long")
	ErrBinding     = errors.New("assertion request binding mismatch")
	ErrClaimValues = errors.New("assertion claim values invalid")
	ErrReplay      = errors.New("assertion replayed")
)

// Verifier 是 agent 一侧的七项检查（RFC 0001 §6.6），实现 assertion.Verifier。
type Verifier struct {
	// Keys 是验签公钥集（只放 assertion 用途的公钥，RFC 0001 §6.1 验证方矩阵）。
	Keys KeySet
	// Issuer 是期望的签发方：hub 的对外入口地址，iss 必须恰等于它（RFC 0001 §6.1“先核对 typ，再核对
	// iss、aud 与密钥用途”）。
	Issuer string
	// Now 供测试替换时钟；为空时取 time.Now。多集群的 agent 传入“hub 时钟的估计值”（RFC 0001 §6.6 第 4 项）。
	Now func() time.Time

	mu   sync.Mutex
	seen map[string]time.Time // jti -> 到期时间
}

var _ assertion.Verifier = (*Verifier)(nil)

// Verify 逐项检查，全部通过才返回声明。
func (v *Verifier) Verify(_ context.Context, token string, audience assertion.ClusterID, binding assertion.RequestBinding) (*assertion.Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrMalformed
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, ErrMalformed
	}
	// 1. 类型、算法与密钥标识。头只有这三项：crit、jku、jwk、x5u 之类一律不接受，免得“头里自带公钥
	//    或公钥地址”这一类混淆。
	var h header
	if err := jsonv2.Unmarshal(hb, &h, jsonv2.RejectUnknownMembers(true)); err != nil {
		return nil, ErrHeader
	}
	if h.Typ != Type || h.Alg != Algorithm || h.Kid == "" {
		return nil, ErrHeader
	}
	if v.Keys == nil {
		return nil, ErrUnknownKey
	}
	key, ok := v.Keys.PublicKey(h.Kid)
	if !ok || key == nil || key.Curve != elliptic.P256() {
		return nil, ErrUnknownKey
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != signatureSize {
		return nil, ErrSignature
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(sig[:signatureSize/2])
	s := new(big.Int).SetBytes(sig[signatureSize/2:])
	if !ecdsa.Verify(key, sum[:], r, s) {
		return nil, ErrSignature
	}
	pb, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformed
	}
	// 声明：不认识的忽略（RFC 0001 §6.6 第 2 项）；认识的类型必须对，名字区分大小写，同名声明出现两次
	// 即拒绝（encoding/json/v2 的默认行为）。
	var c assertion.Claims
	if err := jsonv2.Unmarshal(pb, &c); err != nil {
		return nil, ErrMalformed
	}
	// 2. 格式版本。
	if c.Version != assertion.Version {
		return nil, ErrVersion
	}
	// 必带声明不能缺，也不能是 null：json/v2 把两者都解成零值，groups 的 null 与 [] 由此分不出来，
	// Verifier.Issuer 为空时缺 iss 也查不出。按版本 1 的声明表查，所以放在版本检查之后。
	if !hasRequiredClaims(pb) {
		return nil, ErrMalformed
	}
	if c.Issuer != v.Issuer {
		return nil, ErrIssuer
	}
	// 3. 受众。
	if c.Audience != assertion.Audience(audience) {
		return nil, ErrAudience
	}
	// 4. 有效期。
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	t := now()
	iat, exp := time.Unix(c.IssuedAt, 0), time.Unix(c.ExpiresAt, 0)
	if exp.Sub(iat) > assertion.MaxLifetime || !exp.After(iat) {
		return nil, ErrLifetime
	}
	if t.After(exp.Add(assertion.ClockSkew)) || t.Before(iat.Add(-assertion.ClockSkew)) {
		return nil, ErrExpired
	}
	// 5. 请求绑定。
	if c.RequestHash != binding.Hash() {
		return nil, ErrBinding
	}
	// 6. 通道、凭据类别、scope、mcp 与平台前缀。
	if err := CheckClaimValues(&c); err != nil {
		return nil, err
	}
	// 7. jti 去重：在有效期（加偏差）内同一个 jti 只接受一次。
	if !v.remember(c.ID, exp.Add(assertion.ClockSkew), t) {
		return nil, ErrReplay
	}
	return &c, nil
}

// CheckClaimValues 是第 6 项：认识的声明取值严格检查（RFC 0001 §6.6 声明表、§6.1“不认识的取值拒绝”；
// MCP 规格 13.5；决定 K-5）。签发方签名之前也调它，两侧按同一份规则。返回的错误都包着 ErrClaimValues。
func CheckClaimValues(c *assertion.Claims) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrClaimValues}, args...)...)
	}
	if c.UID == "" || c.ID == "" || c.RequestID == "" {
		return bad("uid, jti and rid are required")
	}
	if !platformName(c.Subject) {
		return bad("sub %q is not a platform principal", c.Subject)
	}
	for _, g := range c.Groups {
		if !platformName(g) {
			return bad("group %q is not a platform group", g)
		}
	}
	// extension 类别只走每扩展的回调 impersonator（RFC 0003 §8.7），共用身份不接受；随它出现的
	// ocred、ext 因此也不该出现。
	if c.OriginalCredential != "" || c.Extension != "" {
		return bad("ocred and ext are only for extension callbacks")
	}
	switch c.Channel {
	case assertion.ChannelConsole:
		switch c.Credential {
		case assertion.CredentialSession, assertion.CredentialOIDC, assertion.CredentialPAT, assertion.CredentialServiceAccount:
		default:
			return bad("credential %q is not accepted on the console channel", c.Credential)
		}
		if c.MCP != nil {
			return bad("mcp is only for the mcp channel")
		}
	case assertion.ChannelMCP:
		switch c.Credential {
		case assertion.CredentialOIDC, assertion.CredentialServiceAccount, assertion.CredentialDelegated:
		default:
			return bad("credential %q is not accepted on the mcp channel", c.Credential)
		}
		if c.MCP == nil || c.MCP.Client == "" || c.MCP.Tool == "" {
			return bad("mcp channel requires mcp.client and mcp.tool")
		}
		if c.Scope != assertion.ScopeRead && c.Scope != assertion.ScopeWrite {
			return bad("mcp channel requires scope read or write, got %q", c.Scope)
		}
	default:
		return bad("unknown channel %q", c.Channel)
	}
	// scope 只在 pat、serviceaccount 与 mcp 通道出现，而且在这些情况下必带（RFC 0001 §6.6 声明表）。
	switch c.Scope {
	case "", assertion.ScopeRead, assertion.ScopeWrite, assertion.ScopeAdmin:
	default:
		return bad("unknown scope %q", c.Scope)
	}
	scoped := c.Channel == assertion.ChannelMCP ||
		c.Credential == assertion.CredentialPAT || c.Credential == assertion.CredentialServiceAccount
	if scoped != (c.Scope != "") {
		return bad("scope %q does not fit credential %q on channel %q", c.Scope, c.Credential, c.Channel)
	}
	if c.MaxConnectionAge < 0 || c.MaxConnectionAge > int64(assertion.MaxConnectionAgeLimit/time.Second) {
		return bad("cmax %d out of range", c.MaxConnectionAge)
	}
	return nil
}

// requiredClaims 是版本 1 的必带声明（RFC 0001 §6.6 声明表“必带”一列为“是”的）。
var requiredClaims = []string{"ver", "iss", "aud", "sub", "uid", "groups", "chan", "cred", "jti", "rid", "rth", "iat", "exp"}

// hasRequiredClaims 判断声明集里必带的声明都在，且取值不是 null。名字区分大小写，与解码 Claims 时一致。
func hasRequiredClaims(payload []byte) bool {
	var m map[string]jsontext.Value
	if err := jsonv2.Unmarshal(payload, &m); err != nil {
		return false
	}
	for _, name := range requiredClaims {
		if v, ok := m[name]; !ok || v.Kind() == jsontext.KindNull {
			return false
		}
	}
	return true
}

// platformName 判断主体名或组名带平台前缀（RFC 0001 §3.1、§6.6 第 6 项）：以 matr: 开头，自然也就不以
// system: 开头。
func platformName(s string) bool {
	return strings.HasPrefix(s, assertion.Prefix) && len(s) > len(assertion.Prefix)
}

func (v *Verifier) remember(jti string, until, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seen == nil {
		v.seen = map[string]time.Time{}
	}
	if len(v.seen) > 4096 {
		for k, e := range v.seen {
			if now.After(e) {
				delete(v.seen, k)
			}
		}
	}
	if e, ok := v.seen[jti]; ok && !now.After(e) {
		return false
	}
	v.seen[jti] = until
	return true
}

// NewRequestID 返回一个入口请求 ID：16 字节随机数的十六进制。
func NewRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return hex.EncodeToString(b[:])
}
