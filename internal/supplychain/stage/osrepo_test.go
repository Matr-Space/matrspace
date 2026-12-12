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

package stage_test

import (
	"archive/tar"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/stage"
)

func TestExtractOSRepo(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	cases := []struct {
		variant string
		config  string
	}{
		{"rocky9.7", "[matrspace-osrepo]\nname=MatrSpace offline repository rocky9.7\nbaseurl=file://DIR\nenabled=0\ngpgcheck=1\nrepo_gpgcheck=0\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9\n"},
		{"ubuntu24.04", "deb [signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg check-valid-until=no] file:DIR noble main\n" +
			"deb [signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg check-valid-until=no] file:DIR noble-updates main universe\n"},
	}
	for _, c := range cases {
		t.Run(c.variant, func(t *testing.T) {
			pkg := manifest.PackageName(manifest.CategoryOSRepo, c.variant, "v0.3.0", "amd64")
			// 离线软件源包自带清单，可以只用它这一个包。
			ep := r.Endpoint(t, pkg)
			dir := filepath.Join(t.TempDir(), "osrepo", c.variant)
			repo, err := stage.ExtractOSRepo(ctx, ep, r.Manifest, "osrepo/"+c.variant, dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range repo.Files {
				if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.Path))); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := repo.RepoConfig()
			if err != nil {
				t.Fatal(err)
			}
			want := strings.ReplaceAll(c.config, "DIR", repo.Dir)
			if string(cfg) != want {
				t.Fatalf("config:\n%s\nwant:\n%s", cfg, want)
			}
		})
	}
}

// 实验室的小版本（计划 §12.2.4 对 P1.8 的修订）：rocky9.8、ubuntu24.04、debian13。
func TestExtractOSRepoLabVariants(t *testing.T) {
	ctx := context.Background()
	variants := []string{"rocky9.8", "ubuntu24.04", "debian13"}
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{OSRepos: variants})
	for _, v := range variants {
		pkg := manifest.PackageName(manifest.CategoryOSRepo, v, "v0.3.0", "amd64")
		repo, err := stage.ExtractOSRepo(ctx, r.Endpoint(t, pkg), r.Manifest, "osrepo/"+v, filepath.Join(t.TempDir(), v))
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		cfg, err := repo.RepoConfig()
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if v == "debian13" && !strings.Contains(string(cfg), "/usr/share/keyrings/debian-archive-keyring.gpg check-valid-until=no] file:"+repo.Dir+" trixie main\n") {
			t.Fatalf("debian13 config:\n%s", cfg)
		}
		if strings.Contains(string(cfg), "trusted=yes") || (repo.Format == manifest.FormatRPM && !strings.Contains(string(cfg), "gpgcheck=1\n")) {
			t.Fatalf("%s config does not enforce package signatures:\n%s", v, cfg)
		}
	}
}

func TestExtractOSRepoMetadataMismatch(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{OSRepos: []string{"rocky9.7"}, Mutate: func(m *manifest.Manifest) {
		for i := range m.Artifacts {
			if m.Artifacts[i].Kind == manifest.KindOSRepo {
				m.Artifacts[i].OSRepo.Metadata[0].Digest = digest.FromString("other")
			}
		}
	}})
	pkg := manifest.PackageName(manifest.CategoryOSRepo, "rocky9.7", "v0.3.0", "amd64")
	ep := r.Endpoint(t, pkg)
	dir := filepath.Join(t.TempDir(), "osrepo")
	if _, err := stage.ExtractOSRepo(ctx, ep, r.Manifest, "osrepo/rocky9.7", dir); !errors.Is(err, stage.ErrOSRepoMetadataMismatch) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("destination exists after a failure: %v", err)
	}
	a := artifact(t, r, "osrepo/rocky9.7")
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stage.VerifyOSRepoMetadata(ctx, repo, a); !errors.Is(err, stage.ErrOSRepoMetadataMismatch) {
		t.Fatalf("verify: %v", err)
	}
}

func TestVerifyOSRepoMetadata(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{OSRepos: []string{"ubuntu24.04"}})
	ep := r.Endpoint(t, manifest.PackageName(manifest.CategoryOSRepo, "ubuntu24.04", "v0.3.0", "amd64"))
	a := artifact(t, r, "osrepo/ubuntu24.04")
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		t.Fatal(err)
	}
	l, err := stage.VerifyOSRepoMetadata(ctx, repo, a)
	if err != nil {
		t.Fatal(err)
	}
	// 层被改过：核对 digest 时发现。
	blob := filepath.Join(ep.Layout, "blobs", "sha256", l.Digest.Encoded())
	b, err := os.ReadFile(blob)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0x01
	writeBlob(t, blob, b)
	if _, err := stage.VerifyOSRepoMetadata(ctx, repo, a); !errors.Is(err, stage.ErrContentMismatch) {
		t.Fatalf("tampered: %v", err)
	}
}

