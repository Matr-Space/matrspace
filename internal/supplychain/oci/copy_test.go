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

package oci_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
)

const (
	testSigType  = "application/vnd.matrspace.test.signature.v1"
	testSBOMType = oci.ArtifactTypeSPDX
)

func ocitestManifestDesc() ocispec.Descriptor {
	return content.NewDescriptorFromBytes(ocispec.MediaTypeImageManifest, []byte("{}"))
}

// fixture 是验证 10 的源仓库在一个 layout 里的缩小版：扩展 0.6.0、0.6.1 与目录的两个制品，每个都有
// 一个“签名” referrer；0.6.1 另有一个 SBOM referrer，SBOM 又有自己的“签名”（referrer 的 referrer）。
type fixture struct {
	ep        oci.Endpoint
	artifacts map[string]ocispec.Descriptor // "<repo>:<tag>" → 描述符
	referrers map[digest.Digest][]digest.Digest
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := &fixture{ep: ocitest.NewLayout(t), artifacts: map[string]ocispec.Descriptor{}, referrers: map[digest.Digest][]digest.Digest{}}
	w, err := f.ep.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0.6.0", "0.6.1"} {
		d, err := ocitest.BuildExtension(ctx, w, ocitest.ExtensionOptions{Name: "widgets", Version: v})
		if err != nil {
			t.Fatal(err)
		}
		f.artifacts["ext/widgets:"+v] = d
	}
	c, err := f.ep.Repo("ext/catalog")
	if err != nil {
		t.Fatal(err)
	}
	idx, rev, err := ocitest.BuildCatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	f.artifacts["ext/catalog:index"], f.artifacts["ext/catalog:revocations"] = idx, rev
	for name, d := range f.artifacts {
		repo, _, _ := strings.Cut(name, ":")
		r, _ := f.ep.Repo(repo)
		f.attach(t, r, d, testSigType, "sig of "+name)
	}
	sbom := f.attach(t, w, f.artifacts["ext/widgets:0.6.1"], testSBOMType, `{"spdxVersion":"SPDX-2.3"}`)
	f.attach(t, w, sbom, testSigType, "sig of sbom")
	return f
}

func (f *fixture) attach(t *testing.T, target oci.Target, subject ocispec.Descriptor, artifactType, body string) ocispec.Descriptor {
	t.Helper()
	d, err := oci.PushArtifact(context.Background(), target, artifactType, []oci.Layer{{MediaType: artifactType, Data: []byte(body)}}, nil, &subject)
	if err != nil {
		t.Fatal(err)
	}
	f.referrers[subject.Digest] = append(f.referrers[subject.Digest], d.Digest)
	return d
}

// mirror 把 fixture 的两个仓库从 src 复制到 dst。
func (f *fixture) mirror(t *testing.T, src, dst oci.Endpoint, o oci.CopyOptions) []oci.MirrorReport {
	t.Helper()
	var out []oci.MirrorReport
	for _, repo := range []string{"ext/widgets", "ext/catalog"} {
		rep, err := oci.MirrorRepository(context.Background(), src, dst, repo, repo, nil, o)
		if err != nil {
			t.Fatalf("mirror %s: %v", repo, err)
		}
		out = append(out, rep)
	}
	return out
}

// check 核对 ep 里每个制品的 digest 不变，全部 referrer（含 referrer 的 referrer）都能找到。
func (f *fixture) check(t *testing.T, ep oci.Endpoint, wantSource string) {
	t.Helper()
	ctx := context.Background()
	for name, want := range f.artifacts {
		repo, tag, _ := strings.Cut(name, ":")
		got, err := ep.Resolve(ctx, repo, tag)
		if err != nil || got.Digest != want.Digest {
			t.Fatalf("%s in %s: %v %v (want %s)", name, ep, got.Digest, err, want.Digest)
		}
		f.checkReferrers(t, ep, repo, want, wantSource)
	}
}

