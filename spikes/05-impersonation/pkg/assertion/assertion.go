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

// Package assertion 是集群断言（RFC 0001 §6.6）的最小原型：ES256 签名的 JWT，
// 绑定到单次下游请求（rth），jti 即下游请求 ID，也是发给 kube-apiserver 的 Audit-ID（§3.3 候选 A）。
// 只为验证 5 服务，不是内核实现。
package assertion

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Type 是 JWT 头的 typ。
const Type = "matr-assertion+jwt"

// HeaderName 是断言在隧道内的请求头（RFC 0002 §9.5）。
const HeaderName = "Matr-Assertion"

// MCP 是 mcp 通道的客户端与工具标识。
type MCP struct {
	Client string `json:"client,omitempty"`
	Tool   string `json:"tool,omitempty"`
	CallID string `json:"call,omitempty"`
}

// Claims 是断言的声明（RFC 0001 §6.6 的子集）。
type Claims struct {
	Ver    int      `json:"ver"`
	Iss    string   `json:"iss"`
	Aud    string   `json:"aud"`
	Sub    string   `json:"sub"`
	UID    string   `json:"uid"`
	Groups []string `json:"groups"`
	Chan   string   `json:"chan"`
	Cred   string   `json:"cred"`
	OCred  string   `json:"ocred,omitempty"`
	Scope  string   `json:"scope,omitempty"`
	JTI    string   `json:"jti"`
	RID    string   `json:"rid"`
	RTH    string   `json:"rth"`
	Iat    int64    `json:"iat"`
	Exp    int64    `json:"exp"`
	Ext    string   `json:"ext,omitempty"`
	MCP    *MCP     `json:"mcp,omitempty"`
	Apr    string   `json:"apr,omitempty"`
	// ReqIDInExtra 只用于候选 B 的对照：为真时 agent 把请求 ID 放进附加信息。
	ReqIDInExtra bool `json:"-"`
}

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

var b64 = base64.RawURLEncoding

// Sign 用 ES256 签名。
func Sign(key *ecdsa.PrivateKey, kid string, c *Claims) (string, error) {
	h, _ := json.Marshal(header{Alg: "ES256", Typ: Type, Kid: kid})
	p, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	signing := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + b64.EncodeToString(sig), nil
}

// Verifier 按 RFC 0001 §6.6 的 agent 侧检查核对断言（第 1–4、6 项；第 5 项 rth 由调用方比较）。
type Verifier struct {
	Keys      map[string]*ecdsa.PublicKey
	Audience  string
	Now       func() time.Time
	Skew      time.Duration
	MaxGroups int
}

var knownChan = map[string]bool{"console": true, "mcp": true}
var knownCred = map[string]bool{"session": true, "oidc": true, "pat": true, "serviceaccount": true, "delegated": true, "extension": true}
var knownScope = map[string]bool{"": true, "read": true, "write": true, "admin": true}

// Verify 解析并核对断言。
func (v *Verifier) Verify(tok string) (*Claims, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, errors.New("断言格式错误")
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var h header
	if err := json.Unmarshal(hb, &h); err != nil {
		return nil, err
	}
	if h.Typ != Type || h.Alg != "ES256" {
		return nil, fmt.Errorf("typ 或 alg 不符：%s/%s", h.Typ, h.Alg)
	}
	key, ok := v.Keys[h.Kid]
	if !ok {
		return nil, fmt.Errorf("不认识的 kid %q", h.Kid)
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, errors.New("签名格式错误")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, errors.New("签名不符")
	}
	pb, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var c Claims
	if err := json.Unmarshal(pb, &c); err != nil {
		return nil, err
	}
	if c.Ver != 1 {
		return nil, fmt.Errorf("不认识的 ver %d", c.Ver)
	}
	if c.Aud != v.Audience {
		return nil, fmt.Errorf("aud %q 不等于本集群 %q", c.Aud, v.Audience)
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	t := now().Unix()
	skew := int64(v.Skew / time.Second)
	if c.Exp-c.Iat > 60 {
		return nil, errors.New("有效期超过 60 秒")
	}
	if t+skew < c.Iat || t-skew > c.Exp {
		return nil, errors.New("不在有效期内")
	}
	if !knownChan[c.Chan] || !knownCred[c.Cred] || !knownScope[c.Scope] {
		return nil, fmt.Errorf("不认识的 chan/cred/scope：%s/%s/%s", c.Chan, c.Cred, c.Scope)
	}
	if !validName(c.Sub) {
		return nil, fmt.Errorf("sub %q 不带平台前缀", c.Sub)
	}
	for _, g := range c.Groups {
		if !validName(g) {
			return nil, fmt.Errorf("组 %q 不带平台前缀", g)
		}
	}
	if v.MaxGroups > 0 && len(c.Groups) > v.MaxGroups {
		return nil, fmt.Errorf("组数 %d 超过上限 %d", len(c.Groups), v.MaxGroups)
	}
	if c.JTI == "" {
		return nil, errors.New("缺 jti")
	}
	return &c, nil
}

func validName(s string) bool {
	return strings.HasPrefix(s, "matr:") && !strings.HasPrefix(s, "system:")
}

// Binding 计算请求绑定 rth（RFC 0001 §6.6）：方法、Content-Type、请求目标、请求体摘要，以换行连接后取 SHA-256。
func Binding(method, contentType, target string, body []byte) string {
	bs := sha256.Sum256(body)
	s := strings.Join([]string{method, contentType, target, hex.EncodeToString(bs[:])}, "\n")
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// PublicKeyOf 返回公钥，便于测试。
func PublicKeyOf(k crypto.Signer) *ecdsa.PublicKey { return k.Public().(*ecdsa.PublicKey) }
