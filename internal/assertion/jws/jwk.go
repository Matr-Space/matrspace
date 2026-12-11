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

package jws

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// KeyUse 是断言签名密钥的用途（RFC 0001 §7.1），也是它的密钥标识的前缀：assertion-<…>（决定 K-2）。
const KeyUse = "assertion"

// KeyID 返回一把 P-256 公钥的密钥标识：<用途>-<SPKI 的 SHA-256 的前 12 个十六进制字符>，例如
// assertion-3f1c0a9b7d2e（决定 K-2；oidc 用途同一写法，MCP 规格 §7）。标识由公钥推出，换钥即换标识。
func KeyID(use string, pub crypto.PublicKey) (string, error) {
	k, err := p256(pub)
	if err != nil {
		return "", err
	}
	spki, err := x509.MarshalPKIXPublicKey(k)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(spki)
	return use + "-" + hex.EncodeToString(sum[:6]), nil
}

// JWK 是一把 P-256 签名公钥的 JWK（RFC 7517；RFC 7518 §6.2）。agent 的公钥集（/agent/v1/jwks）与授权
// 服务器的 /oauth/jwks 是同一种形状：{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid","x","y"}。
type JWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

const (
	jwkKty = "EC"
	jwkCrv = "P-256"
	jwkUse = "sig"
	// coordSize 是 P-256 坐标的字节数（RFC 7518 §6.2.1.2：定长，不去掉前导零）。
	coordSize = 32
)

// NewJWK 返回公钥 pub 的 JWK。
func NewJWK(kid string, pub crypto.PublicKey) (JWK, error) {
	k, err := p256(pub)
	if err != nil {
		return JWK{}, err
	}
	if kid == "" {
		return JWK{}, errors.New("jws: empty key id")
	}
	point, err := k.Bytes() // 0x04 ‖ X ‖ Y
	if err != nil {
		return JWK{}, err
	}
	return JWK{
		Kty: jwkKty, Crv: jwkCrv, Alg: Algorithm, Use: jwkUse, Kid: kid,
		X: b64.EncodeToString(point[1 : 1+coordSize]),
		Y: b64.EncodeToString(point[1+coordSize:]),
	}, nil
}

// PublicKey 解出 JWK 的公钥。只接受 ES256 签名用的 P-256 公钥：kty、crv、alg、use 都必须是本格式的
// 取值，坐标定长，点在曲线上。
func (k JWK) PublicKey() (*ecdsa.PublicKey, error) {
	if k.Kty != jwkKty || k.Crv != jwkCrv || k.Alg != Algorithm || k.Use != jwkUse || k.Kid == "" {
		return nil, fmt.Errorf("jws: jwk %q is not an ES256 signing key", k.Kid)
	}
	x, errX := b64.DecodeString(k.X)
	y, errY := b64.DecodeString(k.Y)
	if errX != nil || errY != nil || len(x) != coordSize || len(y) != coordSize {
		return nil, fmt.Errorf("jws: jwk %q has malformed coordinates", k.Kid)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), slices.Concat([]byte{4}, x, y))
	if err != nil {
		return nil, fmt.Errorf("jws: jwk %q: %w", k.Kid, err)
	}
	return pub, nil
}

// JWKS 是 agent 的断言公钥集，即 /agent/v1/jwks 的响应（决定 K-2）：
// {"version":<Unix 毫秒>,"keys":[JWK…]}。version 变了，agent 重取（RFC 0002 §6.1）。
type JWKS struct {
	Version int64 `json:"version"`
	Keys    []JWK `json:"keys"`
}

// NewJWKS 按 kid 排序生成公钥集。
func NewJWKS(version int64, keys map[string]crypto.PublicKey) (JWKS, error) {
	out := JWKS{Version: version, Keys: []JWK{}}
	for _, kid := range slices.Sorted(maps.Keys(keys)) {
		j, err := NewJWK(kid, keys[kid])
		if err != nil {
			return JWKS{}, err
		}
		out.Keys = append(out.Keys, j)
	}
	return out, nil
}

// KeySet 把公钥集转成验签用的 StaticKeys。每把公钥的标识都必须带 assertion 前缀、且恰由公钥本身
// 推出（KeyID）：别的用途的公钥（例如 oidc）混进来就整份拒绝，而不是悄悄多认一把（RFC 0001 §6.1
// “密钥按用途分开”）。
func (s JWKS) KeySet() (StaticKeys, error) {
	out := make(StaticKeys, len(s.Keys))
	for _, j := range s.Keys {
		if !strings.HasPrefix(j.Kid, KeyUse+"-") {
			return nil, fmt.Errorf("jws: jwk %q is not an assertion key", j.Kid)
		}
		pub, err := j.PublicKey()
		if err != nil {
			return nil, err
		}
		want, err := KeyID(KeyUse, pub)
		if err != nil {
			return nil, err
		}
		if j.Kid != want {
			return nil, fmt.Errorf("jws: jwk %q does not match its key (want %q)", j.Kid, want)
		}
		if _, dup := out[j.Kid]; dup {
			return nil, fmt.Errorf("jws: duplicate jwk %q", j.Kid)
		}
		out[j.Kid] = pub
	}
	return out, nil
}
