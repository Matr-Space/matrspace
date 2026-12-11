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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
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
		{name: "DNS-only SAN is rejected by sigstore-go", leaf: "dnsonly", material: caMaterial(p, sigverify.Identity{Subject: "CN=acme dnsonly,O=Acme Test"}), match: "Subject Alternative Name"},
		{name: "DNS SAN is not an identity", leaf: "dnsextra", material: caMaterial(p, sigverify.Identity{SANRegExp: `release\.acme\.example`}), match: "identity mismatch"},
		{name: "email SAN next to a DNS SAN", leaf: "dnsextra", material: caMaterial(p, sigverify.Identity{SAN: "intern@acme.example"}), pass: true},
		{name: "untrusted root", leaf: "rogue", material: caMaterial(p, release), match: "certificate"},
		{name: "CA without the intermediate", leaf: "codesign", material: noInt, match: "certificate"},
		{name: "key-only trust rejects certificate signatures", leaf: "codesign", material: sigverify.KeyMaterial(p.leaves["codesign"].kp.Public()), match: "no certificate authority is trusted"},
		// agent 首次应用（RFC 0003 §4.5）：CA 型签名者照样按当前时间核对证书。
		{name: "CA signers under NoObserverTimestamps", leaf: "codesign", material: caMaterial(p, release), time: sigverify.NoObserverTimestamps, pass: true},
		{name: "expired leaf under NoObserverTimestamps", leaf: "expired", material: caMaterial(p, release), time: sigverify.NoObserverTimestamps, match: "certificate"},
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
				// 报告里列出全部 SAN，DNS 型也在（只是不参与身份比对）。
				if c.leaf == "dnsextra" && res.Bundles[0].SAN != "intern@acme.example,release.acme.example" {
					t.Fatalf("SAN = %q", res.Bundles[0].SAN)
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

	// bundle 里带证书链（cosign --certificate-chain 的形状）：一律拒绝，即使信任根里没有中间证书、链本身
	// 也能建起来（验证 10 §5.6，决定 H-6）。mediaType 改成 v0.2 也一样：它不在签名覆盖之内，sigstore-go
	// 对 v0.2 不拒绝证书链，拒绝靠的是我们自己按材料类型的核对。
	for _, mt := range []string{oci.ArtifactTypeSigstoreBundle, bundleV02} {
		t.Run("certificate chain in bundle/"+mt, func(t *testing.T) {
			d := f.newArtifact()
			l := p.leaves["codesign"]
			stmt := []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` + d.Digest.Encoded() + `"}}],"predicateType":"` + oci.CosignSignPredicateType + `","predicate":{}}`)
			pb, err := sigstoresign.Bundle(&sigstoresign.DSSEData{Data: stmt, PayloadType: oci.MediaTypeInToto}, l.kp,
				sigstoresign.BundleOptions{CertificateChainProvider: chainProvider{l.cert.Raw, p.intermediate.cert.Raw}})
			if err != nil {
				t.Fatal(err)
			}
			pb.MediaType = mt
			bb, err := protojson.Marshal(pb)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sign.AttachBundle(ctx, f.r, d, bb, sign.AttachOptions{}); err != nil {
				t.Fatal(err)
			}
			for _, m := range []sigverify.Material{caMaterial(p, release), noInt} {
				res, err := f.verify(d, m, sigverify.Options{})
				if !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), "certificate chain") || res.Verified {
					t.Fatalf("chain bundle: %v", err)
				}
				if res.Bundles[0].Material != "x509CertificateChain" {
					t.Fatalf("material = %q", res.Bundles[0].Material)
				}
			}
		})
	}

	// 同一份材料里既有公钥也有 CA（RFC 0003 §4.5 agent 首次应用）：NoObserverTimestamps 只作用于公钥，
	// 过了 notAfter 的公钥照样通过，证书签的照样按当前时间核对、通过。
	t.Run("mixed key and CA material", func(t *testing.T) {
		kp := newKeypair(t)
		mixed := caMaterial(p, release)
		mixed.Keys = []sigverify.Key{{ID: "k", PublicKey: kp.Public(), NotAfter: time.Now().Add(-24 * time.Hour)}}
		byKey, byCert, byExpiredCert := f.newArtifact(), f.newArtifact(), f.newArtifact()
		if _, err := sign.SignArtifact(ctx, f.r, byKey, kp); err != nil {
			t.Fatal(err)
		}
		for _, s := range []struct {
			d    ocispec.Descriptor
			leaf string
		}{{byCert, "codesign"}, {byExpiredCert, "expired"}} {
			l := p.leaves[s.leaf]
			if _, err := sign.SignArtifactWithOptions(ctx, f.r, s.d, l.kp, sign.Options{Certificate: l.cert.Raw}); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range []struct {
			subject ocispec.Descriptor
			time    sigverify.TimePolicy
			match   string
		}{
			{byKey, sigverify.NoObserverTimestamps, ""},
			{byCert, sigverify.NoObserverTimestamps, ""},
			{byExpiredCert, sigverify.NoObserverTimestamps, "certificate"},
			{byKey, sigverify.CurrentTime, "validity window"},
			{byCert, sigverify.CurrentTime, ""},
		} {
			res, err := f.verify(c.subject, mixed, sigverify.Options{Time: c.time})
			if c.match == "" {
				if err != nil || !res.Verified {
					t.Errorf("time %d, %s: want pass, got %v", c.time, res.Bundles[0].Material, err)
				}
				continue
			}
			if !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), c.match) {
				t.Errorf("time %d, %s: want SignatureInvalid mentioning %q, got %v", c.time, res.Bundles[0].Material, c.match, err)
			}
		}
	})
}

