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

package component

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"testing"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"matrspace.com/matrspace/internal/agent/trust"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

func testKeypair(t testing.TB) *sign.Keypair {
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

func testSigner(t testing.TB, id string, kp *sign.Keypair, names ...string) trust.Signer {
	t.Helper()
	pemBytes, err := kp.PublicKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	s, err := trust.NewSigner(id, pemBytes, names...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func staticTrust(f *trust.File, err error) func(context.Context) (*trust.File, error) {
	return func(context.Context) (*trust.File, error) { return f, err }
}

// signChart 在端点 ep 的仓库里推一个 chart 并按 sign 签名；ep 是远端仓库时先探测 Referrers API，
// 没有 API 的仓库由 oras-go 写回退标签（cosign v3 与 matrctl mirror push 的做法）。
func signChart(t testing.TB, ep oci.Endpoint, version string, sign func(ctx context.Context, tgt oci.Target, subject ocispec.Descriptor)) ocispec.Descriptor {
	t.Helper()
	ctx := context.Background()
	desc, _ := pushTestChart(t, ep, testChartRepo, version)
	if !ep.IsLayout() {
		if _, err := ep.ProbeReferrersAPI(ctx, testChartRepo, desc); err != nil {
			t.Fatal(err)
		}
	}
	tgt, err := ep.Repo(testChartRepo)
	if err != nil {
		t.Fatal(err)
	}
	if sign != nil {
		sign(ctx, tgt, desc)
	}
	return desc
}

func signedBy(t testing.TB, kps ...*sign.Keypair) func(context.Context, oci.Target, ocispec.Descriptor) {
	return func(ctx context.Context, tgt oci.Target, subject ocispec.Descriptor) {
		for _, kp := range kps {
			if _, err := sign.SignArtifact(ctx, tgt, subject, kp); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// 实现规格 components §13.1 “verify” 的各条：有效、没有签名、别的钥匙、同一把钥匙的 attestation、
// names 不覆盖、只有回退标签的仓库。
func TestTrustVerifier(t *testing.T) {
	ctx := context.Background()
	release, other := testKeypair(t), testKeypair(t)
	trustAll := &trust.File{Version: 1, Signers: []trust.Signer{testSigner(t, "matrspace-release-2026", release)}}
	trustGPUOnly := &trust.File{Version: 1, Signers: []trust.Signer{testSigner(t, "matrspace-release-2026", release, "gpu")}}

	attestation := func(ctx context.Context, tgt oci.Target, subject ocispec.Descriptor) {
		if _, err := sign.SignArtifactWithOptions(ctx, tgt, subject, release, sign.Options{PredicateType: "https://spdx.dev/Document"}); err != nil {
			t.Fatal(err)
		}
	}
	endpoints := map[string]func(t *testing.T) oci.Endpoint{
		"layout":                  func(t *testing.T) oci.Endpoint { return ocitest.NewLayout(t) },
		"registry with referrers": func(t *testing.T) oci.Endpoint { return ocitest.NewRegistry(t, true).Endpoint(t, "matrspace") },
		"registry, fallback tag":  func(t *testing.T) oci.Endpoint { return ocitest.NewRegistry(t, false).Endpoint(t, "matrspace") },
	}
	cases := []struct {
		name   string
		sign   func(context.Context, oci.Target, ocispec.Descriptor)
		trust  *trust.File
		bundle string
		reason string // "" 表示验过
		match  string
	}{
		{name: "valid", sign: signedBy(t, release), trust: trustAll, bundle: "e2e-probe"},
		{name: "valid among others", sign: signedBy(t, other, release), trust: trustAll, bundle: "e2e-probe"},
		{name: "unsigned", trust: trustAll, bundle: "e2e-probe", reason: sigverify.ReasonSignatureUnavailable},
		{name: "other key", sign: signedBy(t, other), trust: trustAll, bundle: "e2e-probe", reason: sigverify.ReasonSignatureInvalid, match: "no trusted key verified"},
		{name: "attestation by the same key", sign: attestation, trust: trustAll, bundle: "e2e-probe", reason: sigverify.ReasonSignatureInvalid, match: "predicate type"},
		{name: "names do not cover the bundle", sign: signedBy(t, release), trust: trustGPUOnly, bundle: "e2e-probe", reason: sigverify.ReasonSignatureInvalid, match: "no trusted signer covers"},
		{name: "names cover the bundle", sign: signedBy(t, release), trust: trustGPUOnly, bundle: "gpu"},
	}
	for epName, newEP := range endpoints {
		t.Run(epName, func(t *testing.T) {
			for i, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					ep := newEP(t)
					// 每个用例一个 chart 版本，digest 互不相同，签名互不干扰。
					desc := signChart(t, ep, fmt.Sprintf("0.1.%d", i), c.sign)
					a, err := ResolveChart(ctx, ep, refOf(desc))
					if err != nil {
						t.Fatal(err)
					}
					err = NewTrustVerifier(staticTrust(c.trust, nil)).Verify(ctx, ep, testChartRepo, a.Manifest, c.bundle)
					if got := sigverify.Reason(err); got != c.reason {
						t.Fatalf("reason %q (error %v), want %q", got, err, c.reason)
					}
					if c.match != "" && !strings.Contains(err.Error(), c.match) {
						t.Fatalf("error %q, want it to contain %q", err, c.match)
					}
				})
			}
		})
	}
}

// 信任根的问题：没有或写错时报 SignatureInvalid 并写明原因；读不到时是传输错误，由调用方重试。
func TestTrustVerifierTrustProblems(t *testing.T) {
	ctx := context.Background()
	release := testKeypair(t)
	ep := ocitest.NewLayout(t)
	desc := signChart(t, ep, "0.1.0", signedBy(t, release))

	broken := &trust.File{Version: 1, Signers: []trust.Signer{testSigner(t, "matrspace-release-2026", release)}}
	broken.Signers[0].Fingerprint = "sha256:" + strings.Repeat("0", 64)
	unavailable := apierrors.NewServiceUnavailable("etcd")

	cases := []struct {
		name   string
		load   func(context.Context) (*trust.File, error)
		reason string
		is     error
	}{
		{"not configured", staticTrust(nil, trust.ErrNotConfigured), sigverify.ReasonSignatureInvalid, trust.ErrNotConfigured},
		{"invalid file from Load", staticTrust(nil, trust.ErrInvalid), sigverify.ReasonSignatureInvalid, trust.ErrInvalid},
		{"invalid file object", staticTrust(broken, nil), sigverify.ReasonSignatureInvalid, trust.ErrInvalid},
		{"apiserver unavailable", staticTrust(nil, unavailable), "", unavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := NewTrustVerifier(c.load).Verify(ctx, ep, testChartRepo, desc, "e2e-probe")
			if got := sigverify.Reason(err); got != c.reason {
				t.Fatalf("reason %q (error %v), want %q", got, err, c.reason)
			}
			if !errors.Is(err, c.is) {
				t.Fatalf("error %v does not wrap %v", err, c.is)
			}
		})
	}

	// 仓库在验签时不可达：不是“没有签名”，而是重试。
	reg := ocitest.NewRegistry(t, true)
	rep := reg.Endpoint(t, "matrspace")
	rdesc := signChart(t, rep, "0.1.0", signedBy(t, release))
	reg.Close()
	ok := &trust.File{Version: 1, Signers: []trust.Signer{testSigner(t, "matrspace-release-2026", release)}}
	err := NewTrustVerifier(staticTrust(ok, nil)).Verify(ctx, rep, testChartRepo, rdesc, "e2e-probe")
	if err == nil || sigverify.Reason(err) != "" {
		t.Fatalf("unreachable registry: reason %q, error %v; want a transport error", sigverify.Reason(err), err)
	}
}

// 引擎的完整输入一侧：从 Secret 读拉取来源与信任根，按 digest 取 manifest、验签，再取 chart 内容。
// 管理员改了 matr-trust，下一次验签就按新的来。
func TestRegistryFetchVerifyFromSecrets(t *testing.T) {
	ctx := context.Background()
	release, rotated := testKeypair(t), testKeypair(t)
	reg := ocitest.NewRegistry(t, false)
	desc := signChart(t, reg.Endpoint(t, "matrspace"), "0.1.0", signedBy(t, release))

	trustSecret := func(signers ...trust.Signer) *corev1.Secret {
		b, err := (&trust.File{Version: 1, Signers: signers}).Marshal()
		if err != nil {
			t.Fatal(err)
		}
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-system", Name: trust.SecretName}, Data: map[string][]byte{trust.SecretKey: b}}
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		registrySecret(map[string][]byte{"endpoint": []byte(reg.Host + "/matrspace"), "plainHTTP": []byte("true")}),
		trustSecret(testSigner(t, "matrspace-release-2026", release)),
	).Build()

	var cache EndpointCache
	verifier := NewTrustVerifier(func(ctx context.Context) (*trust.File, error) { return trust.Load(ctx, c, "matr-system") })
	run := func() error {
		cfg, err := LoadRegistry(ctx, c, "matr-system")
		if err != nil {
			return err
		}
		ep, err := cache.Endpoint(cfg)
		if err != nil {
			return err
		}
		a, err := ResolveChart(ctx, ep, refOf(desc))
		if err != nil {
			return err
		}
		if err := verifier.Verify(ctx, ep, a.Ref.Repository, a.Manifest, "e2e-probe"); err != nil {
			return err
		}
		_, err = a.FetchArchive(ctx)
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}

	// 换成另一把钥匙：原来的签名不再受信。
	if err := c.Update(ctx, trustSecret(testSigner(t, "matrspace-release-2027", rotated))); err != nil {
		t.Fatal(err)
	}
	if err := run(); sigverify.Reason(err) != sigverify.ReasonSignatureInvalid {
		t.Fatalf("after rotating the trust root: %v", err)
	}
	// 删掉信任根：SignatureInvalid，消息说明没有配置。
	if err := c.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-system", Name: trust.SecretName}}); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, trust.ErrNotConfigured) || sigverify.Reason(err) != sigverify.ReasonSignatureInvalid {
		t.Fatalf("without matr-trust: %v", err)
	}
	// 删掉拉取来源：RegistryNotConfigured，不到验签。
	if err := c.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-system", Name: RegistrySecretName}}); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, ErrRegistryNotConfigured) {
		t.Fatalf("without matr-registry: %v", err)
	}
}
