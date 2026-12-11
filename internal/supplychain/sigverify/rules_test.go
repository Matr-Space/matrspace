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

package sigverify_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	sigstoresign "github.com/sigstore/sigstore-go/pkg/sign"
	"google.golang.org/protobuf/encoding/protojson"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

// repoFixture 是一个 layout 里的仓库，每次 newArtifact 推一个内容不同的制品。
type repoFixture struct {
	t  *testing.T
	ep oci.Endpoint
	r  oci.Target
	n  int
}

func newRepoFixture(t *testing.T) *repoFixture {
	t.Helper()
	ep := ocitest.NewLayout(t)
	r, err := ep.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	return &repoFixture{t: t, ep: ep, r: r}
}

func (f *repoFixture) newArtifact() ocispec.Descriptor {
	f.t.Helper()
	f.n++
	d, err := oci.PushArtifact(context.Background(), f.r, oci.ArtifactTypeDocs,
		[]oci.Layer{{MediaType: oci.MediaTypeDocsLayer, Data: []byte(strings.Repeat("x", f.n))}}, nil, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *repoFixture) verify(subject ocispec.Descriptor, m sigverify.Material, o sigverify.Options) (sigverify.Result, error) {
	return sigverify.VerifySubject(context.Background(), f.ep, "ext/widgets", subject, m, o)
}

func caMaterial(p *testPKI, ids ...sigverify.Identity) sigverify.Material {
	return sigverify.Material{
		CertificateAuthorities: []sigverify.CertificateAuthority{{Root: p.root.cert, Intermediates: []*x509.Certificate{p.intermediate.cert}}},
		Identities:             ids,
	}
}

// 验证 10 §5.7：sigstore-go 只拒绝 EKU 明确不含 codeSigning 的证书；没有 EKU 与 anyExtendedKeyUsage 由
// 我们的核对拒绝。身份按 SAN 或主题、精确值或整串正则。
func TestCertificateRules(t *testing.T) {
	p := newTestPKI(t)
	f := newRepoFixture(t)
	ctx := context.Background()
	const ourEKU = "lacks the codeSigning extended key usage"
	release := sigverify.Identity{SAN: "release@acme.example"}

	signed := map[string]ocispec.Descriptor{}
	for name, l := range p.leaves {
		d := f.newArtifact()
		if _, err := sign.SignArtifactWithOptions(ctx, f.r, d, l.kp, sign.Options{Certificate: l.cert.Raw}); err != nil {
			t.Fatalf("sign with %s: %v", name, err)
		}
		signed[name] = d
	}
	noInt := sigverify.Material{
		CertificateAuthorities: []sigverify.CertificateAuthority{{Root: p.root.cert}},
		Identities:             []sigverify.Identity{release},
	}

	cases := []struct {
		name     string
		leaf     string
		material sigverify.Material
		time     sigverify.TimePolicy
		pass     bool
		match    string
		notMatch string
	}{
		{name: "codeSigning EKU", leaf: "codesign", material: caMaterial(p, release), pass: true},
		{name: "serverAuth only is rejected by sigstore-go", leaf: "serverauth", material: caMaterial(p, release), match: "certificate", notMatch: ourEKU},
		{name: "no EKU is rejected by our check", leaf: "noeku", material: caMaterial(p, release), match: ourEKU},
		{name: "anyExtendedKeyUsage is rejected by our check", leaf: "anyeku", material: caMaterial(p, release), match: ourEKU},
		{name: "other SAN", leaf: "other", material: caMaterial(p, release), match: "identity mismatch"},
		{name: "wide SAN regexp lets other SAN through", leaf: "other", material: caMaterial(p, sigverify.Identity{SANRegExp: `.*@acme\.example`}), pass: true},
		{name: "SAN regexp is anchored", leaf: "codesign", material: caMaterial(p, sigverify.Identity{SANRegExp: `release@acme`}), match: "identity mismatch"},
		{name: "subject exact", leaf: "codesign", material: caMaterial(p, sigverify.Identity{Subject: "CN=acme codesign,O=Acme Test"}), pass: true},
		{name: "subject regexp", leaf: "codesign", material: caMaterial(p, sigverify.Identity{SubjectRegExp: `CN=acme code\w+,O=Acme Test`}), pass: true},
		{name: "subject mismatch", leaf: "other", material: caMaterial(p, sigverify.Identity{Subject: "CN=acme codesign,O=Acme Test"}), match: "identity mismatch"},
		{name: "expired leaf", leaf: "expired", material: caMaterial(p, release), match: "certificate"},
		{name: "DNS-only SAN is rejected by sigstore-go", leaf: "dnsonly", material: caMaterial(p, sigverify.Identity{SAN: "release.acme.example"}), match: "Subject Alternative Name"},
		{name: "untrusted root", leaf: "rogue", material: caMaterial(p, release), match: "certificate"},
		{name: "CA without the intermediate", leaf: "codesign", material: noInt, match: "certificate"},
		{name: "key-only trust rejects certificate signatures", leaf: "codesign", material: sigverify.KeyMaterial(p.leaves["codesign"].kp.Public()), match: "no certificate authority is trusted"},
		{name: "certificates need an observer time", leaf: "codesign", material: caMaterial(p, release), time: sigverify.NoObserverTimestamps, match: "timestamp"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := f.verify(signed[c.leaf], c.material, sigverify.Options{Time: c.time})
			if c.pass {
				if err != nil || !res.Verified {
					t.Fatalf("want pass: %v", err)
				}
				if b := res.Bundles[0]; b.Material != "certificate" || b.EKU == "" || b.SAN == "" {
					t.Fatalf("certificate details not reported: %+v", b)
				}
				return
			}
			if !errors.Is(err, sigverify.ErrSignatureInvalid) {
				t.Fatalf("want SignatureInvalid, got %v", err)
			}
			t.Logf("rejected: %v", err)
			if !strings.Contains(err.Error(), c.match) || (c.notMatch != "" && strings.Contains(err.Error(), c.notMatch)) {
				t.Fatalf("error %q: want %q, not %q", err, c.match, c.notMatch)
			}
		})
	}

	// bundle 里带证书链（cosign --certificate-chain 的形状）：不调用 AllowCertificateChain，一律拒绝，
	// 即使信任根里没有中间证书、链本身也能建起来（验证 10 §5.6，决定 H-6）。
	t.Run("certificate chain in bundle", func(t *testing.T) {
		d := f.newArtifact()
		l := p.leaves["codesign"]
		stmt := []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` + d.Digest.Encoded() + `"}}],"predicateType":"` + oci.CosignSignPredicateType + `","predicate":{}}`)
		pb, err := sigstoresign.Bundle(&sigstoresign.DSSEData{Data: stmt, PayloadType: oci.MediaTypeInToto}, l.kp,
			sigstoresign.BundleOptions{CertificateChainProvider: chainProvider{l.cert.Raw, p.intermediate.cert.Raw}})
		if err != nil {
			t.Fatal(err)
		}
		bb, err := protojson.Marshal(pb)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sign.AttachBundle(ctx, f.r, d, bb, sign.AttachOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, m := range []sigverify.Material{caMaterial(p, release), noInt} {
			res, err := f.verify(d, m, sigverify.Options{})
			if !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), "certificate chain") {
				t.Fatalf("chain bundle: %v", err)
			}
			if res.Bundles[0].Material != "x509CertificateChain" {
				t.Fatalf("material = %q", res.Bundles[0].Material)
			}
		}
	})
}

