// Package creds 是不经授权服务器库、由网关自己签发与验证的凭据：浏览器会话 cookie、集群断言、直连令牌、
// 扩展身份凭据，以及按 RFC 0001 §6.1 验证方矩阵核对 JWT 的公共函数。两个原型共用，与选哪个库无关。
package creds

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/spec"
)

// 令牌类型（JWT 头的 typ，RFC 0001 §6.1）。
const (
	TypAccess    = "at+jwt"
	TypAssertion = "matr-assertion+jwt"
	TypDirect    = "matr-direct+jwt"
	TypExt       = "matr-ext+jwt"
)

// OpaqueSigner 把 keys.Key 适配成 go-jose 的 OpaqueSigner：签名经 crypto.Signer，私钥不出密钥管理器。
type OpaqueSigner struct{ K *keys.Key }

// Public 实现 jose.OpaqueSigner。
func (o OpaqueSigner) Public() *jose.JSONWebKey {
	return &jose.JSONWebKey{Key: o.K.Public, KeyID: o.K.ID, Algorithm: string(jose.ES256), Use: "sig"}
}

// Algs 实现 jose.OpaqueSigner。
func (o OpaqueSigner) Algs() []jose.SignatureAlgorithm { return []jose.SignatureAlgorithm{jose.ES256} }

// SignPayload 实现 jose.OpaqueSigner。
func (o OpaqueSigner) SignPayload(payload []byte, alg jose.SignatureAlgorithm) ([]byte, error) {
	if alg != jose.ES256 {
		return nil, fmt.Errorf("unsupported alg %s", alg)
	}
	sum := sha256.Sum256(payload)
	der, err := o.K.Signer.Sign(rand.Reader, sum[:], crypto.SHA256)
	if err != nil {
		return nil, err
	}
	return DERToRaw(der, 32)
}

// DERToRaw 把 ASN.1 DER 的 ECDSA 签名转成 JWS 要求的 R||S 定长格式。
func DERToRaw(der []byte, size int) ([]byte, error) {
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return nil, err
	}
	out := make([]byte, 2*size)
	sig.R.FillBytes(out[:size])
	sig.S.FillBytes(out[size:])
	return out, nil
}

// Sign 用环里在用的密钥签一枚 JWT。
func Sign(ring *keys.Ring, typ string, claims map[string]any) (string, error) {
	k := ring.Active()
	if k == nil {
		return "", errors.New("no active key")
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: OpaqueSigner{K: k}},
		(&jose.SignerOptions{}).WithType(jose.ContentType(typ)).WithHeader("kid", k.ID))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	jws, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	return jws.CompactSerialize()
}

// Verified 是验过签的 JWT。
type Verified struct {
	Typ    string
	KeyID  string
	Claims map[string]any
}

// Str 取字符串声明。
func (v *Verified) Str(k string) string { s, _ := v.Claims[k].(string); return s }