// bundleV02 是 sigstore bundle v0.2 的 mediaType（签名方不产出，用来构造改过版本号的 bundle）。
const bundleV02 = "application/vnd.dev.sigstore.bundle+json;version=0.2"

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
	// 同一个 bundle 只把 mediaType 改成 v0.2：签名仍然对，但只认 v0.3。
	pbA := new(protobundle.Bundle)
	if err := protojson.Unmarshal(bundleA, pbA); err != nil {
		t.Fatal(err)
	}
	pbA.MediaType = bundleV02
	bundleAv02, err := protojson.Marshal(pbA)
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
		{"bundle v0.2", a, push(a, oci.ArtifactTypeSigstoreBundle, bundleLayer(bundleAv02)), "bundle media type"},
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

// 找不到签名、签名内容丢失、签名内容被改或被截断、仓库不可达或连接中途断开：前两种是
// SignatureUnavailable，中间两种是 SignatureInvalid，最后两种不是任何原因（应当重试）。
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
		return bundleLayerOf(t, f.r, sig)
	}
	rewrite := func(d ocispec.Descriptor, edit func([]byte) []byte) {
		t.Helper()
		b, err := os.ReadFile(blobPath(d))
		if err != nil {
			t.Fatal(err)
		}
		// oras-go 把 blob 写成只读。
		if err := os.Chmod(blobPath(d), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(blobPath(d), edit(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	lost := f.newArtifact()
	if err := os.Remove(blobPath(bundleOf(lost))); err != nil {
		t.Fatal(err)
	}
	if _, err := f.verify(lost, m, sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureUnavailable) {
		t.Fatalf("bundle blob missing: %v", err)
	}

	tampered := f.newArtifact()
	rewrite(bundleOf(tampered), func(b []byte) []byte { b[len(b)/2] ^= 0x01; return b })
	if _, err := f.verify(tampered, m, sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), "mismatched digest") {
		t.Fatalf("bundle blob tampered: %v", err)
	}

	// 离线包里的文件被截断：重试也不会好，与改过一样是签名无效。
	truncated := f.newArtifact()
	rewrite(bundleOf(truncated), func(b []byte) []byte { return b[:len(b)/2] })
	if _, err := f.verify(truncated, m, sigverify.Options{}); !errors.Is(err, sigverify.ErrSignatureInvalid) || !strings.Contains(err.Error(), "unexpected EOF") {
		t.Fatalf("bundle blob truncated: %v", err)
	}

	// 远端仓库上同样的短读可能只是连接中途断了：不是任何原因，应当重试；连接恢复后通过。
	cut := &blobCutter{}
	cutEP := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, Wrap: cut.wrap}).Endpoint(t, "x")
	cr, err := cutEP.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	remoteSubject := pushDocs(t, cr, "remote")
	sig, err := sign.SignArtifact(ctx, cr, remoteSubject, kp)
	if err != nil {
		t.Fatal(err)
	}
	cut.set(bundleLayerOf(t, cr, sig).Digest)
	if _, err := sigverify.VerifySubject(ctx, cutEP, "ext/widgets", remoteSubject, m, sigverify.Options{}); err == nil || sigverify.Reason(err) != "" || !strings.Contains(err.Error(), "unexpected EOF") {
		t.Fatalf("short read from a registry: %v (reason %q)", err, sigverify.Reason(err))
	}
	cut.set("")
	if res, err := sigverify.VerifySubject(ctx, cutEP, "ext/widgets", remoteSubject, m, sigverify.Options{}); err != nil || !res.Verified {
		t.Fatalf("after the connection recovers: %v", err)
	}

	reg := ocitest.NewRegistry(t, true)
	ep := reg.Endpoint(t, "x")
	reg.Close()
	if _, err := sigverify.VerifySubject(ctx, ep, "ext/widgets", unsigned, m, sigverify.Options{}); err == nil || sigverify.Reason(err) != "" {
		t.Fatalf("unreachable registry: %v (reason %q)", err, sigverify.Reason(err))
	}
}

