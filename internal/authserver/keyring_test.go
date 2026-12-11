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

package authserver

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
	"matrspace.com/matrspace/internal/assertion/jws"
)

func keySecret(t *testing.T, c client.Client, name string) *corev1.Secret {
	t.Helper()
	var s corev1.Secret
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: KeysNamespace, Name: name}, &s); err != nil {
		t.Fatalf("读 %s：%v", name, err)
	}
	return &s
}

// 首次启动生成五把密钥；断言与 oidc 是 P-256 的 PKCS#8 私钥，kid 由 SPKI 推出（决定 K-2；MCP 规格 §7）；
// 再次启动读回同一套，不重新生成。
func TestLoadOrCreateKeyring(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientBuilder().Build()
	k, err := LoadOrCreateKeyring(ctx, c, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]struct {
		use string
		kid *regexp.Regexp
	}{
		assertionKeySecret: {"assertion", regexp.MustCompile(`^assertion-[0-9a-f]{12}$`)},
		oidcKeySecret:      {"oidc", regexp.MustCompile(`^oidc-[0-9a-f]{12}$`)},
	} {
		s := keySecret(t, c, name)
		priv, err := x509.ParsePKCS8PrivateKey(s.Data["key"])
		if err != nil {
			t.Fatalf("%s 的 key 不是 PKCS#8：%v", name, err)
		}
		ec, ok := priv.(*ecdsa.PrivateKey)
		if !ok || ec.Curve != elliptic.P256() {
			t.Fatalf("%s 不是 P-256 私钥：%T", name, priv)
		}
		kid, _ := jws.KeyID(want.use, ec.Public())
		if got := string(s.Data["kid"]); got != kid || !want.kid.MatchString(got) {
			t.Fatalf("%s 的 kid = %q，期望 %q", name, got, kid)
		}
		if s.Labels["matrspace.com/key-use"] != want.use || s.Annotations[keyGeneratedAnnotation] == "" {
			t.Fatalf("%s 的标签或注解不对：%v %v", name, s.Labels, s.Annotations)
		}
	}
	for _, name := range []string{sessionKeySecret, authStateKeySecret, authCodeKeySecret} {
		s := keySecret(t, c, name)
		use := strings.TrimPrefix(name, "matr-key-")
		if len(s.Data["key"]) != 32 || !strings.HasPrefix(string(s.Data["kid"]), use+"-") || s.Labels["matrspace.com/key-use"] != use {
			t.Fatalf("%s 不是 32 字节的对称密钥或标识不对：kid=%q", name, s.Data["kid"])
		}
	}

	again, err := LoadOrCreateKeyring(ctx, c, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := again.KeyIDs(), k.KeyIDs(); len(got) != 5 || !maps.Equal(got, want) {
		t.Fatalf("再次启动应读回同一套密钥：%v，第一次 %v", got, want)
	}
	k1, _, _ := k.Session.Active()
	k2, _, _ := again.Session.Active()
	if !bytes.Equal(k1, k2) {
		t.Fatal("会话密钥不应重新生成")
	}
	if k.Assertion.Version() == 0 || k.Assertion.Version() != again.Assertion.Version() {
		t.Fatalf("公钥集版本应取密钥生成时间且不变：%d / %d", k.Assertion.Version(), again.Assertion.Version())
	}
}

// v0.3.0-alpha.1 的断言密钥是 Ed25519 种子（32 字节）：启动时换成新的 P-256 密钥（决定 K-2），公钥集版本
// 随之变化；对称密钥不动。别的不合格的非对称密钥（别的曲线、kid 对不上）同样替换。
func TestKeyringReplacesNonP256SigningKeys(t *testing.T) {
	ctx := context.Background()
	old := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p384DER, err := x509.MarshalPKCS8PrivateKey(p384)
	if err != nil {
		t.Fatal(err)
	}
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p256DER, err := x509.MarshalPKCS8PrivateKey(p256)
	if err != nil {
		t.Fatal(err)
	}
	sessionKey := bytes.Repeat([]byte{1}, 32)
	secret := func(name, use string, key []byte, kid string) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: KeysNamespace, Name: name, CreationTimestamp: metav1.NewTime(old),
				Labels: map[string]string{keyUseLabel: use}},
			Data: map[string][]byte{"key": key, "kid": []byte(kid)},
		}
	}
	for name, legacy := range map[string]*corev1.Secret{
		"alpha.1 的 Ed25519 种子": secret(assertionKeySecret, "assertion", seed, "assertion-0123456789ab"),
		"P-384 私钥":             secret(assertionKeySecret, "assertion", p384DER, "assertion-0123456789ab"),
		"kid 与公钥对不上":           secret(assertionKeySecret, "assertion", p256DER, "assertion-0123456789ab"),
	} {
		t.Run(name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithObjects(legacy, secret(sessionKeySecret, "session", sessionKey, "session-legacy")).Build()
			k, err := LoadOrCreateKeyring(ctx, c, logr.Discard())
			if err != nil {
				t.Fatal(err)
			}
			s := keySecret(t, c, assertionKeySecret)
			ring, err := parseSigningKey(s, KeyUseAssertion)
			if err != nil {
				t.Fatalf("替换之后应是合格的 P-256 密钥：%v", err)
			}
			if _, kid, _ := k.Assertion.Active(); kid != ring.KeyID || kid == "assertion-0123456789ab" {
				t.Fatalf("在用的断言密钥应是替换后的那把：%s / %s", kid, ring.KeyID)
			}
			if !k.Assertion.(*StaticSigningRing).Generated.After(old) {
				t.Fatal("公钥集版本应随替换更新，不能停在旧 Secret 的创建时间")
			}
			if s.Labels[keyUseLabel] != "assertion" {
				t.Fatalf("替换不应丢掉标签：%v", s.Labels)
			}
			if key, kid, _ := k.Session.Active(); !bytes.Equal(key, sessionKey) || kid != "session-legacy" {
				t.Fatal("会话密钥不应被替换")
			}

			// 新密钥能签、agent 用公钥集能验。
			set, err := k.AssertionJWKS()
			if err != nil {
				t.Fatal(err)
			}
			keys, err := set.KeySet()
			if err != nil {
				t.Fatal(err)
			}
			b := assertiontest.Vectors[0].Binding()
			signed, err := (&jws.Issuer{Key: k.Assertion}).Issue(ctx, assertion.Claims{
				Issuer: "https://hub.example", Audience: assertion.Audience("c-1"), Subject: "matr:user:alice", UID: "u-1",
				Channel: assertion.ChannelConsole, Credential: assertion.CredentialSession, ID: "r.1", RequestID: "r", RequestHash: b.Hash(),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := (&jws.Verifier{Keys: keys, Issuer: "https://hub.example"}).Verify(ctx, signed.Token, "c-1", b); err != nil {
				t.Fatalf("用公钥集验替换后的密钥签的断言：%v", err)
			}
			if set.Version != k.Assertion.Version() {
				t.Fatalf("公钥集版本 %d，期望 %d", set.Version, k.Assertion.Version())
			}
		})
	}
}

