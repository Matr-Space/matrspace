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

package trust_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/trust"
	"matrspace.com/matrspace/internal/version"
)

// rfc6979PEM 是 RFC 6979 附录 A.2.5 的 P-256 测试公钥（私钥也公开在 RFC 里，只能当测试数据）。
const rfc6979PEM = `-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEYP7UuiVanTHJYet0xjVtaMBJuJI7
Yfps5mliLmDyn7Z5A/4QCLi8maQa6elWKLxk8vGyDC1+n1F3o8KU1EYimQ==
-----END PUBLIC KEY-----
`

// rfc6979Fingerprint 由 `openssl pkey -pubin -in k.pub -outform DER | sha256sum` 得到（实现规格
// supplychain §3.1 的指纹定义，SECURITY.md 与官网公布的就是这个值）。
const rfc6979Fingerprint = "sha256:5a7a78cca4a0f420d9bc62bb669c3c2759e39f723d3ae10dcbe0f0815a07ecd4"

func TestFingerprintMatchesOpenSSL(t *testing.T) {
	k, err := trust.ParsePublicKeyPEM("rfc6979", []byte(rfc6979PEM))
	if err != nil {
		t.Fatal(err)
	}
	if k.Fingerprint != rfc6979Fingerprint {
		t.Fatalf("fingerprint = %s, openssl gives %s", k.Fingerprint, rfc6979Fingerprint)
	}
	if fp, err := trust.Fingerprint(k.Key); err != nil || fp != rfc6979Fingerprint {
		t.Fatalf("Fingerprint = %s %v", fp, err)
	}
}

