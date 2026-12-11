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
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/assertion/assertiontest"
)

// 公钥集的线格式是决定 K-2 定的那一种；agent 从它得到的公钥集能验网关签的断言。
func TestJWKSRoundTrip(t *testing.T) {
	f := setup(t)
	other, otherKID := newKey(t)
	set, err := NewJWKS(1_800_000_000_123, map[string]crypto.PublicKey{f.kid: f.key.Public(), otherKID: other.Public()})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	shape := regexp.MustCompile(`^\{"version":1800000000123,"keys":\[` +
		`\{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid":"assertion-[0-9a-f]{12}","x":"[A-Za-z0-9_-]{43}","y":"[A-Za-z0-9_-]{43}"\},` +
		`\{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid":"assertion-[0-9a-f]{12}","x":"[A-Za-z0-9_-]{43}","y":"[A-Za-z0-9_-]{43}"\}\]\}$`)
	if !shape.Match(b) {
		t.Fatalf("公钥集的线格式不对：%s", b)
	}
	if set.Keys[0].Kid > set.Keys[1].Kid {
		t.Fatalf("公钥应按 kid 排序：%s", b)
	}

	// agent 一侧：解析、转成公钥集、验签。
	var got JWKS
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	keys, err := got.KeySet()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || !keys[f.kid].Equal(&f.key.PublicKey) || !keys[otherKID].Equal(&other.PublicKey) {
		t.Fatalf("解出的公钥不对：%v", keys)
	}
	v := &Verifier{Keys: keys, Issuer: testIssuer, Now: f.ver.Now}
	bind := assertiontest.Vectors[0].Binding()
	s, err := f.iss.Issue(context.Background(), claimsFor(bind, "r.jwks"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(context.Background(), s.Token, "c-1", bind); err != nil {
		t.Fatalf("用公钥集验签失败：%v", err)
	}
}

// 坐标是定长 32 字节：x 或 y 以零字节开头时也不能省掉（RFC 7518 §6.2.1.2）。
func TestJWKFixedLengthCoordinates(t *testing.T) {
	for range 64 {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		j, err := NewJWK("assertion-x", key.Public())
		if err != nil {
			t.Fatal(err)
		}
		if len(j.X) != 43 || len(j.Y) != 43 {
			t.Fatalf("坐标长度 %d/%d，应都是 43 个字符", len(j.X), len(j.Y))
		}
		pub, err := j.PublicKey()
		if err != nil || !pub.Equal(key.Public()) {
			t.Fatalf("往返之后公钥不同：%v", err)
		}
	}
}

func TestJWKSRejectsForeignKeys(t *testing.T) {
	f := setup(t)
	good, err := NewJWK(f.kid, f.key.Public())
	if err != nil {
		t.Fatal(err)
	}
	other, otherKID := newKey(t)
	oidcKID, err := KeyID("oidc", f.key.Public())
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func(*JWK)) JWK { j := good; fn(&j); return j }
	for name, keys := range map[string][]JWK{
		"别的用途（oidc）的公钥":   {mutate(func(j *JWK) { j.Kid = oidcKID })},
		"kid 与公钥对不上":       {mutate(func(j *JWK) { j.Kid = otherKID })},
		"kty 不是 EC":        {mutate(func(j *JWK) { j.Kty = "OKP" })},
		"crv 不是 P-256":     {mutate(func(j *JWK) { j.Crv = "Ed25519" })},
		"alg 不是 ES256":     {mutate(func(j *JWK) { j.Alg = "EdDSA" })},
		"use 不是 sig":       {mutate(func(j *JWK) { j.Use = "enc" })},
		"x 少一个字节":          {mutate(func(j *JWK) { j.X = j.X[:42] })},
		"y 不是 base64url":   {mutate(func(j *JWK) { j.Y = strings.Repeat("+", 43) })},
		"点不在曲线上":           {mutate(func(j *JWK) { j.X, j.Y = j.Y, j.X })},
		"同一把公钥出现两次":        {good, good},
		"一把好的、一把别的用途的": {good, func() JWK { j, _ := NewJWK("oidc-x", other.Public()); return j }()},
	} {
		if _, err := (JWKS{Version: 1, Keys: keys}).KeySet(); err == nil {
			t.Errorf("%s：应拒绝整份公钥集", name)
		}
	}
	if _, err := NewJWK("", f.key.Public()); err == nil {
		t.Error("没有 kid 时不应生成 JWK")
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewJWK("assertion-x", p384.Public()); err == nil {
		t.Error("P-384 公钥不应生成 ES256 的 JWK")
	}
	if _, err := NewStaticKeys(map[string]crypto.PublicKey{"assertion-x": p384.Public()}); err == nil {
		t.Error("P-384 公钥不应进验签公钥集")
	}
}