func TestRepoConfigRejectsUnsafeValues(t *testing.T) {
	noble := []stage.DebSuite{{Suite: "noble", Components: []string{"main", "universe"}}}
	deb := func(suites ...stage.DebSuite) stage.OSRepo {
		return stage.OSRepo{Format: manifest.FormatDeb, Dir: "/var/lib/x", VendorKeyring: "/k", Suites: suites}
	}
	for _, r := range []stage.OSRepo{
		{Format: manifest.FormatRPM, Variant: "rocky9.7", Dir: "/var/lib/matrspace/osrepo/x y", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatRPM, Variant: "rocky9.7", Dir: "relative", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatRPM, Variant: "rocky9.7", Dir: "/var/lib/x\nenabled=1", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatRPM, Variant: "rocky9.7\ngpgcheck=0", Dir: "/var/lib/x", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatRPM, Variant: "", Dir: "/var/lib/x", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatDeb, Dir: "/var/lib/x", VendorKeyring: "/k]trusted=yes", Suites: noble},
		deb(),
		// 组件名或 suite 里的换行会多写一行 trusted=yes 的源（K-102，RFC 0004 O-04 不允许）。
		deb(stage.DebSuite{Suite: "noble", Components: []string{"main\ndeb [trusted=yes] file:x noble main"}}),
		deb(stage.DebSuite{Suite: "noble\ndeb [trusted=yes] file:x noble", Components: []string{"main"}}),
		// 空格把一个组件变成两个；[ ] 是选项段。
		deb(stage.DebSuite{Suite: "noble", Components: []string{"main universe"}}),
		deb(stage.DebSuite{Suite: "noble", Components: []string{"[trusted=yes]"}}),
		deb(stage.DebSuite{Suite: "[trusted=yes]", Components: []string{"main"}}),
		deb(stage.DebSuite{Suite: "noble"}),
		{Format: "zypper", Dir: "/var/lib/x", VendorKeyring: "/k"},
	} {
		if cfg, err := r.RepoConfig(); err == nil {
			t.Errorf("%+v accepted:\n%s", r, cfg)
		}
	}
	// 对照：合规的值照常生成。
	r := deb(noble...)
	cfg, err := r.RepoConfig()
	if err != nil || string(cfg) != "deb [signed-by=/k check-valid-until=no] file:/var/lib/x noble main universe\n" {
		t.Fatalf("config %q, %v", cfg, err)
	}
}