func pubPEM(t *testing.T, curve elliptic.Curve) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func TestLoadRoots(t *testing.T) {
	a, b := pubPEM(t, elliptic.P256()), pubPEM(t, elliptic.P256())
	roots, err := trust.LoadRoots(fstest.MapFS{
		"roots/README.md":                {Data: []byte("# not a key")},
		"roots/matrspace-root-2027.pub":  {Data: b},
		"roots/matrspace-root-2026.pub":  {Data: a},
		"roots/sub/ignored.pub":          {Data: []byte("nested directories are not read")},
		"roots/matrspace-root-2026.priv": {Data: []byte("only *.pub is read")},
	}, "roots")
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 2 || roots[0].ID != "matrspace-root-2026" || roots[1].ID != "matrspace-root-2027" {
		t.Fatalf("roots = %+v", roots)
	}
	for _, r := range roots {
		if r.Dev || !strings.HasPrefix(r.Fingerprint, "sha256:") {
			t.Fatalf("root %+v", r)
		}
	}

	bad := []struct {
		name  string
		fs    fstest.MapFS
		match string
	}{
		{"P-384", fstest.MapFS{"roots/k.pub": {Data: pubPEM(t, elliptic.P384())}}, "P-256"},
		{"not PEM", fstest.MapFS{"roots/k.pub": {Data: []byte("x")}}, "no PUBLIC KEY"},
		{"private key", fstest.MapFS{"roots/k.pub": {Data: []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")}}, "no PUBLIC KEY"},
		{"two blocks", fstest.MapFS{"roots/k.pub": {Data: append(append([]byte{}, a...), b...)}}, "more than one"},
		{"same key twice", fstest.MapFS{"roots/a.pub": {Data: a}, "roots/b.pub": {Data: a}}, "same key"},
	}
	for _, c := range bad {
		t.Run(c.name, func(t *testing.T) {
			if _, err := trust.LoadRoots(c.fs, "roots"); err == nil || !strings.Contains(err.Error(), c.match) {
				t.Fatalf("LoadRoots: %v, want %q", err, c.match)
			}
		})
	}
}

// 编进二进制的根都能解析（密钥仪式之前为空，发布验签一律失败）。
func TestEmbeddedRootsParse(t *testing.T) {
	roots, err := trust.Roots()
	if err != nil {
		t.Fatalf("embedded roots: %v", err)
	}
	id := regexp.MustCompile(`^matrspace-root-[0-9]{4}$`)
	for _, r := range roots {
		if !id.MatchString(r.ID) {
			t.Errorf("embedded root %q is not named matrspace-root-<year>", r.ID)
		}
	}
	if len(roots) == 0 {
		// 没有内置根时，发布验签失败而不是放行。
		if _, err := sigverify.NewVerifier(trust.Material(roots), sigverify.Options{}); err == nil {
			t.Fatal("verifier without any root was accepted")
		}
	}
}

func TestDevRoots(t *testing.T) {
	dir := t.TempDir()
	devPath := filepath.Join(dir, "dev-root.pub")
	if err := os.WriteFile(devPath, pubPEM(t, elliptic.P256()), 0o600); err != nil {
		t.Fatal(err)
	}
	if trust.DevTrustRootsAllowed() {
		t.Fatal("test binary built with dev trust roots allowed")
	}
	if _, err := trust.WithDevRoots(devPath); !errors.Is(err, trust.ErrDevRootsNotAllowed) {
		t.Fatalf("dev root in a release build: %v", err)
	}
	embedded, _ := trust.Roots()
	if got, err := trust.WithDevRoots(); err != nil || len(got) != len(embedded) {
		t.Fatalf("WithDevRoots() = %d roots, %v", len(got), err)
	}

	restore := trust.SetDevTrustRootsAllowed("true")
	defer restore()
	got, err := trust.WithDevRoots(devPath, devPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(embedded)+1 || !got[len(got)-1].Dev || got[len(got)-1].ID != "dev:dev-root.pub" {
		t.Fatalf("with dev root: %+v", got)
	}
	if _, err := trust.WithDevRoots(filepath.Join(dir, "missing.pub")); err == nil {
		t.Fatal("missing dev root file accepted")
	}

	t.Setenv(trust.DevTrustRootEnv, " a.pub, ,b.pub ")
	if p := trust.DevRootPathsFromEnv(); strings.Join(p, "|") != "a.pub|b.pub" {
		t.Fatalf("DevRootPathsFromEnv = %v", p)
	}
}

// 引用本包的二进制在版本信息里带信任根（实现规格 supplychain §3.3；build.sh 核对 devTrustRootsAllowed）。
func TestVersionReportsTrustRoots(t *testing.T) {
	info := version.Get()
	if info.DevTrustRootsAllowed == nil || *info.DevTrustRootsAllowed || info.TrustRoots == nil || info.TrustRootsError != "" {
		t.Fatalf("version info = %+v", info)
	}
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["devTrustRootsAllowed"] != false {
		t.Fatalf("devTrustRootsAllowed = %v in %s", m["devTrustRootsAllowed"], b)
	}
	if _, ok := m["trustRoots"].([]any); !ok {
		t.Fatalf("trustRoots missing in %s", b)
	}

	restore := trust.SetDevTrustRootsAllowed("true")
	defer restore()
	if info := version.Get(); !*info.DevTrustRootsAllowed || !strings.Contains(info.String(), "DEV TRUST ROOTS ALLOWED") {
		t.Fatalf("dev build not reported: %s", info)
	}
}

// 用一把根钥匙签的版本清单与 SHA256SUMS，只凭编进去的根（这里用测试生成的根代替）就能离线验过；
// 换一套根就验不过。
func TestRootSignedContentVerifiesOffline(t *testing.T) {
	ctx := context.Background()
	privPEM, pub, fp, err := sign.GenerateKey("matrspace-root-test", nil)
	if err != nil {
		t.Fatal(err)
	}
	kp, err := sign.ParseKey(privPEM, nil)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := trust.LoadRoots(fstest.MapFS{"roots/matrspace-root-test.pub": {Data: pub}}, "roots")
	if err != nil || len(roots) != 1 || roots[0].Fingerprint != fp {
		t.Fatalf("roots = %+v %v", roots, err)
	}
	others, err := trust.LoadRoots(fstest.MapFS{"roots/other.pub": {Data: pubPEM(t, elliptic.P256())}}, "roots")
	if err != nil {
		t.Fatal(err)
	}

	sums := []byte("0000  matrspace-base-v0.3.0-amd64.tar\n")
	bundleJSON, _, err := sign.SignBlob(sums, kp)
	if err != nil {
		t.Fatal(err)
	}
	if br, err := sigverify.VerifyBlob(bundleJSON, sums, trust.Material(roots)); err != nil || br.Key != "matrspace-root-test" {
		t.Fatalf("SHA256SUMS: %v %+v", err, br)
	}
	if _, err := sigverify.VerifyBlob(bundleJSON, sums, trust.Material(others)); !errors.Is(err, sigverify.ErrSignatureInvalid) {
		t.Fatalf("SHA256SUMS with other roots: %v", err)
	}

	ep := ocitest.NewLayout(t)
	r, err := ep.Repo("release/manifest")
	if err != nil {
		t.Fatal(err)
	}
	man, err := oci.PushArtifact(ctx, r, oci.ArtifactTypeReleaseManifest,
		[]oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: []byte(`{"kind":"ReleaseManifest"}`)}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Tag(ctx, man, "v0.3.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := sign.SignArtifact(ctx, r, man, kp); err != nil {
		t.Fatal(err)
	}
	if _, err := sigverify.VerifySubject(ctx, ep, "release/manifest", man, trust.Material(roots), sigverify.Options{}); err != nil {
		t.Fatalf("release manifest: %v", err)
	}
	if _, err := sigverify.VerifySubject(ctx, ep, "release/manifest", man, trust.Material(others), sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureInvalid) {
		t.Fatalf("release manifest with other roots: %v", err)
	}
}
