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
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
)

const testIssuer = "https://hub.example"

var testNow = time.Unix(1_800_000_000, 0)

type fixture struct {
	key *ecdsa.PrivateKey
	kid string
	iss *Issuer
	ver *Verifier
}

func newKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := KeyID(KeyUse, key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return key, kid
}

func setup(t *testing.T) *fixture {
	t.Helper()
	key, kid := newKey(t)
	clock := func() time.Time { return testNow }
	return &fixture{
		key: key, kid: kid,
		iss: &Issuer{Key: SingleKey{ID: kid, Signer: key}, Now: clock},
		ver: &Verifier{Keys: StaticKeys{kid: &key.PublicKey}, Issuer: testIssuer, Now: clock},
	}
}

func claimsFor(binding assertion.RequestBinding, id string) assertion.Claims {
	return assertion.Claims{
		Issuer:      testIssuer,
		Audience:    assertion.Audience("c-1"),
		Subject:     "matr:user:alice",
		UID:         "u-1",
		Groups:      []string{"matr:authenticated", "matr:global:platform-admin"},
		Channel:     assertion.ChannelConsole,
		Credential:  assertion.CredentialSession,
		ID:          id,
		RequestID:   "r",
		RequestHash: binding.Hash(),
	}
}

// signRaw 用 f 的私钥给任意头与声明签名，构造签发方本身不会签出的断言。
func (f *fixture) signRaw(t *testing.T, headerJSON, payloadJSON string) string {
	t.Helper()
	input := b64.EncodeToString([]byte(headerJSON)) + "." + b64.EncodeToString([]byte(payloadJSON))
	sig, err := sign(f.key, input)
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64.EncodeToString(sig)
}

