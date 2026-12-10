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

// Package jws 是集群断言的签发与校验：JWS Compact 序列化，算法 EdDSA（Ed25519），只用标准库。
//
// 断言的契约（头名、声明集、受众、rth）在上一级的 internal/assertion；本包只实现其中的 Issuer 与
// Verifier 两个接口。网关与 agent 都引用本包，彼此仍不相互引用。
//
// 设计依据：RFC 0001 §6.6（断言的七项检查）、§7.1（assertion 用途的密钥）；RFC 0002 §9.5。
// v0.3.0-alpha.1 的取舍（决定 R-4）：JOSE 头固定为 {"alg":"EdDSA","kid":...,"typ":"matr-assertion+jwt"}，
// 不接受其他 alg；公钥集在单集群模式下取自进程内的密钥环，多集群时经 /agent/v1/jwks 刷新（TODO）。
package jws

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/assertion"
)

// Type 是断言的 JOSE typ。
const Type = "matr-assertion+jwt"

const alg = "EdDSA"

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	Typ string `json:"typ"`
}

var b64 = base64.RawURLEncoding

// Issuer 用一把 Ed25519 私钥签发断言，实现 assertion.Issuer。
type Issuer struct {
	// KeyID 是写进 JOSE 头的密钥标识。
	KeyID string
	// Key 是签名私钥。
	Key ed25519.PrivateKey
	// Now 供测试替换时钟；为空时取 time.Now。
	Now func() time.Time
}

var _ assertion.Issuer = (*Issuer)(nil)

// Issue 补齐 ver、iat、exp（调用方没给时），签名并返回。jti 必须由调用方给出：它同时用作
// Audit-ID（RFC 0001 §3.3）。
func (i *Issuer) Issue(_ context.Context, c assertion.Claims) (assertion.Signed, error) {
	if len(i.Key) != ed25519.PrivateKeySize {
		return assertion.Signed{}, errors.New("jws: issuer has no valid ed25519 key")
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
	h, err := json.Marshal(header{Alg: alg, Kid: i.KeyID, Typ: Type})
	if err != nil {
		return assertion.Signed{}, err
	}
	p, err := json.Marshal(c)
	if err != nil {
		return assertion.Signed{}, err
	}
	signingInput := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sig := ed25519.Sign(i.Key, []byte(signingInput))
	return assertion.Signed{
		Token:     signingInput + "." + b64.EncodeToString(sig),
		ID:        c.ID,
		ExpiresAt: time.Unix(c.ExpiresAt, 0),
	}, nil
}

// KeySet 返回按 kid 查找的公钥。
type KeySet interface {
	PublicKey(kid string) (ed25519.PublicKey, bool)
}

// StaticKeys 是固定的公钥集。
type StaticKeys map[string]ed25519.PublicKey

// PublicKey 实现 KeySet。
func (s StaticKeys) PublicKey(kid string) (ed25519.PublicKey, bool) {
	k, ok := s[kid]
	return k, ok
}

// 校验失败的原因。agent 只把原因写进日志与审计，响应里只说“断言无效”。
var (
	ErrMalformed   = errors.New("assertion malformed")
	ErrSignature   = errors.New("assertion signature invalid")
	ErrVersion     = errors.New("assertion version unsupported")
	ErrAudience    = errors.New("assertion audience mismatch")
	ErrExpired     = errors.New("assertion expired or not yet valid")
	ErrLifetime    = errors.New("assertion lifetime too long")
	ErrBinding     = errors.New("assertion request binding mismatch")
	ErrClaimValues = errors.New("assertion claim values invalid")
	ErrReplay      = errors.New("assertion replayed")
)

// Verifier 是 agent 一侧的七项检查（RFC 0001 §6.6），实现 assertion.Verifier。
type Verifier struct {
	// Keys 是验签公钥集。
	Keys KeySet
	// Now 供测试替换时钟；为空时取 time.Now。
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
	var h header
	if err := json.Unmarshal(hb, &h); err != nil {
		return nil, ErrMalformed
	}
	// 1. 签名与密钥标识：只认 EdDSA 与本格式的 typ。
	if h.Alg != alg || h.Typ != Type || h.Kid == "" {
		return nil, ErrMalformed
	}
	key, ok := v.Keys.PublicKey(h.Kid)
	if !ok {
		return nil, ErrSignature
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, ErrMalformed
	}
	if !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, ErrSignature
	}
	pb, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformed
	}
	var c assertion.Claims
	dec := json.NewDecoder(strings.NewReader(string(pb)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, ErrMalformed
	}
	// 2. 格式版本。
	if c.Version != assertion.Version {
		return nil, ErrVersion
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
	// 6. 通道、凭据类别与平台前缀。
	if err := checkValues(&c); err != nil {
		return nil, err
	}
	// 7. jti 去重：在有效期（加偏差）内同一个 jti 只接受一次。
	if !v.remember(c.ID, exp.Add(assertion.ClockSkew), t) {
		return nil, ErrReplay
	}
	return &c, nil
}

func checkValues(c *assertion.Claims) error {
	switch c.Channel {
	case assertion.ChannelConsole, assertion.ChannelMCP:
	default:
		return ErrClaimValues
	}
	switch c.Credential {
	case assertion.CredentialSession, assertion.CredentialOIDC, assertion.CredentialPAT,
		assertion.CredentialServiceAccount, assertion.CredentialDelegated:
	default:
		// extension 类别只走每扩展的回调 impersonator（RFC 0003 §8.7），共用身份不接受。
		return ErrClaimValues
	}
	if c.Channel == assertion.ChannelMCP && c.Credential == assertion.CredentialSession {
		return ErrClaimValues
	}
	if !strings.HasPrefix(c.Subject, assertion.Prefix) || c.ID == "" {
		return ErrClaimValues
	}
	for _, g := range c.Groups {
		if !strings.HasPrefix(g, assertion.Prefix) {
			return ErrClaimValues
		}
	}
	return nil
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