// 没有注解的旧 Secret：公钥集版本取 Secret 的创建时间。
func TestKeyringVersionFallsBackToCreationTime(t *testing.T) {
	created := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	data, err := newSigningKey(KeyUseOIDC)
	if err != nil {
		t.Fatal(err)
	}
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: KeysNamespace, Name: oidcKeySecret, CreationTimestamp: metav1.NewTime(created)}, Data: data}
	ring, err := parseSigningKey(s, KeyUseOIDC)
	if err != nil {
		t.Fatal(err)
	}
	if ring.Version() != created.UnixMilli() {
		t.Fatalf("版本 = %d，期望 %d", ring.Version(), created.UnixMilli())
	}
}

// 对称密钥不合格时报错，不悄悄换掉（换会话密钥会让全部用户掉线，交给运维判断）。
func TestKeyringRejectsMalformedSymmetricKey(t *testing.T) {
	bad := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: KeysNamespace, Name: sessionKeySecret},
		Data:       map[string][]byte{"key": []byte("short"), "kid": []byte("session-x")},
	}
	c := fake.NewClientBuilder().WithObjects(bad).Build()
	if _, err := LoadOrCreateKeyring(context.Background(), c, logr.Discard()); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("应报密钥不合格，得到 %v", err)
	}
}

func TestStaticRings(t *testing.T) {
	var empty *StaticSigningRing
	if _, _, err := empty.Active(); err == nil {
		t.Fatal("空环不应给出签名器")
	}
	if len(empty.PublicKeys()) != 0 || empty.Version() != 0 {
		t.Fatal("空环没有公钥")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := &StaticSigningRing{KeyID: "oidc-x", Signer: key}
	if pub, ok := r.Lookup("oidc-x"); !ok || !key.PublicKey.Equal(pub) {
		t.Fatal("Lookup 应找到在用密钥的公钥")
	}
	if _, ok := r.Lookup("oidc-y"); ok {
		t.Fatal("Lookup 不应找到不认识的 kid")
	}
	sym := &StaticSymmetricRing{KeyID: "authcode-x", Key: bytes.Repeat([]byte{9}, 32)}
	got, kid, err := sym.Active()
	if err != nil || kid != "authcode-x" {
		t.Fatal(err)
	}
	got[0] = 0
	if again, _ := sym.Lookup("authcode-x"); again[0] != 9 {
		t.Fatal("对称环应返回副本")
	}
}