func (f *fixture) header() string {
	return `{"alg":"ES256","kid":"` + f.kid + `","typ":"matr-assertion+jwt"}`
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustDecode(t *testing.T, s string) string {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 签出来的头逐字节就是决定 K-2 定的那一行；kid 由 SPKI 推出；签名是定长 64 字节。
func TestIssuedHeaderAndSignatureShape(t *testing.T) {
	f := setup(t)
	b := assertiontest.Vectors[0].Binding()
	s, err := f.iss.Issue(context.Background(), claimsFor(b, "r.1"))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(s.Token, ".")
	if got, want := mustDecode(t, parts[0]), f.header(); got != want {
		t.Fatalf("JOSE 头 = %s，期望 %s", got, want)
	}
	if !regexp.MustCompile(`^assertion-[0-9a-f]{12}$`).MatchString(f.kid) {
		t.Fatalf("kid 格式不对：%s", f.kid)
	}
	spki, err := x509.MarshalPKIXPublicKey(&f.key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(spki)
	if want := "assertion-" + hex.EncodeToString(sum[:6]); f.kid != want {
		t.Fatalf("kid = %s，期望 %s", f.kid, want)
	}
	if sig, _ := b64.DecodeString(parts[2]); len(sig) != 64 {
		t.Fatalf("签名应是 64 字节的 r‖s，得到 %d 字节", len(sig))
	}
	if !strings.Contains(mustDecode(t, parts[1]), `"ver":1`) {
		t.Fatalf("签发方应写 ver=1：%s", mustDecode(t, parts[1]))
	}
	if s.ExpiresAt != testNow.Add(assertion.Lifetime) || s.ID != "r.1" {
		t.Fatalf("Signed = %+v", s)
	}
}

func TestRoundTripAndChecks(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	b := assertiontest.Vectors[0].Binding()

	s, err := f.iss.Issue(ctx, claimsFor(b, "r.1"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.ver.Verify(ctx, s.Token, "c-1", b)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.Subject != "matr:user:alice" || got.Version != assertion.Version || got.ID != "r.1" {
		t.Fatalf("unexpected claims %+v", got)
	}
	// 重放：同一枚断言第二次被拒。
	if _, err := f.ver.Verify(ctx, s.Token, "c-1", b); !errors.Is(err, ErrReplay) {
		t.Fatalf("replay: got %v", err)
	}
	// 另签一枚、jti 相同：同样按重放拒绝。
	s2, err := f.iss.Issue(ctx, claimsFor(b, "r.1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ver.Verify(ctx, s2.Token, "c-1", b); !errors.Is(err, ErrReplay) {
		t.Fatalf("same jti, new token: got %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*assertion.Claims)
		aud     assertion.ClusterID
		binding assertion.RequestBinding
		want    error
	}{
		{name: "audience", aud: "c-2", binding: b, want: ErrAudience},
		{name: "issuer", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.Issuer = "https://evil.example" }, want: ErrIssuer},
		{name: "binding", aud: "c-1", binding: assertion.RequestBinding{Method: "DELETE", Target: "/x"}, want: ErrBinding},
		{name: "system group", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.Groups = append(c.Groups, "system:masters") }, want: ErrClaimValues},
		{name: "extension credential", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.Credential = assertion.CredentialExtension }, want: ErrClaimValues},
		{name: "lifetime", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.ExpiresAt = c.IssuedAt + 3600 }, want: ErrLifetime},
		{name: "exp before iat", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.ExpiresAt = c.IssuedAt - 1 }, want: ErrLifetime},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claimsFor(b, "r.case."+string(rune('a'+i)))
			c.IssuedAt = testNow.Unix()
			if tc.mutate != nil {
				tc.mutate(&c)
			}
			s, err := f.iss.Issue(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.ver.Verify(ctx, s.Token, tc.aud, tc.binding); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// 有效期：按签发时间与到期时间，各容忍 10 秒偏差（RFC 0001 §6.6 第 4 项）。
func TestValidityWindow(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	b := assertiontest.Vectors[0].Binding()
	for i, tc := range []struct {
		name string
		now  time.Time
		want error
	}{
		{name: "签发时刻", now: testNow},
		{name: "提前到达，偏差之内", now: testNow.Add(-assertion.ClockSkew)},
		{name: "提前到达，超过偏差", now: testNow.Add(-assertion.ClockSkew - time.Second), want: ErrExpired},
		{name: "到期之后，偏差之内", now: testNow.Add(assertion.Lifetime + assertion.ClockSkew)},
		{name: "已过期", now: testNow.Add(assertion.Lifetime + assertion.ClockSkew + time.Second), want: ErrExpired},
		{name: "一小时之后", now: testNow.Add(time.Hour), want: ErrExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := f.iss.Issue(ctx, claimsFor(b, "r.time."+string(rune('a'+i))))
			if err != nil {
				t.Fatal(err)
			}
			v := &Verifier{Keys: f.ver.Keys, Issuer: testIssuer, Now: func() time.Time { return tc.now }}
			if _, err := v.Verify(ctx, s.Token, "c-1", b); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// 算法混淆：只认 ES256。none、EdDSA（旧格式，决定 R-4）、HS256（拿公钥当 HMAC 密钥）、别的 EC 算法、
// 大小写不同的写法，都在验签之前按头不合格拒绝；typ 不对、头里多出参数、kid 不认识也拒绝。
func TestRejectsAlgorithmConfusionAndBadHeaders(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	b := assertiontest.Vectors[0].Binding()
	payload := b64.EncodeToString([]byte(mustJSON(t, func() assertion.Claims {
		c := claimsFor(b, "r.alg")
		c.Version, c.IssuedAt, c.ExpiresAt = assertion.Version, testNow.Unix(), testNow.Add(assertion.Lifetime).Unix()
		return c
	}())))
	hdr := func(alg, typ string) string {
		return b64.EncodeToString([]byte(`{"alg":"` + alg + `","kid":"` + f.kid + `","typ":"` + typ + `"}`))
	}

	// EdDSA：用一把 Ed25519 私钥按 alpha.1 的格式签。
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edInput := hdr("EdDSA", Type) + "." + payload
	edToken := edInput + "." + b64.EncodeToString(ed25519.Sign(edKey, []byte(edInput)))

	// HS256：以公钥（SPKI DER）为 HMAC 密钥，经典的“非对称当对称”混淆。
	spki, err := x509.MarshalPKIXPublicKey(&f.key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	hsInput := hdr("HS256", Type) + "." + payload
	mac := hmac.New(sha256.New, spki)
	mac.Write([]byte(hsInput))
	hsToken := hsInput + "." + b64.EncodeToString(mac.Sum(nil))

	// 用正确的私钥签、但 alg 写成别的：签名本身有效，头仍不合格。
	signedWith := func(alg, typ string) string {
		input := hdr(alg, typ) + "." + payload
		sig, err := sign(f.key, input)
		if err != nil {
			t.Fatal(err)
		}
		return input + "." + b64.EncodeToString(sig)
	}

	for name, tc := range map[string]struct {
		token string
		want  error
	}{
		"alg none 空签名": {token: hdr("none", Type) + "." + payload + ".", want: ErrHeader},
		"alg none 带签名": {token: signedWith("none", Type), want: ErrHeader},
		"alg EdDSA":    {token: edToken, want: ErrHeader},
		"alg HS256":    {token: hsToken, want: ErrHeader},
		"alg ES384":    {token: signedWith("ES384", Type), want: ErrHeader},
		"alg 小写 es256": {token: signedWith("es256", Type), want: ErrHeader},
		"typ JWT":      {token: signedWith(Algorithm, "JWT"), want: ErrHeader},
		"typ at+jwt":   {token: signedWith(Algorithm, "at+jwt"), want: ErrHeader},
		"typ 缺失":       {token: f.signRaw(t, `{"alg":"ES256","kid":"`+f.kid+`"}`, mustDecode(t, payload)), want: ErrHeader},
		"kid 缺失":       {token: f.signRaw(t, `{"alg":"ES256","typ":"matr-assertion+jwt"}`, mustDecode(t, payload)), want: ErrHeader},
		"头里带 jku":      {token: f.signRaw(t, `{"alg":"ES256","jku":"https://evil.example/jwks","kid":"`+f.kid+`","typ":"matr-assertion+jwt"}`, mustDecode(t, payload)), want: ErrHeader},
		"头里带 crit":     {token: f.signRaw(t, `{"alg":"ES256","crit":["x"],"kid":"`+f.kid+`","typ":"matr-assertion+jwt","x":1}`, mustDecode(t, payload)), want: ErrHeader},
		"头里 alg 出现两次":  {token: f.signRaw(t, `{"alg":"none","alg":"ES256","kid":"`+f.kid+`","typ":"matr-assertion+jwt"}`, mustDecode(t, payload)), want: ErrHeader},
		"kid 对应的公钥不是 P-256": {token: func() string {
			p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			f.ver.Keys.(StaticKeys)["assertion-p384"] = &p384.PublicKey
			return f.signRaw(t, `{"alg":"ES256","kid":"assertion-p384","typ":"matr-assertion+jwt"}`, mustDecode(t, payload))
		}(), want: ErrUnknownKey},
		"kid 不认识":          {token: f.signRaw(t, `{"alg":"ES256","kid":"assertion-000000000000","typ":"matr-assertion+jwt"}`, mustDecode(t, payload)), want: ErrUnknownKey},
		"两段":               {token: hdr(Algorithm, Type) + "." + payload, want: ErrMalformed},
		"四段":               {token: signedWith(Algorithm, Type) + ".x", want: ErrMalformed},
		"头不是 base64url":    {token: "!!." + payload + ".AA", want: ErrMalformed},
		"签名长度不对":           {token: hdr(Algorithm, Type) + "." + payload + "." + b64.EncodeToString(make([]byte, 72)), want: ErrSignature},
		"签名全零":             {token: hdr(Algorithm, Type) + "." + payload + "." + b64.EncodeToString(make([]byte, 64)), want: ErrSignature},
		"空串":               {token: "", want: ErrMalformed},
		"ES256 正确、签名用另一把钥": {token: setup(t).signRaw(t, f.header(), mustDecode(t, payload)), want: ErrSignature},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.ver.Verify(ctx, tc.token, "c-1", b); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}

	// 改声明：签名不再对得上。
	s, err := f.iss.Issue(ctx, claimsFor(b, "r.2"))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(s.Token, ".")
	forged := b64.EncodeToString([]byte(strings.Replace(mustDecode(t, parts[1]), "alice", "admin", 1)))
	if _, err := f.ver.Verify(ctx, parts[0]+"."+forged+"."+parts[2], "c-1", b); !errors.Is(err, ErrSignature) {
		t.Fatalf("forged: %v", err)
	}
}

// 不认识的声明忽略；认识的声明类型必须对、名字区分大小写、不许重复，必带声明不能缺、不能是 null
// （RFC 0001 §6.6 第 2 项与声明表；决定 K-5）。
func TestClaimDecodingPolicy(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	b := assertiontest.Vectors[0].Binding()
	base := func(id string) map[string]any {
		c := claimsFor(b, id)
		c.Version, c.IssuedAt, c.ExpiresAt = assertion.Version, testNow.Unix(), testNow.Add(assertion.Lifetime).Unix()
		var m map[string]any
		if err := json.Unmarshal([]byte(mustJSON(t, c)), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	t.Run("不认识的声明忽略", func(t *testing.T) {
		m := base("r.unknown")
		m["future"] = map[string]any{"nested": []int{1, 2}}
		m["nbf"] = "not even a number"
		got, err := f.ver.Verify(ctx, f.signRaw(t, f.header(), mustJSON(t, m)), "c-1", b)
		if err != nil || got.Subject != "matr:user:alice" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	for i, tc := range []struct {
		name    string
		payload func() string
		want    error
	}{
		{name: "ver 是字符串", want: ErrMalformed, payload: func() string { m := base("x"); m["ver"] = "1"; return mustJSON(t, m) }},
		{name: "groups 是字符串", want: ErrMalformed, payload: func() string { m := base("x"); m["groups"] = "matr:x"; return mustJSON(t, m) }},
		{name: "cmax 是字符串", want: ErrMalformed, payload: func() string { m := base("x"); m["cmax"] = "60"; return mustJSON(t, m) }},
		{name: "cmax 是小数", want: ErrMalformed, payload: func() string { m := base("x"); m["cmax"] = 1.5; return mustJSON(t, m) }},
		{name: "mcp 是字符串", want: ErrMalformed, payload: func() string { m := base("x"); m["mcp"] = "client"; return mustJSON(t, m) }},
		{name: "sub 出现两次", want: ErrMalformed, payload: func() string {
			return strings.Replace(mustJSON(t, base("x")), `"sub":"matr:user:alice"`, `"sub":"matr:user:alice","sub":"matr:user:bob"`, 1)
		}},
		{name: "大写的 SUB 不算 sub", want: ErrMalformed, payload: func() string {
			m := base("x")
			delete(m, "sub")
			m["SUB"] = "matr:user:alice"
			return mustJSON(t, m)
		}},
		{name: "缺 ver", want: ErrVersion, payload: func() string { m := base("x"); delete(m, "ver"); return mustJSON(t, m) }},
		{name: "ver 2", want: ErrVersion, payload: func() string { m := base("x"); m["ver"] = 2; return mustJSON(t, m) }},
		{name: "ver 为 null", want: ErrVersion, payload: func() string { m := base("x"); m["ver"] = nil; return mustJSON(t, m) }},
		{name: "iss 不对", want: ErrIssuer, payload: func() string { m := base("x"); m["iss"] = "https://other.example"; return mustJSON(t, m) }},
		// 必带声明（RFC 0001 §6.6）缺了或为 null 都是格式错误：json/v2 把它们解成零值，不在这里拦下的话
		// groups 的 null 会当成没有组收下。
		{name: "缺 iss", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "iss"); return mustJSON(t, m) }},
		{name: "iss 为 null", want: ErrMalformed, payload: func() string { m := base("x"); m["iss"] = nil; return mustJSON(t, m) }},
		{name: "缺 aud", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "aud"); return mustJSON(t, m) }},
		{name: "缺 sub", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "sub"); return mustJSON(t, m) }},
		{name: "缺 uid", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "uid"); return mustJSON(t, m) }},
		{name: "缺 groups", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "groups"); return mustJSON(t, m) }},
		{name: "groups 为 null", want: ErrMalformed, payload: func() string { m := base("x"); m["groups"] = nil; return mustJSON(t, m) }},
		{name: "缺 chan", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "chan"); return mustJSON(t, m) }},
		{name: "cred 为 null", want: ErrMalformed, payload: func() string { m := base("x"); m["cred"] = nil; return mustJSON(t, m) }},
		{name: "缺 jti", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "jti"); return mustJSON(t, m) }},
		{name: "缺 rid", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "rid"); return mustJSON(t, m) }},
		{name: "缺 rth", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "rth"); return mustJSON(t, m) }},
		{name: "缺 iat", want: ErrMalformed, payload: func() string { m := base("x"); delete(m, "iat"); return mustJSON(t, m) }},
		{name: "exp 为 null", want: ErrMalformed, payload: func() string { m := base("x"); m["exp"] = nil; return mustJSON(t, m) }},
		{name: "不是 JSON 对象", want: ErrMalformed, payload: func() string { return `["ver",1]` }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := strings.Replace(tc.payload(), `"jti":"x"`, `"jti":"r.decode.`+string(rune('a'+i))+`"`, 1)
			if _, err := f.ver.Verify(ctx, f.signRaw(t, f.header(), p), "c-1", b); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v（声明 %s）", err, tc.want, p)
			}
		})
	}
}

