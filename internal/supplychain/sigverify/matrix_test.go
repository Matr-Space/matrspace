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
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

// world 是验证 10 的源仓库与信任根在测试里的复刻：
//   - ext/widgets:0.6.0 只有 pub1 的公钥签名；
//   - ext/widgets:0.6.1 有 pub1 的公钥签名，另有私有 CA 签发的代码签名证书（release@acme.example）的签名；
//   - ext/catalog 的 index 与 revocations 各有 pub1 的签名。
type world struct {
	src       oci.Endpoint
	pub1      *sign.Keypair
	pub2      *sign.Keypair
	pki       *testPKI
	artifacts map[string]ocispec.Descriptor // "<repo>:<tag>"
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	w := &world{src: ocitest.NewLayout(t), pub1: newKeypair(t), pub2: newKeypair(t), pki: newTestPKI(t), artifacts: map[string]ocispec.Descriptor{}}
	widgets, err := w.src.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0.6.0", "0.6.1"} {
		d, err := ocitest.BuildExtension(ctx, widgets, ocitest.ExtensionOptions{Name: "widgets", Version: v})
		if err != nil {
			t.Fatal(err)
		}
		w.artifacts["ext/widgets:"+v] = d
		if _, err := sign.SignArtifact(ctx, widgets, d, w.pub1); err != nil {
			t.Fatal(err)
		}
	}
	leaf := w.pki.leaves["codesign"]
	if _, err := sign.SignArtifactWithOptions(ctx, widgets, w.artifacts["ext/widgets:0.6.1"], leaf.kp, sign.Options{Certificate: leaf.cert.Raw}); err != nil {
		t.Fatal(err)
	}
	catalog, err := w.src.Repo("ext/catalog")
	if err != nil {
		t.Fatal(err)
	}
	idx, rev, err := ocitest.BuildCatalog(ctx, catalog)
	if err != nil {
		t.Fatal(err)
	}
	w.artifacts["ext/catalog:index"], w.artifacts["ext/catalog:revocations"] = idx, rev
	for _, d := range []ocispec.Descriptor{idx, rev} {
		if _, err := sign.SignArtifact(ctx, catalog, d, w.pub1); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *world) mirror(t *testing.T, src, dst oci.Endpoint) {
	t.Helper()
	for _, repo := range []string{"ext/widgets", "ext/catalog"} {
		if _, err := oci.MirrorRepository(context.Background(), src, dst, repo, repo, nil, oci.CopyOptions{}); err != nil {
			t.Fatalf("mirror %s from %s to %s: %v", repo, src, dst, err)
		}
	}
}

// 验证 10 的 trust/*.yaml。
func (w *world) materials() map[string]sigverify.Material {
	now := time.Now()
	ca := []sigverify.CertificateAuthority{{Root: w.pki.root.cert, Intermediates: []*x509.Certificate{w.pki.intermediate.cert}}}
	return map[string]sigverify.Material{
		"key-pub1":         {Keys: []sigverify.Key{{ID: "pub1", PublicKey: w.pub1.Public()}}},
		"key-pub2":         {Keys: []sigverify.Key{{ID: "pub2", PublicKey: w.pub2.Public()}}},
		"key-pub2-pub1":    {Keys: []sigverify.Key{{ID: "pub2", PublicKey: w.pub2.Public()}, {ID: "pub1", PublicKey: w.pub1.Public()}}},
		"key-pub1-expired": {Keys: []sigverify.Key{{ID: "pub1", PublicKey: w.pub1.Public(), NotAfter: now.Add(-40 * 24 * time.Hour)}}},
		"key-pub1-window":  {Keys: []sigverify.Key{{ID: "pub1", PublicKey: w.pub1.Public(), NotBefore: now.Add(-365 * 24 * time.Hour), NotAfter: now.Add(365 * 24 * time.Hour)}}},
		"ca":               {CertificateAuthorities: ca, Identities: []sigverify.Identity{{SAN: "release@acme.example"}}},
		"ca-wrongid":       {CertificateAuthorities: ca, Identities: []sigverify.Identity{{SAN: "someone-else@acme.example"}}},
	}
}

// matrixCase 是验证 10 §5.3 的一个离线验签用例。
type matrixCase struct {
	trust    string
	ref      string // "<repo>:<tag>"
	time     sigverify.TimePolicy
	pass     bool
	errMatch string // 失败时错误里应有的片段（说明是哪一条规则拒绝的）
	key      string // 通过时应由哪把钥匙验过（公钥型）
}