// Aud 取受众（字符串或数组）。
func (v *Verified) Aud() []string {
	switch a := v.Claims["aud"].(type) {
	case string:
		return []string{a}
	case []any:
		out := []string{}
		for _, x := range a {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Expect 是一个验证方只接受的那一种令牌（RFC 0001 §6.1 验证方矩阵）。空字段不核对。
type Expect struct {
	Typ string
	Iss string
	Aud string
	// Access 为真时，在 typ、iss、aud 之后核对 §6.1 线格式里访问令牌的必带声明（AccessClaims）。
	Access bool
}

// AccessClaims 按 RFC 0001 §6.1 线格式核对访问令牌（OIDC、MCP、平台服务账号、助手委托令牌）的必带声明：
// sub、uid、client_id、scope、cred、gid、iat、exp、jti；cred 为 oidc 时另带 auth_time；cred 为 delegated 时另带 act 与 sid。
// cred 出现不认识的取值即拒绝。返回 nil 表示齐全。
func AccessClaims(c map[string]any) error {
	missing := []string{}
	for _, k := range []string{"sub", "uid", "client_id", "scope", "cred", "gid", "iat", "exp", "jti"} {
		if _, ok := c[k]; !ok {
			missing = append(missing, k)
		}
	}
	cred, _ := c["cred"].(string)
	switch cred {
	case "oidc":
		if _, ok := c["auth_time"]; !ok {
			missing = append(missing, "auth_time")
		}
	case "delegated":
		for _, k := range []string{"act", "sid"} {
			if _, ok := c[k]; !ok {
				missing = append(missing, k)
			}
		}
	case "serviceaccount", "":
	default:
		return fmt.Errorf("unknown cred %q", cred)
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing claims %v", missing)
	}
	return nil
}

// Parse 只解析、不验签，用于记录库实际写出的头与声明。
func Parse(token string) (*Verified, error) {
	jws, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256, jose.RS256, jose.PS256, jose.EdDSA})
	if err != nil {
		return nil, err
	}
	h := jws.Signatures[0].Protected
	typ, _ := h.ExtraHeaders[jose.HeaderType].(string)
	claims := map[string]any{}
	if err := json.Unmarshal(jws.UnsafePayloadWithoutVerification(), &claims); err != nil {
		return nil, err
	}
	return &Verified{Typ: typ, KeyID: h.KeyID, Claims: claims}, nil
}

// Verify 按 RFC 0001 §6.1 的顺序验证：先 typ，再按 kid 在给定的公钥集里选钥验签，再 iss、aud，最后 exp。
func Verify(token string, jwks jose.JSONWebKeySet, want Expect) (*Verified, error) {
	jws, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		return nil, err
	}
	if len(jws.Signatures) != 1 {
		return nil, errors.New("want exactly one signature")
	}
	h := jws.Signatures[0].Protected
	typ, _ := h.ExtraHeaders[jose.HeaderType].(string)
	if want.Typ != "" && !strings.EqualFold(typ, want.Typ) {
		return nil, fmt.Errorf("typ %q, want %q", typ, want.Typ)
	}
	ks := jwks.Key(h.KeyID)
	if len(ks) != 1 {
		return nil, fmt.Errorf("kid %q not in key set", h.KeyID)
	}
	payload, err := jws.Verify(ks[0].Key)
	if err != nil {
		return nil, err
	}
	v := &Verified{Typ: typ, KeyID: h.KeyID, Claims: map[string]any{}}
	if err := json.Unmarshal(payload, &v.Claims); err != nil {
		return nil, err
	}
	if want.Iss != "" && v.Str("iss") != want.Iss {
		return nil, fmt.Errorf("iss %q, want %q", v.Str("iss"), want.Iss)
	}
	if want.Aud != "" && !slices.Contains(v.Aud(), want.Aud) {
		return nil, fmt.Errorf("aud %v, want %q", v.Aud(), want.Aud)
	}
	exp, ok := v.Claims["exp"].(float64)
	if !ok {
		return nil, errors.New("no exp")
	}
	if time.Now().After(time.Unix(int64(exp), 0).Add(10 * time.Second)) {
		return nil, errors.New("expired")
	}
	if want.Access {
		if err := AccessClaims(v.Claims); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// ---- 网关自己签发的三种 JWT ----

// MintAssertion 签发集群断言（RFC 0001 §6.6，取与选库相关的声明；rth 用占位值）。
func MintAssertion(ks *keys.Set, u spec.User, clusterID, channel, cred, jti string) (string, error) {
	now := time.Now()
	return Sign(ks.Assertion, TypAssertion, map[string]any{
		"ver": 1, "iss": spec.Issuer, "aud": spec.ClusterAud + clusterID,
		"sub": spec.Subject(u.Name), "uid": u.UID, "groups": spec.ClusterGroups(u, clusterID),
		"chan": channel, "cred": cred, "jti": jti, "rid": strings.SplitN(jti, ".", 2)[0], "rth": "spike",
		"iat": now.Unix(), "exp": now.Add(spec.AssertionLifespan).Unix(),
	})
}

// MintDirect 签发直连令牌（RFC 0001 §6.1 线格式、§6.7）：独立签发方、direct 密钥、按集群裁剪的组。
func MintDirect(ks *keys.Set, u spec.User, clusterID, cred string) (string, time.Time, error) {
	now := time.Now()
	exp := now.Add(spec.DirectLifespan)
	tok, err := Sign(ks.Direct, TypDirect, map[string]any{
		"iss": spec.DirectIssuer, "aud": spec.ClusterAud + clusterID,
		"matr_typ": "direct", "matr_username": spec.Subject(u.Name), "matr_groups": spec.ClusterGroups(u, clusterID),
		"matr_uid": u.UID, "matr_cred": cred,
		"iat": now.Unix(), "nbf": now.Unix(), "exp": exp.Unix(), "jti": RandomHex(16),
	})
	return tok, exp, err
}

// MintExtCredential 签发扩展身份凭据（RFC 0001 §6.1 线格式、RFC 0003 §8.3；独立签发方 <入口>/oauth/ext）。
// 声明与 RFC 0003 §8.3 一致，不带 scope。网关自己的令牌交换（selfx）收它。
func MintExtCredential(ks *keys.Set, extName string, u spec.User, sid string) (string, error) {
	return MintExtCredentialScoped(ks, extName, u, sid, "")
}

// MintExtCredentialScoped 同 MintExtCredential，另带 scope 声明（RFC 0003 §8.3 没有这个声明）。只用于探测库原生的
// 令牌交换：authelia 把自定义 JWT 主体令牌的 scope 当作可申请范围的上限，不带就换不出任何权限范围。scope 为空时不带。
func MintExtCredentialScoped(ks *keys.Set, extName string, u spec.User, sid, scope string) (string, error) {
	now := time.Now()
	c := map[string]any{
		"iss": spec.ExtIssuer, "aud": "matr:ext:" + extName,
		"sub": spec.Subject(u.Name), "uid": u.UID, "groups": u.Groups,
		"chan": "console", "ocred": "session", "sid": sid, "ctx": "sidebar", "route": "chat",
		"jti": RandomHex(16), "iat": now.Unix(), "exp": now.Add(60 * time.Second).Unix(),
		"rep": "replica-0", "ver": 1,
	}
	if scope != "" {
		c["scope"] = scope
	}
	return Sign(ks.Ext, TypExt, c)
}

// MintWorkload 签发助手工作负载令牌的替身（投射 ServiceAccount 令牌，typ 为 JWT）。
func MintWorkload(ks *keys.Set, sa string) (string, error) {
	now := time.Now()
	return Sign(ks.Workload, "JWT", map[string]any{
		"iss": spec.WorkloadIssuer, "aud": spec.Issuer, "sub": sa,
		"client_id": spec.ClientAssistant, // 投射令牌没有这个声明；原型用它让 act 带上客户端标识
		"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "jti": RandomHex(16),
	})
}

// RandomHex 返回 n 字节随机数的十六进制串。
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// ---- 浏览器会话 ----

// Session 是浏览器会话 cookie 的内容（RFC 0001 §6.2：不含组）。
type Session struct {
	SID      string `json:"sid"`
	UID      string `json:"uid"`
	AuthTime int64  `json:"at"`
	AuthBy   string `json:"am"`
	IDP      string `json:"idp"`
	IssuedAt int64  `json:"iat"`
	IdleExp  int64  `json:"ie"`
	AbsExp   int64  `json:"ae"`
	KeyID    string `json:"kid"`
}

// Seal 用 AES-256-GCM 认证加密，附加数据区分用途。
func Seal(key []byte, purpose string, v any) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	pt, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(gcm.Seal(nonce, nonce, pt, []byte(purpose))), nil
}

// Open 解密 Seal 的结果。
func Open(key []byte, purpose, s string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	if len(raw) < gcm.NonceSize() {
		return errors.New("short")
	}
	pt, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(purpose))
	if err != nil {
		return err
	}
	return json.Unmarshal(pt, v)
}

// SealSession 签发会话 cookie 的值。
func SealSession(ks *keys.Set, u spec.User) (string, error) {
	now := time.Now()
	return Seal(ks.Session, "matr-session", Session{
		SID: RandomHex(12), UID: u.UID, AuthTime: now.Unix(), AuthBy: "pwd", IDP: "local", IssuedAt: now.Unix(),
		IdleExp: now.Add(2 * time.Hour).Unix(), AbsExp: now.Add(12 * time.Hour).Unix(), KeyID: "session-1",
	})
}

// OpenSession 打开会话 cookie。
func OpenSession(ks *keys.Set, v string) (*Session, error) {
	s := &Session{}
	return s, Open(ks.Session, "matr-session", v, s)
}