// 认识的声明取值严格检查（MCP 规格 13.5 的清单与 RFC 0001 §6.6 声明表）。
func TestCheckClaimValues(t *testing.T) {
	mcp := &assertion.MCPClaims{Client: "claude-code", Tool: "matr.pods_list"}
	ok := func(c *assertion.Claims) {}
	cases := []struct {
		name   string
		mutate func(*assertion.Claims)
		valid  bool
	}{
		{name: "console 会话", mutate: ok, valid: true},
		{name: "console oidc", mutate: func(c *assertion.Claims) { c.Credential = assertion.CredentialOIDC }, valid: true},
		{name: "console PAT read", mutate: func(c *assertion.Claims) { c.Credential, c.Scope = assertion.CredentialPAT, "read" }, valid: true},
		{name: "console PAT admin", mutate: func(c *assertion.Claims) { c.Credential, c.Scope = assertion.CredentialPAT, "admin" }, valid: true},
		{name: "console 服务账号 write", mutate: func(c *assertion.Claims) { c.Credential, c.Scope = assertion.CredentialServiceAccount, "write" }, valid: true},
		{name: "mcp oidc read", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialOIDC, "read", mcp
		}, valid: true},
		{name: "mcp 委托 write", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialDelegated, "write", mcp
		}, valid: true},
		{name: "长连接 cmax 4 小时", mutate: func(c *assertion.Claims) { c.MaxConnectionAge = 14400 }, valid: true},
		{name: "cmax 恰为 24 小时", mutate: func(c *assertion.Claims) { c.MaxConnectionAge = 86400 }, valid: true},
		{name: "没有组", mutate: func(c *assertion.Claims) { c.Groups = nil }, valid: true},

		{name: "未知通道", mutate: func(c *assertion.Claims) { c.Channel = "ext" }},
		{name: "空通道", mutate: func(c *assertion.Claims) { c.Channel = "" }},
		{name: "未知凭据", mutate: func(c *assertion.Claims) { c.Credential = "password" }},
		{name: "extension 凭据", mutate: func(c *assertion.Claims) { c.Credential = assertion.CredentialExtension }},
		{name: "console 委托", mutate: func(c *assertion.Claims) { c.Credential = assertion.CredentialDelegated }},
		{name: "console 带 mcp", mutate: func(c *assertion.Claims) { c.MCP = mcp }},
		{name: "console 会话带 scope", mutate: func(c *assertion.Claims) { c.Scope = "read" }},
		{name: "console PAT 没有 scope", mutate: func(c *assertion.Claims) { c.Credential = assertion.CredentialPAT }},
		{name: "未知 scope", mutate: func(c *assertion.Claims) { c.Credential, c.Scope = assertion.CredentialPAT, "superuser" }},
		{name: "mcp 会话凭据", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialSession, "read", mcp
		}},
		{name: "mcp PAT", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialPAT, "read", mcp
		}},
		{name: "mcp 没有 mcp 声明", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope = assertion.ChannelMCP, assertion.CredentialOIDC, "read"
		}},
		{name: "mcp 没有工具", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialOIDC, "read", &assertion.MCPClaims{Client: "x"}
		}},
		{name: "mcp 没有客户端", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialOIDC, "read", &assertion.MCPClaims{Tool: "x"}
		}},
		{name: "mcp 没有 scope", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.MCP = assertion.ChannelMCP, assertion.CredentialOIDC, mcp
		}},
		{name: "mcp scope admin", mutate: func(c *assertion.Claims) {
			c.Channel, c.Credential, c.Scope, c.MCP = assertion.ChannelMCP, assertion.CredentialOIDC, "admin", mcp
		}},
		{name: "ocred", mutate: func(c *assertion.Claims) { c.OriginalCredential = assertion.CredentialSession }},
		{name: "ext", mutate: func(c *assertion.Claims) { c.Extension = "assistant" }},
		{name: "cmax 为负", mutate: func(c *assertion.Claims) { c.MaxConnectionAge = -1 }},
		{name: "cmax 超过 24 小时", mutate: func(c *assertion.Claims) { c.MaxConnectionAge = 86401 }},
		{name: "sub 是 system:", mutate: func(c *assertion.Claims) { c.Subject = "system:admin" }},
		{name: "sub 只有前缀", mutate: func(c *assertion.Claims) { c.Subject = "matr:" }},
		{name: "sub 不带前缀", mutate: func(c *assertion.Claims) { c.Subject = "alice" }},
		{name: "组 system:masters", mutate: func(c *assertion.Claims) { c.Groups = []string{"system:masters"} }},
		{name: "组不带前缀", mutate: func(c *assertion.Claims) { c.Groups = []string{"admins"} }},
		{name: "uid 为空", mutate: func(c *assertion.Claims) { c.UID = "" }},
		{name: "rid 为空", mutate: func(c *assertion.Claims) { c.RequestID = "" }},
		{name: "jti 为空", mutate: func(c *assertion.Claims) { c.ID = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claimsFor(assertion.RequestBinding{}, "r.1")
			tc.mutate(&c)
			err := CheckClaimValues(&c)
			if tc.valid && err != nil {
				t.Fatalf("应通过，得到 %v", err)
			}
			if !tc.valid && !errors.Is(err, ErrClaimValues) {
				t.Fatalf("应以 ErrClaimValues 拒绝，得到 %v", err)
			}
		})
	}
}