type chainProvider [][]byte

func (c chainProvider) GetCertificateChain(context.Context, sigstoresign.Keypair, *sigstoresign.CertificateProviderOptions) ([][]byte, error) {
	return c, nil
}

// 同一把钥匙签的 attestation 以制品为 subject，sigstore-go 照样验过；只有 cosign/sign/v1 算签名（验证 10 §5.6）。
func TestAttestationIsNotASignature(t *testing.T) {
	ctx := context.Background()
	f := newRepoFixture(t)
	kp := newKeypair(t)
	m := sigverify.KeyMaterial(kp.Public())
	d := f.newArtifact()
	if _, err := sign.SignArtifactWithOptions(ctx, f.r, d, kp, sign.Options{PredicateType: "https://example.com/sbom/v1"}); err != nil {
		t.Fatal(err)
	}
	res, err := f.verify(d, m, sigverify.Options{})
	if !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), "predicate type") {
		t.Fatalf("attestation only: %v", err)
	}
	if res.Bundles[0].PredicateType != "https://example.com/sbom/v1" {
		t.Fatalf("predicate not reported: %+v", res.Bundles[0])
	}
	// 再补一个真正的签名：通过，attestation 不影响结果。
	if _, err := sign.SignArtifact(ctx, f.r, d, kp); err != nil {
		t.Fatal(err)
	}
	if res, err := f.verify(d, m, sigverify.Options{}); err != nil || !res.Verified || len(res.Bundles) != 2 {
		t.Fatalf("signature + attestation: %v %+v", err, res.Bundles)
	}
}

