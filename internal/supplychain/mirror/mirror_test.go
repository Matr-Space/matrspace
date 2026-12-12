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

package mirror_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/mirror"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

// sources 返回版本的每个包目录，按包名排序（基础包在前）。
func sources(t *testing.T, r *manifesttest.Release) []oci.Endpoint {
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

func layoutTarget(t *testing.T) oci.Endpoint {
	t.Helper()
	ep, err := oci.ParseEndpoint(oci.LayoutScheme+filepath.Join(t.TempDir(), "mirror"), oci.EndpointOptions{CreateLayout: true})
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

func TestPushAndVerify(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	all := mirror.Selection{Mode: mirror.ScopeAll}
	targets := []struct {
		name     string
		ep       oci.Endpoint
		fallback bool
	}{
		{"registry with referrers API", ocitest.NewRegistry(t, true).Endpoint(t, "mirror"), false},
		{"registry without referrers API", ocitest.NewRegistry(t, false).Endpoint(t, "mirror"), true},
		{"OCI layout", layoutTarget(t), false},
	}
	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := mirror.Push(ctx, sources(t, r), tc.ep, mirror.PushOptions{Packages: all, Roots: r.Roots})
			if err != nil {
				t.Fatalf("push: %v\n%s", err, dump(rep))
			}
			if !rep.OK || rep.Version != "v0.3.0" || rep.ManifestDigest != r.Descriptor.Digest || len(rep.Artifacts) != len(r.Manifest.Artifacts) {
				t.Fatalf("report: %s", dump(rep))
			}
			if rep.Manifest == nil || rep.Manifest.ReferrersCopied == 0 || rep.Verify == nil || !rep.Verify.OK || rep.Verify.Mode != "shallow" {
				t.Fatalf("manifest copy or post-push verify: %s", dump(rep))
			}
			for _, a := range rep.Artifacts {
				if a.ReferrersCopied == 0 || a.FallbackTagWritten != tc.fallback || a.BytesUploaded == 0 && a.NodesCopied == 0 {
					t.Fatalf("artifact %s: %+v", a.Name, a)
				}
			}
			// 深度核对目标：全部包、全部制品、签名、SBOM。
			vr, err := mirror.Verify(ctx, tc.ep, mirror.VerifyOptions{Version: "v0.3.0", Packages: all, Roots: r.Roots})
			if err != nil {
				t.Fatalf("verify: %v\n%s", err, dump(vr))
			}
			if !vr.OK || vr.Failed != 0 || vr.Warnings != 0 || len(vr.Packages) != 3 || len(vr.RootFingerprints) != 1 {
				t.Fatalf("verify report: %s", dump(vr))
			}
			for _, a := range vr.Artifacts {
				if len(a.SignedBy) != 1 || a.SignedBy[0] != manifesttest.ReleaseKeyID {
					t.Fatalf("%s signed by %v", a.Name, a.SignedBy)
				}
			}
			// 重复运行不重传任何内容。
			again, err := mirror.Push(ctx, sources(t, r), tc.ep, mirror.PushOptions{Packages: all, Roots: r.Roots})
			if err != nil {
				t.Fatal(err)
			}
			if again.BytesUploaded != 0 {
				t.Fatalf("second push uploaded %d bytes", again.BytesUploaded)
			}
		})
	}

	// 仓库到仓库：从上面的仓库再推到另一个没有 API 的仓库。
	src := ocitest.NewRegistry(t, true).Endpoint(t, "matrspace")
	if _, err := mirror.Push(ctx, sources(t, r), src, mirror.PushOptions{Packages: all, Roots: r.Roots}); err != nil {
		t.Fatal(err)
	}
	dst := ocitest.NewRegistry(t, false).Endpoint(t, "mirror")
	if rep, err := mirror.Push(ctx, []oci.Endpoint{src}, dst, mirror.PushOptions{Roots: r.Roots}); err != nil || len(rep.Packages) != 3 {
		t.Fatalf("registry to registry: %v\n%s", err, dump(rep))
	}
	if _, err := mirror.Verify(ctx, dst, mirror.VerifyOptions{Roots: r.Roots}); err != nil {
		t.Fatal(err)
	}
}

