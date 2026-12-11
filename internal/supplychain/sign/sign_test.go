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

package sign_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/secure-systems-lab/go-securesystemslib/encrypted"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

func TestGenerateAndLoadKey(t *testing.T) {
	pass := []byte("correct horse")
	privPEM, pubPEM, fp, err := sign.GenerateKey("matrspace-release-test", pass)
	if err != nil {
		t.Fatal(err)
	}
	if blk, _ := pem.Decode(privPEM); blk == nil || blk.Type != sign.PEMTypeEncryptedSigstore {
		t.Fatalf("private key PEM type: %v", blk)
	}
	// 加密内容是 go-securesystemslib 的 JSON（scrypt + secretbox），cosign 用同一格式。
	blk, _ := pem.Decode(privPEM)
	var env map[string]any
	if err := json.Unmarshal(blk.Bytes, &env); err != nil || env["kdf"] == nil || env["cipher"] == nil {
		t.Fatalf("encrypted key is not the go-securesystemslib format: %v %v", env, err)
	}
	path := filepath.Join(t.TempDir(), "k.key")
	if err := os.WriteFile(path, privPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	kp, err := sign.LoadKey(path, pass)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := kp.Fingerprint(); got != fp {
		t.Fatalf("fingerprint of loaded key %s, generated %s", got, fp)
	}
	pub, err := trust.ParsePublicKeyPEM("k", pubPEM)
	if err != nil || pub.Fingerprint != fp {
		t.Fatalf("public key PEM: %v %v", pub.Fingerprint, err)
	}
	if _, err := sign.LoadKey(path, []byte("wrong")); err == nil || !strings.Contains(err.Error(), "decrypt") {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, _, _, err := sign.GenerateKey("Bad_ID", pass); err == nil {
		t.Fatal("invalid key id accepted")
	}
	// 钥匙提示是 SPKI 的 SHA-256（base64）。
	if h, err := base64.StdEncoding.DecodeString(string(kp.GetHint())); err != nil || len(h) != 32 {
		t.Fatalf("hint = %q", kp.GetHint())
	}
}

func TestParseKeyFormats(t *testing.T) {
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(p256)
	if err != nil {
		t.Fatal(err)
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der384, err := x509.MarshalPKCS8PrivateKey(p384)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := encrypted.Encrypt(der, []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	enc := func(typ string, b []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}) }
	cases := []struct {
		name  string
		pem   []byte
		pass  string
		match string
	}{
		{name: "unencrypted PKCS#8", pem: enc(sign.PEMTypePKCS8, der)},
		{name: "cosign legacy type", pem: enc(sign.PEMTypeEncryptedCosign, legacy), pass: "pw"},
		{name: "P-384", pem: enc(sign.PEMTypePKCS8, der384), match: "P-256"},
		{name: "SEC1", pem: enc("EC PRIVATE KEY", der), match: "unsupported PEM block"},
		{name: "two blocks", pem: append(enc(sign.PEMTypePKCS8, der), enc(sign.PEMTypePKCS8, der)...), match: "more than one"},
		{name: "not PEM", pem: []byte("hello"), match: "no PEM block"},
		{name: "garbage DER", pem: enc(sign.PEMTypePKCS8, []byte("x")), match: "PKCS#8"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kp, err := sign.ParseKey(c.pem, []byte(c.pass))
			if c.match == "" {
				if err != nil {
					t.Fatal(err)
				}
				if !kp.Public().(*ecdsa.PublicKey).Equal(&p256.PublicKey) {
					t.Fatal("parsed a different key")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.match) {
				t.Fatalf("ParseKey: %v, want %q", err, c.match)
			}
		})
	}
}

func newKeypair(t *testing.T) *sign.Keypair {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kp, err := sign.NewKeypair(k)
	if err != nil {
		t.Fatal(err)
	}
	return kp
}

// 签名 referrer 的形状与 cosign v3 `sign` 写的相同（验证 10 §5.6），bundle 是 DSSE 包着的 in-toto 声明。
func TestSignArtifactShape(t *testing.T) {
	ctx := context.Background()
	t.Setenv("SOURCE_DATE_EPOCH", "1767225600")
	r, err := ocitest.NewLayout(t).Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := ocitest.BuildExtension(ctx, r, ocitest.ExtensionOptions{Name: "widgets", Version: "0.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := sign.SignArtifact(ctx, r, subject, newKeypair(t))
	if err != nil {
		t.Fatal(err)
	}
	if ref.ArtifactType != oci.ArtifactTypeSigstoreBundle || ref.MediaType != ocispec.MediaTypeImageManifest {
		t.Fatalf("referrer descriptor = %+v", ref)
	}
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, r, ref, &m); err != nil {
		t.Fatal(err)
	}
	wantAnn := map[string]string{
		ocispec.AnnotationCreated:         "2026-01-01T00:00:00Z",
		oci.AnnotationBundleContent:       "dsse-envelope",
		oci.AnnotationBundlePredicateType: oci.CosignSignPredicateType,
	}
	for k, v := range wantAnn {
		if m.Annotations[k] != v {
			t.Errorf("annotation %s = %q, want %q", k, m.Annotations[k], v)
		}
	}
	if m.ArtifactType != oci.ArtifactTypeSigstoreBundle || m.Config.MediaType != oci.MediaTypeEmpty || m.Config.Size != 2 {
		t.Fatalf("manifest = %+v", m)
	}
	if m.Subject == nil || m.Subject.Digest != subject.Digest || m.Subject.MediaType != ocispec.MediaTypeImageIndex {
		t.Fatalf("subject = %+v", m.Subject)
	}
	if len(m.Layers) != 1 || m.Layers[0].MediaType != oci.ArtifactTypeSigstoreBundle ||
		m.Layers[0].Annotations[ocispec.AnnotationTitle] != "sha256-"+m.Layers[0].Digest.Encoded()+".sigstore.json" {
		t.Fatalf("layers = %+v", m.Layers)
	}
	bb, err := content.FetchAll(ctx, r, m.Layers[0])
	if err != nil {
		t.Fatal(err)
	}
	pb := new(protobundle.Bundle)
	if err := protojson.Unmarshal(bb, pb); err != nil {
		t.Fatal(err)
	}
	if pb.GetMediaType() != oci.ArtifactTypeSigstoreBundle || pb.GetVerificationMaterial().GetPublicKey() == nil ||
		len(pb.GetVerificationMaterial().GetTlogEntries()) != 0 || pb.GetVerificationMaterial().GetTimestampVerificationData() != nil {
		t.Fatalf("bundle: mediaType %q, material %T, tlog %d", pb.GetMediaType(), pb.GetVerificationMaterial().GetContent(), len(pb.GetVerificationMaterial().GetTlogEntries()))
	}
	env := pb.GetDsseEnvelope()
	if env == nil || env.GetPayloadType() != oci.MediaTypeInToto || len(env.GetSignatures()) != 1 {
		t.Fatalf("envelope = %v", env)
	}
	var stmt struct {
		Type          string `json:"_type"`
		PredicateType string `json:"predicateType"`
		Subject       []struct {
			Digest map[string]string `json:"digest"`
		} `json:"subject"`
	}
	if err := json.Unmarshal(env.GetPayload(), &stmt); err != nil {
		t.Fatal(err)
	}
	if stmt.Type != oci.InTotoStatementType || stmt.PredicateType != oci.CosignSignPredicateType ||
		len(stmt.Subject) != 1 || stmt.Subject[0].Digest["sha256"] != subject.Digest.Encoded() {
		t.Fatalf("statement = %+v", stmt)
	}
}

func TestSignArtifactRejects(t *testing.T) {
	ctx := context.Background()
	r, err := ocitest.NewLayout(t).Repo("x")
	if err != nil {
		t.Fatal(err)
	}
	kp := newKeypair(t)
	blob, err := oci.PushBlob(ctx, r, "application/octet-stream", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sign.SignArtifact(ctx, r, blob, kp); err == nil || !strings.Contains(err.Error(), "not a manifest") {
		t.Fatalf("signing a blob: %v", err)
	}
	subject, err := oci.PushArtifact(ctx, r, oci.ArtifactTypeDocs, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sign.SignArtifact(ctx, r, subject, nil); err == nil {
		t.Fatal("signing without a key succeeded")
	}
	// 证书里的公钥不是这把钥匙的。
	other := newKeypair(t)
	ca, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "x"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, other.Public(), ca)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sign.SignArtifactWithOptions(ctx, r, subject, kp, sign.Options{Certificate: der}); err == nil || !strings.Contains(err.Error(), "not for this key") {
		t.Fatalf("certificate of another key: %v", err)
	}
}

// 在只有回退标签的仓库里签名：先探测、再按端点打开，签名经回退标签可见，并能离线验过。
func TestSignInRegistryWithoutReferrersAPI(t *testing.T) {
	ctx := context.Background()
	reg := ocitest.NewRegistry(t, false)
	ep := reg.Endpoint(t, "p")
	r, err := ep.Repo("charts/matrspace")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := oci.PushArtifact(ctx, r, oci.ArtifactTypeDocs, []oci.Layer{{MediaType: oci.MediaTypeDocsLayer, Data: []byte("d")}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := ep.ProbeReferrersAPI(ctx, "charts/matrspace", subject); err != nil || ok {
		t.Fatalf("probe = %v %v", ok, err)
	}
	if r, err = ep.Repo("charts/matrspace"); err != nil {
		t.Fatal(err)
	}
	kp := newKeypair(t)
	if _, err := sign.SignArtifact(ctx, r, subject, kp); err != nil {
		t.Fatal(err)
	}
	res, err := sigverify.VerifySubject(ctx, ep, "charts/matrspace", subject, sigverify.KeyMaterial(kp.Public()), sigverify.Options{})
	if err != nil || res.Source != "fallback-tag" {
		t.Fatalf("verify: %v (source %s)", err, res.Source)
	}
}

// 信任引导的另一条路（实现规格 supplychain §3.4）：不信任何 MatrSpace 二进制的用户只用 openssl 校验
// SHA256SUMS.sig，并用 openssl 复现公布的根指纹。机器上没有 openssl 时跳过（CI 的 ubuntu 有）。
func TestBlobSignatureVerifiesWithOpenSSL(t *testing.T) {
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not found")
	}
	privPEM, pubPEM, fp, err := sign.GenerateKey("matrspace-root-test", []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	kp, err := sign.ParseKey(privPEM, []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	sums := []byte("0123456789abcdef  matrspace-base-v0.3.0-amd64.tar\n")
	_, der, err := sign.SignBlob(sums, kp)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pub := write("root.pub", pubPEM)
	sig := write("SHA256SUMS.sig", der)
	good := write("SHA256SUMS", sums)
	bad := write("SHA256SUMS.tampered", append([]byte("f"), sums[1:]...))

	if out, err := exec.Command(openssl, "dgst", "-sha256", "-verify", pub, "-signature", sig, good).CombinedOutput(); err != nil || !strings.Contains(string(out), "Verified OK") {
		t.Fatalf("openssl dgst -verify: %v: %s", err, out)
	}
	if out, err := exec.Command(openssl, "dgst", "-sha256", "-verify", pub, "-signature", sig, bad).CombinedOutput(); err == nil {
		t.Fatalf("openssl accepted tampered SHA256SUMS: %s", out)
	}
	spki, err := exec.Command(openssl, "pkey", "-pubin", "-in", pub, "-outform", "DER").Output()
	if err != nil {
		t.Fatalf("openssl pkey: %v", err)
	}
	if got := fmt.Sprintf("sha256:%x", sha256.Sum256(spki)); got != fp {
		t.Fatalf("openssl fingerprint %s, GenerateKey reported %s", got, fp)
	}
}