// 带 cmax 的长连接断言能签能验（长连接规格 W6），rth 用升级请求的黄金向量（体项取空串摘要）。
func TestLongConnectionAssertion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for i, v := range assertiontest.Vectors {
		if v.Body != nil {
			continue
		}
		c := claimsFor(v.Binding(), "r.cmax."+string(rune('a'+i)))
		c.MaxConnectionAge = 14400
		s, err := f.iss.Issue(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.ver.Verify(ctx, s.Token, "c-1", assertion.RequestBinding{Method: v.Method, ContentType: v.ContentType, Target: v.WantTarget})
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		if got.MaxConnectionAge != 14400 || got.RequestHash != v.WantHash {
			t.Fatalf("%s: cmax=%d rth=%s", v.Name, got.MaxConnectionAge, got.RequestHash)
		}
	}
	// 普通请求不带 cmax：声明里不出现这一项。
	s, err := f.iss.Issue(ctx, claimsFor(assertiontest.Vectors[0].Binding(), "r.plain"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mustDecode(t, strings.Split(s.Token, ".")[1]), `"cmax"`) {
		t.Fatal("普通请求的断言不应带 cmax")
	}
}

func TestIssuerRejectsWrongKeys(t *testing.T) {
	ctx := context.Background()
	c := claimsFor(assertiontest.Vectors[0].Binding(), "r.1")
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := setup(t)
	for name, iss := range map[string]*Issuer{
		"没有密钥":    {},
		"P-384":   {Key: SingleKey{ID: "assertion-x", Signer: p384}},
		"Ed25519": {Key: SingleKey{ID: "assertion-x", Signer: edKey}},
		"没有 kid":  {Key: SingleKey{Signer: f.key}},
	} {
		if _, err := iss.Issue(ctx, c); err == nil {
			t.Errorf("%s：应拒绝签发", name)
		}
	}
	c.ID = ""
	if _, err := f.iss.Issue(ctx, c); err == nil {
		t.Error("没有 jti 时应拒绝签发")
	}
}