func TestPushScope(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	base := r.Endpoint(t, r.BasePackage())
	rocky := manifest.PackageName(manifest.CategoryOSRepo, "rocky9.7", "v0.3.0", "amd64")

	// 只有基础包：present 只推基础包；all 在复制之前就报缺。
	reg := ocitest.NewRegistry(t, true)
	dst := reg.Endpoint(t, "matrspace")
	rep, err := mirror.Push(ctx, []oci.Endpoint{base}, dst, mirror.PushOptions{Roots: r.Roots})
	if err != nil || len(rep.Packages) != 1 || rep.Packages[0] != r.BasePackage() {
		t.Fatalf("present: %v\n%s", err, dump(rep))
	}
	before := len(reg.Requests())
	_, err = mirror.Push(ctx, []oci.Endpoint{base}, dst, mirror.PushOptions{Packages: mirror.Selection{Mode: mirror.ScopeAll}, Roots: r.Roots})
	if !errors.Is(err, mirror.ErrIncomplete) {
		t.Fatalf("all with a missing package: %v", err)
	}
	for _, req := range reg.Requests()[before:] {
		if !strings.HasPrefix(req, "GET ") && !strings.HasPrefix(req, "HEAD ") {
			t.Fatalf("wrote to the target before failing: %s", req)
		}
	}
	// 之后单独导入一个离线软件源包（总体设计 4.10“再用 matrctl 把对应的软件源包导入仓库”）。
	rep, err = mirror.Push(ctx, []oci.Endpoint{r.Endpoint(t, rocky)}, dst, mirror.PushOptions{Roots: r.Roots})
	if err != nil || len(rep.Packages) != 1 || rep.Packages[0] != rocky {
		t.Fatalf("osrepo import: %v\n%s", err, dump(rep))
	}
	vr, err := mirror.Verify(ctx, dst, mirror.VerifyOptions{Packages: mirror.Selection{Mode: mirror.ScopePresent}, Roots: r.Roots})
	if err != nil || len(vr.Packages) != 2 {
		t.Fatalf("verify present: %v\n%s", err, dump(vr))
	}
	// 点名不存在的包。
	if _, err := mirror.Push(ctx, []oci.Endpoint{base}, dst, mirror.PushOptions{Packages: mirror.Selection{Mode: mirror.ScopeList, Names: []string{"matrspace-gpu-v0.3.0-amd64"}}, Roots: r.Roots}); !errors.Is(err, mirror.ErrUnknownPackage) {
		t.Fatalf("unknown package: %v", err)
	}
}