// craftedOSRepo 推一个 ubuntu24.04 离线软件源制品，层由测试给出，返回只列出它的清单。清单不经过 Validate、
// 不签名：stage 对签过名的内容也不放松，这里直接构造“签过名但有害”的形状。metadata 是 InRelease 的路径与
// 内容。
func craftedOSRepo(t *testing.T, ep oci.Endpoint, layers []oci.Layer, metadata map[string]string) *manifest.Manifest {
	t.Helper()
	repo, err := ep.Repo("host/osrepo")
	if err != nil {
		t.Fatal(err)
	}
	desc, err := oci.PushArtifact(context.Background(), repo, oci.ArtifactTypeOSRepo, layers, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := &manifest.OSRepoInfo{Distro: "ubuntu", VersionID: "24.04", Format: manifest.FormatDeb,
		VendorKeyring: "/usr/share/keyrings/ubuntu-archive-keyring.gpg", Packages: []string{"chrony=4.6-1"}}
	for p, data := range metadata {
		info.Metadata = append(info.Metadata, manifest.FileDigest{Path: p, Digest: digest.FromString(data)})
	}
	pkg := manifest.PackageName(manifest.CategoryOSRepo, "ubuntu24.04", "v0.3.0", "amd64")
	return &manifest.Manifest{
		Packages: []manifest.Package{{Name: pkg, Category: manifest.CategoryOSRepo, Variant: "ubuntu24.04", Arch: "amd64"}},
		Artifacts: []manifest.Artifact{{Name: "osrepo/ubuntu24.04", Kind: manifest.KindOSRepo, Package: pkg, Repository: "host/osrepo",
			Tag: "ubuntu24.04-v0.3.0-amd64", Digest: desc.Digest, MediaType: desc.MediaType, Size: desc.Size,
			ArtifactType: oci.ArtifactTypeOSRepo, OSRepo: info}},
	}
}

// osrepoLayer 把原始 tar 包成离线软件源层。
func osrepoLayer(t *testing.T, tarBytes []byte) oci.Layer {
	t.Helper()
	return oci.Layer{MediaType: oci.MediaTypeOSRepoLayer, Data: gz(t, tarBytes), Annotations: map[string]string{
		ocispec.AnnotationTitle: "ubuntu24.04.tar.gz", oci.AnnotationUncompressedSize: strconv.Itoa(len(tarBytes))}}
}

// 离线软件源的路径会写进 apt 的源列表：组件名能注入一行时整个软件源被拒，目标目录不出现。
func TestExtractOSRepoRejectsUnsafeComponents(t *testing.T) {
	ctx := context.Background()
	const inRelease = "Suite: noble\n"
	reg := func(name, data string) entry {
		return entry{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg}, data: []byte(data)}
	}
	cases := []struct {
		name      string
		component string
		want      error
	}{
		// 评审里构造的例子：不拦住时 RepoConfig 会多写一行 deb [trusted=yes] file:x noble main。
		{"newline", "main\ndeb [trusted=yes] file:x noble main", stage.ErrUnsafeEntry},
		{"carriage return", "main\r", stage.ErrUnsafeEntry},
		{"space", "main universe", stage.ErrMalformed},
		{"option brackets", "[trusted=yes]", stage.ErrMalformed},
		{"uppercase", "Universe", stage.ErrMalformed},
		{"leading dash", "-main", stage.ErrMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ep, err := oci.NewLayout(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			tarBytes := rawTar(t, []entry{
				reg("dists/noble/InRelease", inRelease),
				reg("dists/noble/main/binary-amd64/Packages", "packages\n"),
				reg("dists/noble/"+c.component+"/binary-amd64/Packages", "packages\n"),
			})
			m := craftedOSRepo(t, ep, []oci.Layer{osrepoLayer(t, tarBytes)}, map[string]string{"dists/noble/InRelease": inRelease})
			dir := filepath.Join(t.TempDir(), "osrepo")
			repo, err := stage.ExtractOSRepo(ctx, ep, m, "osrepo/ubuntu24.04", dir)
			if !errors.Is(err, c.want) {
				var cfg []byte
				if repo != nil {
					cfg, _ = repo.RepoConfig()
				}
				t.Fatalf("err = %v, want %v; config:\n%s", err, c.want, cfg)
			}
			if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("destination exists after a failure: %v", err)
			}
		})
	}
	// 对照：同样构造的合规软件源照常解出。
	ep, err := oci.NewLayout(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	tarBytes := rawTar(t, []entry{
		reg("dists/noble/InRelease", inRelease),
		reg("dists/noble/main/binary-amd64/Packages", "packages\n"),
		reg("dists/noble/non-free-firmware/binary-amd64/Packages.xz", "packages\n"),
	})
	m := craftedOSRepo(t, ep, []oci.Layer{osrepoLayer(t, tarBytes)}, map[string]string{"dists/noble/InRelease": inRelease})
	repo, err := stage.ExtractOSRepo(ctx, ep, m, "osrepo/ubuntu24.04", filepath.Join(t.TempDir(), "osrepo"))
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.Suites) != 1 || strings.Join(repo.Suites[0].Components, " ") != "main non-free-firmware" {
		t.Fatalf("suites = %+v", repo.Suites)
	}
}

// 离线软件源只能有一层离线软件源层：ExtractOSRepo 与 mirror verify（VerifyOSRepoMetadata）同一条规则。
func TestOSRepoLayerShape(t *testing.T) {
	ctx := context.Background()
	const inRelease = "Suite: noble\n"
	good := rawTar(t, []entry{
		{hdr: tar.Header{Name: "dists/noble/InRelease", Typeflag: tar.TypeReg}, data: []byte(inRelease)},
		{hdr: tar.Header{Name: "dists/noble/main/binary-amd64/Packages", Typeflag: tar.TypeReg}, data: []byte("p\n")},
	})
	extra := rawTar(t, []entry{{hdr: tar.Header{Name: "pool/extra.deb", Typeflag: tar.TypeReg}, data: []byte("x")}})
	cases := []struct {
		name   string
		layers func(t *testing.T) []oci.Layer
	}{
		{"two osrepo layers", func(t *testing.T) []oci.Layer { return []oci.Layer{osrepoLayer(t, good), osrepoLayer(t, extra)} }},
		{"osrepo plus a file layer", func(t *testing.T) []oci.Layer {
			return []oci.Layer{osrepoLayer(t, good), manifesttest.FileLayer(t, "kubelet", 0o755, []byte("x"))}
		}},
		{"installer layer instead", func(t *testing.T) []oci.Layer {
			l := osrepoLayer(t, good)
			l.MediaType = oci.MediaTypeInstallerLayer
			return []oci.Layer{l}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ep, err := oci.NewLayout(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			m := craftedOSRepo(t, ep, c.layers(t), map[string]string{"dists/noble/InRelease": inRelease})
			dir := filepath.Join(t.TempDir(), "osrepo")
			if _, err := stage.ExtractOSRepo(ctx, ep, m, "osrepo/ubuntu24.04", dir); !errors.Is(err, stage.ErrMalformed) {
				t.Fatalf("extract: %v", err)
			}
			if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("destination exists after a failure: %v", err)
			}
			repo, err := ep.Repo("host/osrepo")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := stage.VerifyOSRepoMetadata(ctx, repo, m.Artifacts[0]); !errors.Is(err, stage.ErrMalformed) {
				t.Fatalf("verify: %v", err)
			}
		})
	}
}
