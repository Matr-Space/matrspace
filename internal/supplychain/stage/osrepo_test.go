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
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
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
	for _, r := range []stage.OSRepo{
		{Format: manifest.FormatRPM, Dir: "/var/lib/matrspace/osrepo/x y", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatRPM, Dir: "relative", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatRPM, Dir: "/var/lib/x\nenabled=1", VendorKeyring: "/etc/pki/k"},
		{Format: manifest.FormatDeb, Dir: "/var/lib/x", VendorKeyring: "/k]trusted=yes"},
		{Format: manifest.FormatDeb, Dir: "/var/lib/x", VendorKeyring: "/k"},
		{Format: "zypper", Dir: "/var/lib/x", VendorKeyring: "/k"},
	} {
		if _, err := r.RepoConfig(); err == nil {
			t.Errorf("%+v accepted", r)
		}
	}
}
