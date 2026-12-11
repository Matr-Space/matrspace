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

package oauth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authserver"
)

func oidcRing(t *testing.T) (*authserver.StaticSigningRing, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := jws.KeyID(string(authserver.KeyUseOIDC), key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return &authserver.StaticSigningRing{KeyID: kid, Signer: key}, key
}

// /oauth/jwks 发布 oidc 环的公钥（MCP 规格 §7）：{"keys":[{"kty":"EC","crv":"P-256","alg":"ES256",
// "use":"sig","kid","x","y"}]}，可缓存 5 分钟；只允许 GET 与 HEAD。
func TestJWKSHandler(t *testing.T) {
	ring, key := oidcRing(t)
	h := JWKS(ring)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/jwks", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" ||
		rec.Header().Get("Cache-Control") != "max-age=300" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET = %d，头 %v", rec.Code, rec.Header())
	}
	shape := regexp.MustCompile(`^\{"keys":\[\{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid":"oidc-[0-9a-f]{12}",` +
		`"x":"[A-Za-z0-9_-]{43}","y":"[A-Za-z0-9_-]{43}"\}\]\}\n$`)
	if !shape.Match(rec.Body.Bytes()) {
		t.Fatalf("响应体的形状不对：%s", rec.Body.String())
	}
	var set KeySet
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil || len(set.Keys) != 1 {
		t.Fatalf("解析响应体：%v", err)
	}
	pub, err := set.Keys[0].PublicKey()
	if err != nil || !pub.Equal(key.Public()) || set.Keys[0].Kid != ring.KeyID {
		t.Fatalf("发布的公钥不是 oidc 环里的那把：%v", err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/oauth/jwks", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD = %d，响应体 %d 字节", rec.Code, rec.Body.Len())
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/oauth/jwks", nil))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s = %d", m, rec.Code)
		}
	}
}

// 环里的密钥不是 P-256 时不发布半份公钥集，回 503 且不让缓存。
func TestJWKSHandlerBadRing(t *testing.T) {
	_, ed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	JWKS(&authserver.StaticSigningRing{KeyID: "oidc-x", Signer: ed}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/jwks", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("坏的环 = %d，Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}