func (f *fixture) checkReferrers(t *testing.T, ep oci.Endpoint, repo string, subject ocispec.Descriptor, wantSource string) {
	t.Helper()
	rr, err := ep.Discover(context.Background(), repo, subject)
	if err != nil {
		t.Fatalf("discover %s in %s: %v", subject.Digest, ep, err)
	}
	var got []digest.Digest
	for _, d := range rr.All() {
		got = append(got, d.Digest)
	}
	want := append([]digest.Digest(nil), f.referrers[subject.Digest]...)
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if !slices.Equal(got, want) {
		t.Fatalf("referrers of %s in %s = %v, want %v", subject.Digest, ep, got, want)
	}
	if len(want) > 0 && rr.Source() != wantSource {
		t.Fatalf("referrers of %s in %s found via %s, want %s", subject.Digest, ep, rr.Source(), wantSource)
	}
	for _, d := range rr.All() {
		// 签名的 referrer 也要在（SBOM 的签名）。
		f.checkReferrers(t, ep, repo, d, wantSource)
	}
}

// layout → 有 API 的仓库 → 没有 API 的仓库 → layout：每一站 digest 不变、referrer 齐全（验证 10 矩阵 ② 的缩小版）。
func TestCopyChainPreservesDigestsAndReferrers(t *testing.T) {
	f := newFixture(t)
	f.check(t, f.ep, "layout")

	withAPI := ocitest.NewRegistry(t, true).Endpoint(t, "mirror")
	reps := f.mirror(t, f.ep, withAPI, oci.CopyOptions{})
	for _, r := range reps {
		for _, a := range r.Artifacts {
			if a.TargetReferrersAPI == nil || !*a.TargetReferrersAPI {
				t.Fatalf("%s: target referrers API = %v, want true", a.Target, a.TargetReferrersAPI)
			}
		}
	}
	f.check(t, withAPI, "referrers-api")

	noAPI := ocitest.NewRegistry(t, false).Endpoint(t, "mirror")
	reps = f.mirror(t, withAPI, noAPI, oci.CopyOptions{})
	if *reps[0].Artifacts[0].TargetReferrersAPI {
		t.Fatal("registry without referrers API probed as having one")
	}
	f.check(t, noAPI, "fallback-tag")

	back := ocitest.NewLayout(t)
	reps = f.mirror(t, noAPI, back, oci.CopyOptions{})
	// 源里的回退标签不照搬（按目标的能力重新生成；layout 不需要）。
	if len(reps[0].SkippedTags) == 0 {
		t.Fatal("fallback tags of the source were not skipped")
	}
	for _, r := range reps {
		for tag := range r.Tags {
			if oci.FallbackTagRE.MatchString(tag) {
				t.Fatalf("fallback tag %s copied as a normal tag", tag)
			}
		}
	}
	f.check(t, back, "layout")
}

// 同一目标再复制一次不上传任何内容。
func TestCopyIsIdempotent(t *testing.T) {
	f := newFixture(t)
	reg := ocitest.NewRegistry(t, false)
	dst := reg.Endpoint(t, "m")
	first := f.mirror(t, f.ep, dst, oci.CopyOptions{})
	if first[0].Artifacts[0].Copied == 0 || first[0].Artifacts[0].BytesCopied == 0 {
		t.Fatalf("first copy copied nothing: %+v", first[0].Artifacts[0])
	}
	before := len(reg.Requests())
	// 新的端点实例（像另一次 matrctl 运行），探测结果不复用。
	second := f.mirror(t, f.ep, reg.Endpoint(t, "m"), oci.CopyOptions{})
	for _, r := range second {
		for _, a := range r.Artifacts {
			if a.Copied != 0 || a.BytesCopied != 0 {
				t.Fatalf("re-run copied %d nodes, %d bytes: %+v", a.Copied, a.BytesCopied, a)
			}
		}
	}
	for _, req := range reg.Requests()[before:] {
		if strings.Contains(req, "/blobs/uploads") {
			t.Fatalf("re-run uploaded a blob: %s", req)
		}
	}
	f.check(t, dst, "fallback-tag")
}