func TestPushCommitOrdering(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	// 目标仓库拒绝 host/osrepo 的 manifest：那两个制品复制失败。
	reg := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, Wrap: func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodPut && strings.HasPrefix(req.URL.Path, "/v2/mirror/host/osrepo/manifests/") {
				http.Error(w, "injected failure", http.StatusInternalServerError)
				return
			}
			h.ServeHTTP(w, req)
		})
	}})
	dst, err := oci.NewRegistry(reg.Host, "mirror", oci.EndpointOptions{PlainHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := mirror.Push(ctx, sources(t, r), dst, mirror.PushOptions{Packages: mirror.Selection{Mode: mirror.ScopeAll}, Roots: r.Roots})
	if !errors.Is(err, mirror.ErrPushFailed) || rep.Failed != 2 || rep.Manifest != nil || rep.OK {
		t.Fatalf("push: %v\n%s", err, dump(rep))
	}
	for _, a := range rep.Artifacts {
		if strings.HasPrefix(a.Name, "osrepo/") != (a.Error != "") {
			t.Fatalf("artifact %s: %+v", a.Name, a)
		}
		if a.Error != "" && a.Reason != mirror.ReasonUnreachable {
			t.Fatalf("a 500 is an environment problem, got %s", a.Reason)
		}
	}
	if !rep.Environmental() {
		t.Fatal("report does not flag the environment problem")
	}
	// 清单没有复制：目标里没有这个版本，核对报清单缺失，不会把半套内容当作完整的版本。
	if vs, err := manifest.Versions(ctx, dst); err != nil || len(vs) != 0 {
		t.Fatalf("versions in the target: %v %v", vs, err)
	}
	vr, err := mirror.Verify(ctx, dst, mirror.VerifyOptions{Version: "v0.3.0", Roots: r.Roots})
	if !errors.Is(err, mirror.ErrNoManifest) || vr.OK || vr.Problems[0].Reason != mirror.ReasonMissing {
		t.Fatalf("verify: %v\n%s", err, dump(vr))
	}
}

func TestPushManifestChecks(t *testing.T) {
	ctx := context.Background()
	keys := manifesttest.NewKeys(t)
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{"rocky9.7"}})

	t.Run("different builds", func(t *testing.T) {
		other := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{"rocky9.7"},
			Mutate: func(m *manifest.Manifest) { m.Commit = strings.Repeat("f", 40) }})
		rocky := manifest.PackageName(manifest.CategoryOSRepo, "rocky9.7", "v0.3.0", "amd64")
		_, err := mirror.Push(ctx, []oci.Endpoint{r.Endpoint(t, r.BasePackage()), other.Endpoint(t, rocky)}, layoutTarget(t), mirror.PushOptions{Roots: r.Roots})
		if !errors.Is(err, mirror.ErrDifferentBuilds) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("untrusted root", func(t *testing.T) {
		wrong := []trust.PublicKey{manifesttest.TrustKey(t, "other", manifesttest.NewKeypair(t))}
		rep, err := mirror.Push(ctx, sources(t, r), layoutTarget(t), mirror.PushOptions{Roots: wrong})
		if err == nil || mirror.Reason(err) != mirror.ReasonSignatureInvalid || len(rep.Problems) != 1 {
			t.Fatalf("err = %v\n%s", err, dump(rep))
		}
	})
	t.Run("no manifest", func(t *testing.T) {
		if _, err := mirror.Push(ctx, []oci.Endpoint{layoutTarget(t)}, layoutTarget(t), mirror.PushOptions{Roots: r.Roots}); !errors.Is(err, mirror.ErrNoManifest) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("version selection", func(t *testing.T) {
		older := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{}, Version: "v0.3.0-rc.1"})
		src := ocitest.NewRegistry(t, true).Endpoint(t, "matrspace")
		for _, rel := range []*manifesttest.Release{r, older} {
			if _, err := mirror.Push(ctx, sources(t, rel), src, mirror.PushOptions{Roots: r.Roots}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := mirror.Push(ctx, []oci.Endpoint{src}, layoutTarget(t), mirror.PushOptions{Roots: r.Roots}); !errors.Is(err, mirror.ErrVersionAmbiguous) {
			t.Fatalf("two versions: %v", err)
		}
		if _, err := mirror.Verify(ctx, src, mirror.VerifyOptions{Roots: r.Roots}); !errors.Is(err, mirror.ErrVersionAmbiguous) {
			t.Fatalf("verify two versions: %v", err)
		}
		// 旧版本照样可以搬运（mirror 不做防降级检查）。
		dst := layoutTarget(t)
		rep, err := mirror.Push(ctx, []oci.Endpoint{src}, dst, mirror.PushOptions{Version: "v0.3.0-rc.1", Roots: r.Roots})
		if err != nil || rep.Version != "v0.3.0-rc.1" {
			t.Fatalf("explicit version: %v\n%s", err, dump(rep))
		}
		if _, err := mirror.Verify(ctx, src, mirror.VerifyOptions{Version: "v0.3.0", ManifestDigest: older.Descriptor.Digest, Roots: r.Roots}); !errors.Is(err, manifest.ErrVersionMismatch) {
			t.Fatalf("digest of another version: %v", err)
		}
	})
	t.Run("tag conflict", func(t *testing.T) {
		dst := layoutTarget(t)
		repo, err := dst.Repo("tools/zot")
		if err != nil {
			t.Fatal(err)
		}
		d, err := oci.PushArtifact(ctx, repo, oci.ArtifactTypeTool, []oci.Layer{{MediaType: oci.MediaTypeHostFileGzip, Data: []byte("other")}}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Tag(ctx, d, manifesttest.ZotVersion+"-amd64"); err != nil {
			t.Fatal(err)
		}
		rep, err := mirror.Push(ctx, sources(t, r), dst, mirror.PushOptions{Roots: r.Roots})
		if !errors.Is(err, mirror.ErrPushFailed) || rep.Failed != 1 {
			t.Fatalf("conflict: %v\n%s", err, dump(rep))
		}
		for _, a := range rep.Artifacts {
			if a.Name == "tool/zot" && a.Reason != mirror.ReasonTagConflict {
				t.Fatalf("zot: %+v", a)
			}
		}
		if _, err := mirror.Push(ctx, sources(t, r), dst, mirror.PushOptions{Roots: r.Roots, OverwriteTags: true}); err != nil {
			t.Fatalf("overwrite: %v", err)
		}
	})
}

// tamper 构造一个版本，把全部包推进一个 layout，再交给 mutate 改动，返回 layout 端点。
func tamperedLayout(t *testing.T, o manifesttest.Options, mutate func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release)) (oci.Endpoint, *manifesttest.Release) {
	t.Helper()
	r := manifesttest.Build(t, t.TempDir(), o)
	ep := layoutTarget(t)
	// 推送时也认发版钥匙，这样“清单不是根签的”这一例也能先把内容搬进 layout；核对时只用根。
	roots := append([]trust.PublicKey{manifesttest.TrustKey(t, "release-as-root", r.Keys.Release)}, r.Roots...)
	if _, err := mirror.Push(context.Background(), sources(t, r), ep, mirror.PushOptions{Roots: roots, SkipVerify: true}); err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(t, ep, r)
	}
	// 重新打开，丢掉 oras-go 在内存里的索引。
	again, err := oci.NewLayout(ep.Layout, false)
	if err != nil {
		t.Fatal(err)
	}
	return again, r
}