// 验证 10 §5.3 的 12 个用例，期望与报告的“结果”一列相同。
var matrixCases = []matrixCase{
	{trust: "key-pub1", ref: "ext/widgets:0.6.0", pass: true, key: "pub1"},
	{trust: "key-pub1", ref: "ext/widgets:0.6.1", pass: true, key: "pub1"},
	{trust: "key-pub2-pub1", ref: "ext/widgets:0.6.0", pass: true, key: "pub1"},
	{trust: "key-pub2", ref: "ext/widgets:0.6.0", errMatch: "no trusted key verified the signature"},
	{trust: "key-pub1-expired", ref: "ext/widgets:0.6.0", errMatch: "validity window"},
	{trust: "key-pub1-expired", ref: "ext/widgets:0.6.0", time: sigverify.NoObserverTimestamps, pass: true, key: "pub1"},
	{trust: "key-pub1-window", ref: "ext/widgets:0.6.0", pass: true, key: "pub1"},
	{trust: "ca", ref: "ext/widgets:0.6.1", pass: true},
	{trust: "ca", ref: "ext/widgets:0.6.0", errMatch: "no key is trusted"},
	{trust: "ca-wrongid", ref: "ext/widgets:0.6.1", errMatch: "identity mismatch"},
	{trust: "key-pub1", ref: "ext/catalog:index", pass: true, key: "pub1"},
	{trust: "key-pub1", ref: "ext/catalog:revocations", pass: true, key: "pub1"},
}

// noNetwork 让默认 HTTP 传输在测试期间一律失败：验签只能访问端点自己的客户端连着的仓库，
// sigstore-go 不得去取 TUF 根、透明日志或时间戳（“断网验签”，验证 10 ③）。
func noNetwork(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected network access during offline verification: %s %s", r.Method, r.URL)
		return nil, errors.New("network disabled in test")
	})
	t.Cleanup(func() { http.DefaultTransport = old })
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// 每个位置（源 layout → 有 Referrers API 的仓库 → 只有回退标签的仓库 → layout，再从磁盘重新打开）
// 跑同样 12 个用例，期望都与验证 10 §5.3 相同（报告第 5.1 节 ③ 一列的缩小版）。
func TestValidation10OfflineMatrix(t *testing.T) {
	if len(matrixCases) != 12 {
		t.Fatalf("%d cases, validation 10 §5.3 has 12", len(matrixCases))
	}
	w := newWorld(t)
	withAPI := ocitest.NewRegistry(t, true).Endpoint(t, "mirror")
	w.mirror(t, w.src, withAPI)
	noAPI := ocitest.NewRegistry(t, false).Endpoint(t, "mirror")
	w.mirror(t, withAPI, noAPI)
	back := ocitest.NewLayout(t)
	w.mirror(t, noAPI, back)
	// 再按离线包的用法从磁盘重新打开（另一个进程看到的就是这样）：标签与 referrer 只能来自 index.json。
	reopened, err := oci.ParseEndpoint(oci.LayoutScheme+back.Layout, oci.EndpointOptions{})
	if err != nil {
		t.Fatal(err)
	}

	locations := []struct {
		name   string
		ep     oci.Endpoint
		source string
	}{
		{"source-layout", w.src, "layout"},
		{"registry-with-referrers-api", withAPI, "referrers-api"},
		{"registry-fallback-tags", noAPI, "fallback-tag"},
		{"mirrored-layout", back, "layout"},
		{"mirrored-layout-reopened", reopened, "layout"},
	}
	materials := w.materials()
	noNetwork(t)
	ctx := context.Background()
	for _, loc := range locations {
		for _, c := range matrixCases {
			name := loc.name + "/" + c.trust + "/" + c.ref
			if c.time == sigverify.NoObserverTimestamps {
				name += "/no-observer-timestamps"
			}
			t.Run(name, func(t *testing.T) {
				repo, tag, _ := strings.Cut(c.ref, ":")
				subject, err := loc.ep.Resolve(ctx, repo, tag)
				if err != nil {
					t.Fatal(err)
				}
				if subject.Digest != w.artifacts[c.ref].Digest {
					t.Fatalf("digest changed in %s: %s, want %s", loc.name, subject.Digest, w.artifacts[c.ref].Digest)
				}
				res, err := sigverify.VerifySubject(ctx, loc.ep, repo, subject, materials[c.trust], sigverify.Options{Time: c.time})
				if res.Source != loc.source {
					t.Errorf("signatures found via %q, want %q", res.Source, loc.source)
				}
				if c.pass {
					if err != nil || !res.Verified {
						t.Fatalf("want pass, got %v (%+v)", err, res.Bundles)
					}
					if c.key != "" && !anyBundle(res, func(b sigverify.BundleResult) bool { return b.Verified && b.Key == c.key }) {
						t.Fatalf("no bundle verified by key %s: %+v", c.key, res.Bundles)
					}
					return
				}
				if err == nil || res.Verified {
					t.Fatalf("want fail, got pass (%+v)", res.Bundles)
				}
				if !errors.Is(err, sigverify.ErrSignatureInvalid) || sigverify.Reason(err) != sigverify.ReasonSignatureInvalid {
					t.Fatalf("want %s, got %v", sigverify.ReasonSignatureInvalid, err)
				}
				if !strings.Contains(err.Error(), c.errMatch) {
					t.Fatalf("error %q does not mention %q", err, c.errMatch)
				}
			})
		}
	}
}

func anyBundle(r sigverify.Result, f func(sigverify.BundleResult) bool) bool {
	for _, b := range r.Bundles {
		if f(b) {
			return true
		}
	}
	return false
}