func TestCopyTagConflict(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	dst := ocitest.NewLayout(t)
	v060, v061 := f.artifacts["ext/widgets:0.6.0"], f.artifacts["ext/widgets:0.6.1"]
	if _, err := oci.CopyArtifact(ctx, f.ep, dst, "ext/widgets", "ext/widgets", v060, "stable", oci.CopyOptions{}); err != nil {
		t.Fatal(err)
	}
	// 同一 digest 再打同一标签不算冲突。
	if _, err := oci.CopyArtifact(ctx, f.ep, dst, "ext/widgets", "ext/widgets", v060, "stable", oci.CopyOptions{}); err != nil {
		t.Fatalf("same digest, same tag: %v", err)
	}
	_, err := oci.CopyArtifact(ctx, f.ep, dst, "ext/widgets", "ext/widgets", v061, "stable", oci.CopyOptions{})
	if !errors.Is(err, oci.ErrTagConflict) {
		t.Fatalf("tag conflict: %v", err)
	}
	if got, _ := dst.Resolve(ctx, "ext/widgets", "stable"); got.Digest != v060.Digest {
		t.Fatalf("conflicting copy moved the tag to %s", got.Digest)
	}
	if _, err := oci.CopyArtifact(ctx, f.ep, dst, "ext/widgets", "ext/widgets", v061, "stable", oci.CopyOptions{OverwriteTags: true}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if got, _ := dst.Resolve(ctx, "ext/widgets", "stable"); got.Digest != v061.Digest {
		t.Fatalf("overwrite left the tag at %s", got.Digest)
	}
}

// 没有 API 的目标里 referrer 已经在、但回退索引里没有它（经 Harbor 自带复制推过去的签名，验证 10 §5.9）：
// 再复制一次要把它补进回退索引。
func TestCopyReindexesExistingReferrer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	reg := ocitest.NewRegistry(t, false)
	dst := reg.Endpoint(t, "m")
	subject := f.artifacts["ext/catalog:index"]
	if _, err := oci.CopyArtifact(ctx, f.ep, dst, "ext/catalog", "ext/catalog", subject, "index", oci.CopyOptions{SkipReferrers: true}); err != nil {
		t.Fatal(err)
	}
	// 用“认为有 API”的仓库实例推 referrer：oras-go 不写回退索引，模拟别的工具推过去的签名。
	src, _ := f.ep.Repo("ext/catalog")
	rr, err := f.ep.Discover(ctx, "ext/catalog", subject)
	if err != nil || len(rr.All()) != 1 {
		t.Fatalf("fixture referrers: %v %v", rr.All(), err)
	}
	sig := rr.All()[0]
	b, err := content.FetchAll(ctx, src, sig)
	if err != nil {
		t.Fatal(err)
	}
	raw := ocitest.RawRemote(t, reg, "m/ext/catalog", true)
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, src, sig, &m); err != nil {
		t.Fatal(err)
	}
	for _, l := range append([]ocispec.Descriptor{m.Config}, m.Layers...) {
		if ok, _ := raw.Exists(ctx, l); ok {
			continue
		}
		lb, err := content.FetchAll(ctx, src, l)
		if err != nil {
			t.Fatal(err)
		}
		if err := raw.Push(ctx, l, bytes.NewReader(lb)); err != nil {
			t.Fatal(err)
		}
	}
	if err := raw.Push(ctx, sig, bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	if got, err := dst.Discover(ctx, "ext/catalog", subject); err != nil || len(got.All()) != 0 {
		t.Fatalf("precondition: referrer should be undiscoverable, got %v %v", got.All(), err)
	}

	if _, err := oci.CopyArtifact(ctx, f.ep, reg.Endpoint(t, "m"), "ext/catalog", "ext/catalog", subject, "index", oci.CopyOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Discover(ctx, "ext/catalog", subject)
	if err != nil || len(got.Fallback) != 1 || got.Fallback[0].Digest != sig.Digest {
		t.Fatalf("after re-copy: fallback %v, err %v", got.Fallback, err)
	}
}

func TestProbeReferrersAPI(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	subject := f.artifacts["ext/catalog:index"]
	for _, api := range []bool{true, false} {
		reg := ocitest.NewRegistry(t, api)
		if api {
			// 仓库还不存在（NAME_UNKNOWN）时不下结论，也不记下结果。
			if _, err := reg.Endpoint(t, "p").ProbeReferrersAPI(ctx, "ext/catalog", subject); err == nil {
				t.Fatal("probing a missing repository succeeded")
			}
		}
		ep := reg.Endpoint(t, "p")
		if _, err := oci.CopyArtifact(ctx, f.ep, ep, "ext/catalog", "ext/catalog", subject, "", oci.CopyOptions{SkipReferrers: true}); err != nil {
			t.Fatal(err)
		}
		got, err := ep.ProbeReferrersAPI(ctx, "ext/catalog", subject)
		if err != nil || got != api {
			t.Fatalf("api=%v: probe = %v, %v", api, got, err)
		}
	}
	lay := ocitest.NewLayout(t)
	if got, err := lay.ProbeReferrersAPI(ctx, "x", subject); err != nil || got {
		t.Fatalf("layout probe = %v %v", got, err)
	}
}

// 有 API 的仓库里另有一份回退索引（别的工具写的）：两条路都读，按 digest 合并。
func TestDiscoverMergesAPIAndFallback(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	reg := ocitest.NewRegistry(t, true)
	ep := reg.Endpoint(t, "d")
	subject := f.artifacts["ext/widgets:0.6.0"]
	if _, err := oci.CopyArtifact(ctx, f.ep, ep, "ext/widgets", "ext/widgets", subject, "0.6.0", oci.CopyOptions{}); err != nil {
		t.Fatal(err)
	}
	// 再用“没有 API”的实例推一个 referrer：它同时出现在 API 与回退索引里。
	raw := ocitest.RawRemote(t, reg, "d/ext/widgets", false)
	extra, err := oci.PushArtifact(ctx, raw, testSigType, []oci.Layer{{MediaType: testSigType, Data: []byte("extra")}}, nil, &subject)
	if err != nil {
		t.Fatal(err)
	}
	rr, err := ep.Discover(ctx, "ext/widgets", subject)
	if err != nil {
		t.Fatal(err)
	}
	if !rr.APIAvailable || len(rr.API) != 2 || len(rr.Fallback) != 1 || rr.Fallback[0].Digest != extra.Digest {
		t.Fatalf("report: api=%v %d fallback=%d", rr.APIAvailable, len(rr.API), len(rr.Fallback))
	}
	if len(rr.All()) != 2 || rr.Source() != "referrers-api+fallback-tag" {
		t.Fatalf("All()=%d Source()=%s", len(rr.All()), rr.Source())
	}
}

// 有 API 的仓库里 sha256-<hex> 只是普通标签，能推送的人都能写：坏的回退索引（超过上限、不是 JSON）只记进
// FallbackError，API 找到的 referrer 照样返回、复制照样进行。回退索引取的时候出了传输错误仍然报错（回退
// 索引里可能有 API 里没有的签名）；没有 API 的仓库里回退标签是唯一的来源，读不出来也报错。
func TestDiscoverBadFallbackIndex(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	subject := f.artifacts["ext/widgets:0.6.0"]
	tag := oci.FallbackTagFor(subject.Digest)
	var mode atomic.Value
	mode.Store("")
	// 按 mode 替仓库应答回退标签：garbage 是一段不是 JSON 的“index”，forbidden 是 403。
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/manifests/"+tag) {
				switch mode.Load() {
				case "garbage":
					body := []byte("not an index")
					w.Header().Set("Content-Type", ocispec.MediaTypeImageIndex)
					w.Header().Set("Docker-Content-Digest", digest.FromBytes(body).String())
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
					w.WriteHeader(http.StatusOK)
					if r.Method == http.MethodGet {
						_, _ = w.Write(body)
					}
					return
				case "forbidden":
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	// pushOversized 把回退标签指向一个超过 MaxMetadataBytes 的 index（推送时不经客户端的大小检查）。
	pushOversized := func(reg *ocitest.Registry) {
		t.Helper()
		raw := ocitest.RawRemote(t, reg, "d/ext/widgets", true)
		d, err := oci.PushIndex(ctx, raw, ocispec.Index{Annotations: map[string]string{"junk": strings.Repeat("x", oci.MaxMetadataBytes)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := raw.Tag(ctx, d, tag); err != nil {
			t.Fatal(err)
		}
	}

	reg := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, Wrap: wrap})
	ep := reg.Endpoint(t, "d")
	if _, err := oci.CopyArtifact(ctx, f.ep, ep, "ext/widgets", "ext/widgets", subject, "0.6.0", oci.CopyOptions{}); err != nil {
		t.Fatal(err)
	}
	pushOversized(reg)
	for _, c := range []struct {
		mode, match string
	}{{"", "exceeds"}, {"garbage", "decode"}} {
		mode.Store(c.mode)
		rr, err := ep.Discover(ctx, "ext/widgets", subject)
		if err != nil {
			t.Fatalf("%q: bad fallback index failed discovery although the API answered: %v", c.mode, err)
		}
		if !rr.APIAvailable || len(rr.API) != len(f.referrers[subject.Digest]) || len(rr.Fallback) != 0 || !strings.Contains(rr.FallbackError, c.match) {
			t.Fatalf("%q: report api=%v %d fallback=%d error=%q", c.mode, rr.APIAvailable, len(rr.API), len(rr.Fallback), rr.FallbackError)
		}
		dst := ocitest.NewLayout(t)
		if _, err := oci.CopyArtifact(ctx, ep, dst, "ext/widgets", "ext/widgets", subject, "", oci.CopyOptions{}); err != nil {
			t.Fatalf("%q: copy: %v", c.mode, err)
		}
		f.checkReferrers(t, dst, "ext/widgets", subject, "layout")
	}
	mode.Store("forbidden")
	if _, err := ep.Discover(ctx, "ext/widgets", subject); err == nil || !strings.Contains(err.Error(), "fallback tag") {
		t.Fatalf("transport error on the fallback tag was ignored: %v", err)
	}

	noAPIReg := ocitest.NewRegistry(t, false)
	noAPI := noAPIReg.Endpoint(t, "d")
	if _, err := oci.CopyArtifact(ctx, f.ep, noAPI, "ext/widgets", "ext/widgets", subject, "0.6.0", oci.CopyOptions{}); err != nil {
		t.Fatal(err)
	}
	pushOversized(noAPIReg)
	if _, err := noAPI.Discover(ctx, "ext/widgets", subject); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("bad fallback index without the API: %v", err)
	}
}

func TestDiscoverReportsUnreachableRegistry(t *testing.T) {
	reg := ocitest.NewRegistry(t, true)
	ep := reg.Endpoint(t, "x")
	reg.Close()
	if _, err := ep.Discover(context.Background(), "r", ocitestManifestDesc()); err == nil {
		t.Fatal("discover against a closed registry succeeded")
	}
}

func TestFetchJSONLimit(t *testing.T) {
	ctx := context.Background()
	ep := ocitest.NewLayout(t)
	r, _ := ep.Repo("x")
	d, err := oci.PushBlob(ctx, r, "application/json", []byte(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	if _, err := oci.FetchJSON(ctx, r, d, &v); err != nil || v["a"] != 1 {
		t.Fatalf("FetchJSON = %v %v", v, err)
	}
	big := d
	big.Size = oci.MaxMetadataBytes + 1
	if _, err := oci.FetchJSON(ctx, r, big, nil); err == nil || !strings.Contains(err.Error(), "metadata limit") {
		t.Fatalf("oversized descriptor: %v", err)
	}
}