func TestVerifyTamper(t *testing.T) {
	ctx := context.Background()
	keys := manifesttest.NewKeys(t)
	stranger := manifesttest.NewKeypair(t)
	type result struct {
		artifact string // 出问题的制品；空表示问题在版本层面
		reason   string
	}
	cases := []struct {
		name    string
		opts    manifesttest.Options
		mutate  func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release)
		verify  mirror.VerifyOptions
		deep    *result // 深度核对的结果；nil 表示通过
		shallow *result // 浅层核对的结果；nil 表示通过
		warn    bool
	}{
		{name: "flipped byte in a layer", mutate: func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release) {
			flipLayer(t, ep, r, "host-binaries/"+manifesttest.Kubernetes)
		}, deep: &result{"host-binaries/" + manifesttest.Kubernetes, mirror.ReasonDigestMismatch}},
		{name: "deleted SBOM referrer", mutate: func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release) {
			a, _ := r.Manifest.FindArtifact("tool/zot")
			dropFromLayout(t, ep.Layout, a.SBOMs[0].Digest)
		}, deep: &result{"tool/zot", mirror.ReasonSBOMMissing}, shallow: &result{"tool/zot", mirror.ReasonSBOMMissing}},
		{name: "signature by an unlisted key", opts: manifesttest.Options{ArtifactSigner: func(n string) *sign.Keypair {
			if n == "image/pause" {
				return stranger
			}
			return keys.Release
		}}, deep: &result{"image/pause", mirror.ReasonSignatureInvalid}, shallow: &result{"image/pause", mirror.ReasonSignatureInvalid}},
		{name: "unsigned artifact", opts: manifesttest.Options{ArtifactSigner: func(n string) *sign.Keypair {
			if n == "docs" {
				return nil
			}
			return keys.Release
		}}, deep: &result{"docs", mirror.ReasonSignatureUnavailable}, shallow: &result{"docs", mirror.ReasonSignatureUnavailable}},
		{name: "manifest signed by a non-root key", opts: manifesttest.Options{ManifestSigner: keys.Release},
			deep: &result{"", mirror.ReasonSignatureInvalid}, shallow: &result{"", mirror.ReasonSignatureInvalid}},
		{name: "missing osrepo package with --packages all", opts: manifesttest.Options{}, mutate: func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release) {
			a, _ := r.Manifest.FindArtifact("osrepo/ubuntu24.04")
			dropFromLayout(t, ep.Layout, a.Digest)
		}, deep: &result{"osrepo/ubuntu24.04", mirror.ReasonMissing}, shallow: &result{"osrepo/ubuntu24.04", mirror.ReasonMissing}},
		{name: "tag moved", mutate: func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release) {
			other, _ := r.Manifest.FindArtifact("image/kube-apiserver")
			repo, err := ep.Repo("images/registry.k8s.io/pause")
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.Tag(context.Background(), other.Descriptor(), "3.10.1"); err != nil {
				t.Fatal(err)
			}
		}, warn: true},
		{name: "tag moved with --strict-tags", mutate: func(t *testing.T, ep oci.Endpoint, r *manifesttest.Release) {
			other, _ := r.Manifest.FindArtifact("image/kube-apiserver")
			repo, err := ep.Repo("images/registry.k8s.io/pause")
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.Tag(context.Background(), other.Descriptor(), "3.10.1"); err != nil {
				t.Fatal(err)
			}
		}, verify: mirror.VerifyOptions{StrictTags: true},
			deep: &result{"image/pause", mirror.ReasonTagMismatch}, shallow: &result{"image/pause", mirror.ReasonTagMismatch}},
		{name: "host-images child mismatch", opts: manifesttest.Options{Mutate: func(m *manifest.Manifest) {
			for i := range m.Artifacts {
				if m.Artifacts[i].Kind == manifest.KindHostImages {
					m.Artifacts[i].HostImages.Images = m.Artifacts[i].HostImages.Images[1:]
				}
			}
		}}, deep: &result{"host-images/" + manifesttest.Kubernetes, mirror.ReasonHostImagesMismatch},
			shallow: &result{"host-images/" + manifesttest.Kubernetes, mirror.ReasonHostImagesMismatch}},
		{name: "osrepo metadata digest mismatch", opts: manifesttest.Options{Mutate: func(m *manifest.Manifest) {
			for i := range m.Artifacts {
				if m.Artifacts[i].Name == "osrepo/rocky9.7" {
					m.Artifacts[i].OSRepo.Metadata[0].Digest = digest.FromString("not the repomd")
				}
			}
		}}, deep: &result{"osrepo/rocky9.7", mirror.ReasonOSRepoMetadataMismatch}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.opts.Keys == nil {
				c.opts.Keys = &keys
			}
			ep, r := tamperedLayout(t, c.opts, c.mutate)
			for _, shallow := range []bool{false, true} {
				want := c.deep
				if shallow {
					want = c.shallow
				}
				o := c.verify
				o.Version, o.Shallow, o.Roots = "v0.3.0", shallow, r.Roots
				o.Packages = mirror.Selection{Mode: mirror.ScopeAll}
				rep, err := mirror.Verify(ctx, ep, o)
				if want == nil {
					if err != nil || !rep.OK {
						t.Fatalf("shallow=%v: %v\n%s", shallow, err, dump(rep))
					}
					if c.warn && (rep.Warnings != 1 || rep.Artifacts[indexOf(rep, "image/pause")].Warnings[0].Reason != mirror.ReasonTagMismatch) {
						t.Fatalf("shallow=%v: want one tag warning\n%s", shallow, dump(rep))
					}
					continue
				}
				if err == nil || rep.OK {
					t.Fatalf("shallow=%v: passed\n%s", shallow, dump(rep))
				}
				var reasons []string
				if want.artifact == "" {
					for _, p := range rep.Problems {
						reasons = append(reasons, p.Reason)
					}
				} else {
					i := indexOf(rep, want.artifact)
					if i < 0 {
						t.Fatalf("shallow=%v: %s not in the report", shallow, want.artifact)
					}
					for _, p := range rep.Artifacts[i].Problems {
						reasons = append(reasons, p.Reason)
					}
					// 别的制品不受牵连。
					if rep.Failed != 1 {
						t.Fatalf("shallow=%v: %d artifacts failed\n%s", shallow, rep.Failed, dump(rep))
					}
				}
				if len(reasons) == 0 || reasons[0] != want.reason {
					t.Fatalf("shallow=%v: reasons %v, want %s\n%s", shallow, reasons, want.reason, dump(rep))
				}
			}
		})
	}
}

