//go:build integration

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

package supplychain

import (
	"context"
	"encoding/json"
	"sort"
	"testing"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/mirror"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

// packageSources 返回夹具版本的每个离线包目录，按包名排序（基础包在前）。
func packageSources(t testing.TB, r *manifesttest.Release) []oci.Endpoint {
	t.Helper()
	var names []string
	for n := range r.Dirs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []oci.Endpoint
	for _, n := range names {
		out = append(out, r.Endpoint(t, n))
	}
	return out
}

func dump(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// pushRelease 把夹具版本的全部包推进仓库（matr-import 的身份，install.sh 第 5 步的同一条代码路径），核对报告。
func pushRelease(t testing.TB, reg *testRegistry, r *manifesttest.Release) *mirror.PushReport {
	t.Helper()
	all := mirror.Selection{Mode: mirror.ScopeAll}
	rep, err := mirror.Push(context.Background(), packageSources(t, r), reg.endpoint(t, reg.importer),
		mirror.PushOptions{Packages: all, Roots: r.Roots})
	if err != nil {
		t.Fatalf("mirror push to %s: %v\n%s", reg.kind, err, dump(rep))
	}
	if !rep.OK || rep.ManifestDigest != r.Descriptor.Digest || len(rep.Artifacts) != len(r.Manifest.Artifacts) ||
		rep.Verify == nil || !rep.Verify.OK || rep.Verify.Mode != "shallow" {
		t.Fatalf("mirror push to %s: report:\n%s", reg.kind, dump(rep))
	}
	for _, a := range rep.Artifacts {
		// 每个制品至少带发版钥匙的签名；没有 Referrers API 的仓库里 referrer 经回退标签索引（验证 10 §5.2）。
		if a.ReferrersCopied == 0 || a.TargetReferrersAPI == nil || *a.TargetReferrersAPI != reg.referrersAPI ||
			a.FallbackTagWritten == reg.referrersAPI {
			t.Fatalf("mirror push to %s: artifact %s: %+v", reg.kind, a.Name, a)
		}
	}
	return rep
}

// verifyRelease 以 a 的身份深度核对仓库里的版本：全部包、每个制品的 digest 重算、发版钥匙的签名、SBOM、系统镜像包与
// 离线软件源的元数据（matrctl mirror verify 的默认形态，出口标准第 5 条）。
func verifyRelease(t testing.TB, reg *testRegistry, a account, r *manifesttest.Release) *mirror.VerifyReport {
	t.Helper()
	vr, err := mirror.Verify(context.Background(), reg.endpoint(t, a), mirror.VerifyOptions{
		Version: r.Manifest.Version, Packages: mirror.Selection{Mode: mirror.ScopeAll}, StrictTags: true, Roots: r.Roots})
	if err != nil {
		t.Fatalf("deep verify on %s as %s: %v\n%s", reg.kind, a.user, err, dump(vr))
	}
	wantSource := "referrers-api"
	if !reg.referrersAPI {
		wantSource = "fallback-tag"
	}
	if !vr.OK || vr.Mode != "deep" || vr.Failed != 0 || vr.Warnings != 0 || len(vr.Packages) != len(r.Manifest.Packages) ||
		len(vr.Artifacts) != len(r.Manifest.Artifacts) {
		t.Fatalf("deep verify on %s: report:\n%s", reg.kind, dump(vr))
	}
	var hashed int64
	for _, ar := range vr.Artifacts {
		// 同一个 blob 只重算一次（系统镜像包的子项已随各个镜像核对过），所以按制品看 BytesHashed 可以是 0，只看总数。
		hashed += ar.BytesHashed
		if !ar.Verified || ar.SignatureSource != wantSource || len(ar.SignedBy) != 1 || ar.SignedBy[0] != manifesttest.ReleaseKeyID {
			t.Fatalf("deep verify on %s: artifact %s: %s", reg.kind, ar.Name, dump(ar))
		}
		for _, s := range ar.SBOMs {
			if !s.Found {
				t.Fatalf("deep verify on %s: artifact %s: SBOM %s not found", reg.kind, ar.Name, s.Digest)
			}
		}
	}
	if hashed == 0 {
		t.Fatalf("deep verify on %s hashed no bytes:\n%s", reg.kind, dump(vr))
	}
	return vr
}

// TestMirrorPushVerify：一个完整的小版本（基础包与两个离线软件源包，含 docker schema 2 的上游镜像、系统镜像包 index、
// SBOM 与签名）经 mirror push 推进真实的 zot 与 distribution，再深度核对（实现规格 supplychain §17.2 第 2 条）。zot 上
// 签名经 Referrers API 找到，distribution 上经回退标签找到。重复推送不再上传任何字节。
func TestMirrorPushVerify(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	for _, start := range []func(testing.TB) *testRegistry{
		func(t testing.TB) *testRegistry { return startZot(t, zotOptions{purpose: "mirror-zot"}) },
		func(t testing.TB) *testRegistry { return startDistribution(t, "mirror-dist") },
	} {
		reg := start(t)
		t.Run(reg.kind, func(t *testing.T) {
			r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
			pushRelease(t, reg, r)
			// zot 上用只读的 matr-reader 核对：主机 agent 与安装后的浅层核对就是这个身份。
			verifyRelease(t, reg, reg.reader, r)

			again, err := mirror.Push(context.Background(), packageSources(t, r), reg.endpoint(t, reg.importer),
				mirror.PushOptions{Packages: mirror.Selection{Mode: mirror.ScopeAll}, Roots: r.Roots})
			if err != nil || !again.OK {
				t.Fatalf("second push to %s: %v\n%s", reg.kind, err, dump(again))
			}
			if again.BytesUploaded != 0 {
				t.Fatalf("second push to %s uploaded %d bytes", reg.kind, again.BytesUploaded)
			}

			// 仓库作为源：从这个仓库再推到一个 OCI layout（matrctl mirror push --from <仓库>），layout 里同样深度核对通过。
			layout := ocitest.NewLayout(t)
			if rep, err := mirror.Push(context.Background(), []oci.Endpoint{reg.endpoint(t, reg.reader)}, layout,
				mirror.PushOptions{Roots: r.Roots}); err != nil || len(rep.Packages) != len(r.Manifest.Packages) {
				t.Fatalf("push from %s to a layout: %v\n%s", reg.kind, err, dump(rep))
			}
			if vr, err := mirror.Verify(context.Background(), layout, mirror.VerifyOptions{Roots: r.Roots}); err != nil {
				t.Fatalf("verify the layout pulled from %s: %v\n%s", reg.kind, err, dump(vr))
			}
		})
	}
}

// TestExtMirrorChain：验证 10 的样例扩展（顶层 index 加五个子项）在 zot 上用平台的 Go 签名器签名（matrctl ext publish
// 的路径），经 ext mirror 的最小形态（oci.MirrorRepository）zot → distribution → zot 往返（实现规格 §17.2 第 2 条）。
// 每一跳顶层 digest 不变、子项都在、签名按目标的能力存放（API 或回退标签）且验签通过。
func TestExtMirrorChain(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	ctx := context.Background()
	zot := startZot(t, zotOptions{purpose: "extmirror-zot"})
	dist := startDistribution(t, "extmirror-dist")
	kp := manifesttest.NewKeypair(t)
	mat := sigverify.KeyMaterial(kp.Public())

	src := zot.endpoint(t, zot.importer)
	repo, err := src.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	top, err := ocitest.BuildExtension(ctx, repo, ocitest.ExtensionOptions{Name: "widgets", Version: "0.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	// 先探测 Referrers API，再重新打开仓库：没有 API 的仓库由 oras-go 维护回退标签（sign.SignArtifact 的约定）。
	if ok, err := src.ProbeReferrersAPI(ctx, "ext/widgets", top); err != nil || !ok {
		t.Fatalf("zot referrers API probe: %v %v", ok, err)
	}
	if repo, err = src.Repo("ext/widgets"); err != nil {
		t.Fatal(err)
	}
	if _, err := sign.SignArtifact(ctx, repo, top, kp); err != nil {
		t.Fatal(err)
	}

	hops := []struct {
		reg        *testRegistry
		repo       string
		wantSource string
	}{
		{zot, "ext/widgets", "referrers-api"},
		{dist, "ext/widgets", "fallback-tag"},
		{zot, "ext/widgets-back", "referrers-api"},
	}
	for i, h := range hops {
		ep := h.reg.endpoint(t, h.reg.importer)
		if i > 0 {
			prev := hops[i-1]
			rep, err := oci.MirrorRepository(ctx, prev.reg.endpoint(t, prev.reg.importer), ep, prev.repo, h.repo, nil, oci.CopyOptions{})
			if err != nil {
				t.Fatalf("ext mirror %s → %s: %v\n%s", prev.reg.kind, h.reg.kind, err, dump(rep))
			}
			// 源里的回退标签不当作普通标签复制，按目标的能力重新生成（验证 10 §5.5）。
			if d, ok := rep.Tags["0.6.0"]; !ok || d != top.Digest || len(rep.Tags) != 1 {
				t.Fatalf("ext mirror %s → %s copied tags %v (skipped %v), want only 0.6.0 → %s", prev.reg.kind, h.reg.kind, rep.Tags, rep.SkippedTags, top.Digest)
			}
		}
		got, err := ep.Resolve(ctx, h.repo, "0.6.0")
		if err != nil || got.Digest != top.Digest {
			t.Fatalf("hop %d (%s %s): 0.6.0 resolves to %v (%v), want %s", i, h.reg.kind, h.repo, got.Digest, err, top.Digest)
		}
		r, err := ep.Repo(h.repo)
		if err != nil {
			t.Fatal(err)
		}
		var idx ocispec.Index
		if _, err := oci.FetchJSON(ctx, r, got, &idx); err != nil {
			t.Fatal(err)
		}
		if idx.ArtifactType != oci.ArtifactTypeExtension || len(idx.Manifests) != 5 {
			t.Fatalf("hop %d (%s): index artifactType %q with %d children", i, h.reg.kind, idx.ArtifactType, len(idx.Manifests))
		}
		for _, child := range idx.Manifests {
			if _, err := content.FetchAll(ctx, r, child); err != nil {
				t.Fatalf("hop %d (%s): child %s (%s): %v", i, h.reg.kind, child.Digest, child.Annotations[oci.AnnotationPart], err)
			}
		}
		res, err := sigverify.VerifySubject(ctx, ep, h.repo, got, mat, sigverify.Options{})
		if err != nil || !res.Verified || res.Source != h.wantSource {
			t.Fatalf("hop %d (%s): signature: %v\n%s", i, h.reg.kind, err, dump(res))
		}
	}
}