func TestReferrerShape(t *testing.T) {
	ctx := context.Background()
	f := newRepoFixture(t)
	kp := newKeypair(t)
	m := sigverify.KeyMaterial(kp.Public())
	a, b := f.newArtifact(), f.newArtifact()
	sigA, err := sign.SignArtifact(ctx, f.r, a, kp)
	if err != nil {
		t.Fatal(err)
	}
	var sigManifest ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, f.r, sigA, &sigManifest); err != nil {
		t.Fatal(err)
	}
	bundleA, err := content.FetchAll(ctx, f.r, sigManifest.Layers[0])
	if err != nil {
		t.Fatal(err)
	}

	push := func(subject ocispec.Descriptor, artifactType string, layers ...oci.Layer) ocispec.Descriptor {
		t.Helper()
		d, err := oci.PushArtifact(ctx, f.r, artifactType, layers, nil, &subject)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	bundleLayer := func(data []byte) oci.Layer { return oci.Layer{MediaType: oci.ArtifactTypeSigstoreBundle, Data: data} }
	blobBundle, _, err := sign.SignBlob([]byte("SHA256SUMS"), kp)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		subject  ocispec.Descriptor
		referrer ocispec.Descriptor
		match    string
	}{
		{"valid", a, sigA, ""},
		{"referrer of another artifact", b, sigA, "referrer subject does not match"},
		// 把 A 的 bundle 原样挂到 B 上：形状对，但声明里的 subject 是 A。
		{"bundle copied to another subject", b, push(b, oci.ArtifactTypeSigstoreBundle, bundleLayer(bundleA)), "does not match any digest in statement"},
		{"wrong artifact type", a, push(a, oci.ArtifactTypeSPDX, bundleLayer(bundleA)), "artifactType"},
		{"two layers", a, push(a, oci.ArtifactTypeSigstoreBundle, bundleLayer(bundleA), bundleLayer([]byte("{}"))), "2 layers"},
		{"wrong layer type", a, push(a, oci.ArtifactTypeSigstoreBundle, oci.Layer{MediaType: "application/json", Data: bundleA}), "bundle layer media type"},
		{"oversized bundle", a, push(a, oci.ArtifactTypeSigstoreBundle, bundleLayer(bytes.Repeat([]byte(" "), sigverify.MaxBundleBytes+1))), "over the"},
		{"not a bundle", a, push(a, oci.ArtifactTypeSigstoreBundle, bundleLayer([]byte(`{"mediaType":"nope"}`))), "parse bundle"},
		{"message signature on an OCI artifact", a, push(a, oci.ArtifactTypeSigstoreBundle, bundleLayer(blobBundle)), "not a DSSE envelope"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			br, err := sigverify.VerifyBundle(ctx, f.r, c.subject, c.referrer, m, sigverify.Options{})
			if c.match == "" {
				if err != nil || !br.Verified || br.PredicateType != oci.CosignSignPredicateType || br.Material != "publicKey" {
					t.Fatalf("want valid: %v %+v", err, br)
				}
				return
			}
			if !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), c.match) || br.Verified || br.Error == "" {
				t.Fatalf("want SignatureInvalid mentioning %q, got %v (%+v)", c.match, err, br)
			}
		})
	}
}