func TestVerifyPresentAndSBOMOut(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	base := r.Endpoint(t, r.BasePackage())
	// 基础包目录里只有基础包：all 报离线软件源缺失；present 通过（安装第 1 步核对 oci/ 的做法）。
	rep, err := mirror.Verify(ctx, base, mirror.VerifyOptions{Roots: r.Roots})
	if !errors.Is(err, mirror.ErrVerifyFailed) || rep.Failed != 2 {
		t.Fatalf("all: %v\n%s", err, dump(rep))
	}
	out := t.TempDir()
	rep, err = mirror.Verify(ctx, base, mirror.VerifyOptions{Roots: r.Roots, Packages: mirror.Selection{Mode: mirror.ScopePresent}, SBOMOut: out})
	if err != nil || !rep.OK {
		t.Fatalf("present: %v\n%s", err, dump(rep))
	}
	b, err := os.ReadFile(filepath.Join(out, "image", "kube-apiserver", "image.spdx.json"))
	if err != nil || !strings.Contains(string(b), `"spdxVersion":"SPDX-2.3"`) {
		t.Fatalf("SBOM out: %s %v", b, err)
	}
	// 报告能编码成 JSON（--report）。
	if _, err := json.Marshal(rep); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyBadSBOM(t *testing.T) {
	ctx := context.Background()
	keys := manifesttest.NewKeys(t)
	// 一份 spdxVersion 不对的 SBOM：清单签名之前在一个临时 layout 里算出它的 digest、写进清单，清单签好
	// 之后再把同样的内容推进基础包（同样的输入得到同样的 digest）。不能在构造期间直接推进基础包：两个
	// oras-go 存储同时写一个 index.json 会互相覆盖。
	var subject ocispec.Descriptor
	pushBad := func(t *testing.T, ep oci.Endpoint, repoName string) digest.Digest {
		repo, err := ep.Repo(repoName)
		if err != nil {
			t.Fatal(err)
		}
		d, err := oci.PushArtifact(ctx, repo, oci.ArtifactTypeSPDX,
			[]oci.Layer{{MediaType: oci.MediaTypeSPDX, Data: []byte(`{"spdxVersion":"SPDX-2.2"}`)}},
			map[string]string{oci.AnnotationSBOMScope: manifest.ScopeHostFiles}, &subject)
		if err != nil {
			t.Fatal(err)
		}
		return d.Digest
	}
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{}, Mutate: func(m *manifest.Manifest) {
		for i := range m.Artifacts {
			if a := &m.Artifacts[i]; a.Name == "tool/zot" {
				subject = a.Descriptor()
				a.SBOMs[0].Digest = pushBad(t, ocitest.NewLayout(t), a.Repository)
			}
		}
	}})
	ep := r.Endpoint(t, r.BasePackage())
	if d := pushBad(t, ep, "tools/zot"); d != find(r, "tool/zot").SBOMs[0].Digest {
		t.Fatalf("SBOM digest %s is not reproducible", d)
	}
	rep, err := mirror.Verify(ctx, r.Endpoint(t, r.BasePackage()), mirror.VerifyOptions{Roots: r.Roots})
	if err == nil {
		t.Fatal("passed")
	}
	i := indexOf(rep, "tool/zot")
	if i < 0 || rep.Artifacts[i].Problems[0].Reason != mirror.ReasonSBOMInvalid || rep.Failed != 1 {
		t.Fatalf("report:\n%s", dump(rep))
	}
}