// 一个制品有两个签名：一个由不受信的钥匙签，另一个有效、但取的时候连接断了。结论是“重试”而不是
// SignatureInvalid：取不到的那个可能正是有效的（根轮换期间就有两个签名，实现规格 supplychain §3.6）。
func TestTransportErrorIsRetried(t *testing.T) {
	ctx := context.Background()
	kp, other := newKeypair(t), newKeypair(t)
	m := sigverify.KeyMaterial(kp.Public())
	cut := &blobCutter{}
	ep := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, Wrap: cut.wrap}).Endpoint(t, "x")
	r, err := ep.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	subject := pushDocs(t, r, "two signatures")
	if _, err := sign.SignArtifact(ctx, r, subject, other); err != nil {
		t.Fatal(err)
	}
	good, err := sign.SignArtifact(ctx, r, subject, kp)
	if err != nil {
		t.Fatal(err)
	}
	cut.set(bundleLayerOf(t, r, good).Digest)

	res, err := sigverify.VerifySubject(ctx, ep, "ext/widgets", subject, m, sigverify.Options{})
	if err == nil || res.Verified || sigverify.Reason(err) != "" {
		t.Fatalf("want a retryable error, got %v (reason %q)", err, sigverify.Reason(err))
	}
	if !strings.Contains(err.Error(), "unexpected EOF") || !strings.Contains(err.Error(), "no trusted key verified the signature") {
		t.Fatalf("error should name both the transport failure and the invalid signature: %v", err)
	}
	if len(res.Bundles) != 2 || !anyBundle(res, func(b sigverify.BundleResult) bool { return strings.Contains(b.Error, "no trusted key") }) {
		t.Fatalf("invalid bundle not reported: %+v", res.Bundles)
	}

	cut.set("")
	if res, err := sigverify.VerifySubject(ctx, ep, "ext/widgets", subject, m, sigverify.Options{}); err != nil || !res.Verified {
		t.Fatalf("after the connection recovers: %v", err)
	}
}

// blobCutter 让对某个 blob 的 GET 只送出前 16 个字节就断开连接（Content-Length 照常），客户端读到
// unexpected EOF：远端仓库上连接中途断开的样子。
type blobCutter struct {
	mu     sync.Mutex
	target digest.Digest
}

func (c *blobCutter) set(d digest.Digest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.target = d
}

func (c *blobCutter) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		target := c.target
		c.mu.Unlock()
		if target != "" && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/blobs/"+target.String()) {
			w = &cutWriter{ResponseWriter: w, left: 16}
		}
		next.ServeHTTP(w, r)
	})
}

type cutWriter struct {
	http.ResponseWriter
	left int
}

func (c *cutWriter) Write(b []byte) (int, error) {
	if len(b) <= c.left {
		c.left -= len(b)
		return c.ResponseWriter.Write(b)
	}
	_, _ = c.ResponseWriter.Write(b[:c.left])
	// 先把响应头与已写的部分送出去，再断开：客户端看到的是 200 与一段不完整的正文。
	if fl, ok := c.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
	panic(http.ErrAbortHandler)
}

// pushDocs 在 t 里推一个内容为 body 的文档制品。
func pushDocs(t *testing.T, target oci.Target, body string) ocispec.Descriptor {
	t.Helper()
	d, err := oci.PushArtifact(context.Background(), target, oci.ArtifactTypeDocs, []oci.Layer{{MediaType: oci.MediaTypeDocsLayer, Data: []byte(body)}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// bundleLayerOf 返回签名 referrer 里 bundle 那一层的描述符。
func bundleLayerOf(t *testing.T, f content.Fetcher, sig ocispec.Descriptor) ocispec.Descriptor {
	t.Helper()
	var sm ocispec.Manifest
	if _, err := oci.FetchJSON(context.Background(), f, sig, &sm); err != nil {
		t.Fatal(err)
	}
	return sm.Layers[0]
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
		{"DNS name as SAN identity", sigverify.Material{CertificateAuthorities: ca, Identities: []sigverify.Identity{{SAN: "release.acme.example"}}}, "neither an email address nor a URI"},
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
	for _, san := range []string{"release@acme.example", "spiffe://acme.example/ci/release", "urn:acme:release"} {
		if _, err := sigverify.NewVerifier(sigverify.Material{CertificateAuthorities: ca, Identities: []sigverify.Identity{{SAN: san}}}, sigverify.Options{}); err != nil {
			t.Errorf("SAN identity %q: %v", san, err)
		}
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