// 找不到签名、签名内容丢失、签名内容被改、仓库不可达：前两种是 SignatureUnavailable，第三种是
// SignatureInvalid，最后一种不是任何原因（应当重试）。
func TestFailureReasons(t *testing.T) {
	ctx := context.Background()
	f := newRepoFixture(t)
	kp := newKeypair(t)
	m := sigverify.KeyMaterial(kp.Public())

	unsigned := f.newArtifact()
	_, err := f.verify(unsigned, m, sigverify.Options{})
	if !errors.Is(err, sigverify.ErrSignatureUnavailable) || sigverify.Reason(err) != sigverify.ReasonSignatureUnavailable {
		t.Fatalf("unsigned: %v", err)
	}

	// 只有 SBOM 这类别的 referrer 也算没有签名。
	withSBOM := f.newArtifact()
	if _, err := oci.PushArtifact(ctx, f.r, oci.ArtifactTypeSPDX, []oci.Layer{{MediaType: oci.MediaTypeSPDX, Data: []byte("{}")}}, nil, &withSBOM); err != nil {
		t.Fatal(err)
	}
	if _, err := f.verify(withSBOM, m, sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureUnavailable) {
		t.Fatalf("SBOM only: %v", err)
	}

	blobPath := func(d ocispec.Descriptor) string {
		return filepath.Join(f.ep.Layout, "blobs", "sha256", d.Digest.Encoded())
	}
	bundleOf := func(subject ocispec.Descriptor) ocispec.Descriptor {
		sig, err := sign.SignArtifact(ctx, f.r, subject, kp)
		if err != nil {
			t.Fatal(err)
		}
		var sm ocispec.Manifest
		if _, err := oci.FetchJSON(ctx, f.r, sig, &sm); err != nil {
			t.Fatal(err)
		}
		return sm.Layers[0]
	}

	lost := f.newArtifact()
	if err := os.Remove(blobPath(bundleOf(lost))); err != nil {
		t.Fatal(err)
	}
	if _, err := f.verify(lost, m, sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureUnavailable) {
		t.Fatalf("bundle blob missing: %v", err)
	}

	tampered := f.newArtifact()
	bl := bundleOf(tampered)
	b, err := os.ReadFile(blobPath(bl))
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0x01
	// oras-go 把 blob 写成只读。
	if err := os.Chmod(blobPath(bl), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blobPath(bl), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.verify(tampered, m, sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), "mismatched digest") {
		t.Fatalf("bundle blob tampered: %v", err)
	}

	reg := ocitest.NewRegistry(t, true)
	ep := reg.Endpoint(t, "x")
	reg.Close()
	if _, err := sigverify.VerifySubject(ctx, ep, "ext/widgets", unsigned, m, sigverify.Options{}); err == nil || sigverify.Reason(err) != "" {
		t.Fatalf("unreachable registry: %v (reason %q)", err, sigverify.Reason(err))
	}
}