func find(r *manifesttest.Release, name string) *manifest.Artifact {
	a, ok := r.Manifest.FindArtifact(name)
	if !ok {
		panic(name)
	}
	return a
}

func TestParsePackages(t *testing.T) {
	for in, want := range map[string]string{"present": "present", "all": "all", "a, b,a": "a,b"} {
		s, err := mirror.ParsePackages(in)
		if err != nil || s.String() != want {
			t.Errorf("ParsePackages(%q) = %v %v", in, s, err)
		}
	}
	for _, in := range []string{"", "a,,b"} {
		if _, err := mirror.ParsePackages(in); err == nil {
			t.Errorf("ParsePackages(%q) accepted", in)
		}
	}
}

func indexOf(rep *mirror.VerifyReport, name string) int {
	for i, a := range rep.Artifacts {
		if a.Name == name {
			return i
		}
	}
	return -1
}

func dump(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// flipLayer 改动 layout 里制品 name 的第一层的一个字节。
func flipLayer(t *testing.T, ep oci.Endpoint, r *manifesttest.Release, name string) {
	t.Helper()
	a, _ := r.Manifest.FindArtifact(name)
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		t.Fatal(err)
	}
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(context.Background(), repo, a.Descriptor(), &m); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(ep.Layout, "blobs", "sha256", m.Layers[0].Digest.Encoded())
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0x01
	writeBlob(t, p, b)
}

// dropFromLayout 从 layout 里删掉一个 manifest：index.json 里的条目与 blob 都删。
func dropFromLayout(t *testing.T, dir string, d digest.Digest) {
	t.Helper()
	p := filepath.Join(dir, ocispec.ImageIndexFile)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var idx ocispec.Index
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	var keep []ocispec.Descriptor
	for _, m := range idx.Manifests {
		if m.Digest != d {
			keep = append(keep, m)
		}
	}
	if len(keep) == len(idx.Manifests) {
		t.Fatalf("%s is not in index.json", d)
	}
	idx.Manifests = keep
	if b, err = json.Marshal(idx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "blobs", "sha256", d.Encoded())); err != nil {
		t.Fatal(err)
	}
}

func writeBlob(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