func TestMaterialValidation(t *testing.T) {
	p := newTestPKI(t)
	kp := newKeypair(t)
	ca := []sigverify.CertificateAuthority{{Root: p.root.cert}}
	cases := []struct {
		name  string
		m     sigverify.Material
		match string
	}{
		{"empty", sigverify.Material{}, "no trusted keys"},
		{"nil key", sigverify.Material{Keys: []sigverify.Key{{ID: "k"}}}, "is empty"},
		{"window inverted", sigverify.Material{Keys: []sigverify.Key{{ID: "k", PublicKey: kp.Public(), NotBefore: p.root.cert.NotAfter, NotAfter: p.root.cert.NotBefore}}}, "notAfter is before notBefore"},
		{"CA without identities", sigverify.Material{CertificateAuthorities: ca}, "at least one identity"},
		{"identities without CA", sigverify.Material{Keys: []sigverify.Key{{ID: "k", PublicKey: kp.Public()}}, Identities: []sigverify.Identity{{SAN: "a@b"}}}, "without certificate authorities"},
		{"CA without root", sigverify.Material{CertificateAuthorities: []sigverify.CertificateAuthority{{}}, Identities: []sigverify.Identity{{SAN: "a@b"}}}, "has no root"},
		{"bad regexp", sigverify.Material{CertificateAuthorities: ca, Identities: []sigverify.Identity{{SANRegExp: "("}}}, "identity 0"},
		{"two fields in one identity", sigverify.Material{CertificateAuthorities: ca, Identities: []sigverify.Identity{{SAN: "a@b", Subject: "CN=x"}}}, "exactly one"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := sigverify.NewVerifier(c.m, sigverify.Options{}); err == nil || !strings.Contains(err.Error(), c.match) {
				t.Fatalf("NewVerifier: %v, want %q", err, c.match)
			}
		})
	}
	if _, err := sigverify.NewVerifier(sigverify.KeyMaterial(kp.Public()), sigverify.Options{Time: 7}); err == nil {
		t.Fatal("unknown time policy accepted")
	}
}

// 文件签名（SHA256SUMS）：messageSignature 形状的 bundle 离线可验，DER 签名可用 crypto/ecdsa（即 openssl）校验。
func TestBlobSignatures(t *testing.T) {
	kp, other := newKeypair(t), newKeypair(t)
	data := []byte("5a7a78cc…  matrspace-base-v0.3.0-amd64.tar\n")
	bundleJSON, der, err := sign.SignBlob(data, kp)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(data)
	if !ecdsa.VerifyASN1(kp.Public().(*ecdsa.PublicKey), h[:], der) {
		t.Fatal("DER signature does not verify with crypto/ecdsa")
	}
	br, err := sigverify.VerifyBlob(bundleJSON, data, sigverify.KeyMaterial(other.Public(), kp.Public()))
	if err != nil || !br.Verified || br.Key != "key-1" {
		t.Fatalf("VerifyBlob: %v %+v", err, br)
	}
	if _, err := sigverify.VerifyBlob(bundleJSON, append(data, '!'), sigverify.KeyMaterial(kp.Public())); !errors.Is(err, sigverify.ErrSignatureInvalid) {
		t.Fatalf("tampered data: %v", err)
	}
	if _, err := sigverify.VerifyBlob(bundleJSON, data, sigverify.KeyMaterial(other.Public())); !errors.Is(err, sigverify.ErrSignatureInvalid) {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := sigverify.VerifyBlob(bytes.Repeat([]byte(" "), sigverify.MaxBundleBytes+1), data, sigverify.KeyMaterial(kp.Public())); !errors.Is(err, sigverify.ErrSignatureInvalid) {
		t.Fatalf("oversized bundle: %v", err)
	}

	// OCI 制品的 DSSE bundle 不能当文件签名用。
	f := newRepoFixture(t)
	d := f.newArtifact()
	sig, err := sign.SignArtifact(context.Background(), f.r, d, kp)
	if err != nil {
		t.Fatal(err)
	}
	var sm ocispec.Manifest
	if _, err := oci.FetchJSON(context.Background(), f.r, sig, &sm); err != nil {
		t.Fatal(err)
	}
	dsse, err := content.FetchAll(context.Background(), f.r, sm.Layers[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sigverify.VerifyBlob(dsse, data, sigverify.KeyMaterial(kp.Public())); err == nil || !strings.Contains(err.Error(), "not a message signature") {
		t.Fatalf("DSSE bundle as blob signature: %v", err)
	}
}
