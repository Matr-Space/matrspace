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

package manifest_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// validManifest 返回夹具构造的、能通过校验的清单（每次一份独立的副本）。
func validManifest(t *testing.T) *manifest.Manifest {
	t.Helper()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	return r.Manifest
}

func clone(t *testing.T, m *manifest.Manifest) *manifest.Manifest {
	t.Helper()
	b, err := manifest.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	c, err := manifest.Decode(b)
	if err != nil {
		t.Fatalf("base manifest does not validate: %v", err)
	}
	return c
}

func find(m *manifest.Manifest, name string) *manifest.Artifact {
	a, ok := m.FindArtifact(name)
	if !ok {
		panic("no artifact " + name)
	}
	return a
}

func TestValidate(t *testing.T) {
	base := validManifest(t)
	if err := base.Validate(); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	const hb = "host-binaries/" + manifesttest.Kubernetes
	const hi = "host-images/" + manifesttest.Kubernetes
	ts := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		mutate func(m *manifest.Manifest)
		want   string
	}{
		{"apiVersion", func(m *manifest.Manifest) { m.APIVersion = "release.matrspace.com/v1" }, "apiVersion"},
		{"kind", func(m *manifest.Manifest) { m.Kind = "Manifest" }, "kind"},
		{"version without v", func(m *manifest.Manifest) { m.Version = "0.3.0" }, "version"},
		{"short version", func(m *manifest.Manifest) { m.Version = "v0.3" }, "version"},
		{"build metadata", func(m *manifest.Manifest) { m.Version = "v0.3.0+build.1" }, "version"},
		{"dev prerelease (K-69)", func(m *manifest.Manifest) { m.Version = "v0.3.0-dev.0" }, "K-69"},
		{"bare prerelease", func(m *manifest.Manifest) { m.Version = "v0.3.0-rc" }, "version"},
		{"three-part prerelease", func(m *manifest.Manifest) { m.Version = "v0.3.0-rc.1.2.3" }, "version"},
		{"leading zero", func(m *manifest.Manifest) { m.Version = "v0.3.0-rc.01" }, "version"},
		{"dirty commit", func(m *manifest.Manifest) { m.Commit += "-dirty" }, "commit"},
		{"uppercase commit", func(m *manifest.Manifest) { m.Commit = strings.ToUpper(m.Commit[:39]) + "A" }, "commit"},
		{"created not UTC", func(m *manifest.Manifest) { m.Created = "2026-01-01T08:00:00+08:00" }, "created"},
		{"created fractional", func(m *manifest.Manifest) { m.Created = "2026-01-01T00:00:00.5Z" }, "created"},
		{"channel", func(m *manifest.Manifest) { m.Channel = "subscription" }, "channel"},
		{"tuple key", func(m *manifest.Manifest) { m.Tuple["Kubernetes"] = "v1" }, "tuple"},
		{"tuple value", func(m *manifest.Manifest) { m.Tuple["cilium"] = "1.20 x" }, "tuple"},

		{"no signers", func(m *manifest.Manifest) { m.Signers.Artifacts = nil }, "signers.artifacts"},
		{"signer algorithm", func(m *manifest.Manifest) { m.Signers.Artifacts[0].Algorithm = "ed25519" }, "algorithm"},
		{"signer PEM", func(m *manifest.Manifest) { m.Signers.Artifacts[0].PEM = "garbage" }, "pem"},
		{"signer fingerprint", func(m *manifest.Manifest) { m.Signers.Artifacts[0].Fingerprint = "sha256:" + strings.Repeat("0", 64) }, "fingerprint"},
		{"signer id", func(m *manifest.Manifest) { m.Signers.Artifacts[0].ID = "Release Key" }, ".id"},
		{"signer use", func(m *manifest.Manifest) { m.Signers.Artifacts[0].Uses = []string{"everything"} }, "uses"},
		{"signer without artifacts use", func(m *manifest.Manifest) { m.Signers.Artifacts[0].Uses = []string{manifest.UseExtensions} }, "usable"},
		{"duplicate signer", func(m *manifest.Manifest) { m.Signers.Artifacts = append(m.Signers.Artifacts, m.Signers.Artifacts[0]) }, "duplicate key id"},
		{"signer window", func(m *manifest.Manifest) {
			m.Signers.Artifacts[0].NotBefore, m.Signers.Artifacts[0].NotAfter = &ts, &ts
		}, "notAfter"},

		{"no base package", func(m *manifest.Manifest) {
			m.Packages[0].Category = manifest.CategoryGPU
			m.Packages[0].Required = false
		}, "exactly one base"},
		{"base not required", func(m *manifest.Manifest) { m.Packages[0].Required = false }, "required"},
		{"osrepo required", func(m *manifest.Manifest) { m.Packages[1].Required = true }, "only the base"},
		{"unknown category", func(m *manifest.Manifest) { m.Packages[1].Category = "model" }, "category"},
		{"package name", func(m *manifest.Manifest) { m.Packages[0].Name = "matrspace-v0.3.0-linux-amd64" }, "does not follow"},
		{"package arch", func(m *manifest.Manifest) { m.Packages[0].Arch = "x86_64" }, "architecture"},
		{"osrepo without variant", func(m *manifest.Manifest) { m.Packages[1].Variant = "" }, "variant"},
		{"duplicate package", func(m *manifest.Manifest) { m.Packages = append(m.Packages, m.Packages[1]) }, "duplicate package"},
		{"package without artifacts", func(m *manifest.Manifest) {
			m.Packages = append(m.Packages, manifest.Package{Name: manifest.PackageName("gpu", "", m.Version, "amd64"), Category: "gpu", Arch: "amd64"})
		}, "has no artifacts"},

		{"duplicate artifact name", func(m *manifest.Manifest) { m.Artifacts = append(m.Artifacts, m.Artifacts[0]) }, "duplicate artifact"},
		{"duplicate repository and tag", func(m *manifest.Manifest) {
			a := m.Artifacts[0]
			a.Name = "image/other"
			m.Artifacts = append(m.Artifacts, a)
		}, "also used by"},
		{"unknown package", func(m *manifest.Manifest) { find(m, "docs").Package = "matrspace-other" }, "unknown package"},
		{"unknown kind", func(m *manifest.Manifest) { find(m, "docs").Kind = "website" }, "unknown kind"},
		{"name without kind", func(m *manifest.Manifest) { find(m, "tool/zot").Name = "zot" }, "start with"},
		{"name uppercase", func(m *manifest.Manifest) { find(m, "tool/zot").Name = "tool/Zot" }, "lowercase"},
		{"digest", func(m *manifest.Manifest) { find(m, "docs").Digest = "sha256:ABC" }, "digest"},
		{"sha512 digest", func(m *manifest.Manifest) { find(m, "docs").Digest = digest.SHA512.FromString("x") }, "digest"},
		{"repository grammar", func(m *manifest.Manifest) { find(m, "tool/zot").Repository = "tools/Zot" }, "repository"},
		{"repository of the release manifest", func(m *manifest.Manifest) { find(m, "docs").Repository = manifest.Repository }, "repository"},
		{"repository for kind", func(m *manifest.Manifest) { find(m, hb).Repository = "host/binary" }, "lives in"},
		{"repository prefix", func(m *manifest.Manifest) { find(m, "tool/zot").Repository = "tools" }, "lives"},
		{"fallback tag", func(m *manifest.Manifest) { find(m, "tool/zot").Tag = "sha256-" + strings.Repeat("a", 64) }, "tag"},
		{"media type", func(m *manifest.Manifest) { find(m, hb).MediaType = ocispec.MediaTypeImageIndex }, "mediaType"},
		{"artifactType", func(m *manifest.Manifest) { find(m, hb).ArtifactType = oci.ArtifactTypeTool }, "artifactType"},
		{"size", func(m *manifest.Manifest) { find(m, "docs").Size = 0 }, "size"},
		{"huge size", func(m *manifest.Manifest) { find(m, "docs").Size = oci.MaxMetadataBytes + 1 }, "size"},

		{"docs tag", func(m *manifest.Manifest) { find(m, "docs").Tag = "latest" }, "tag"},
		{"installer tag", func(m *manifest.Manifest) { find(m, "installer").Tag = m.Version }, "tag"},
		{"host-images tag", func(m *manifest.Manifest) { find(m, hi).Tag = m.Version + "-amd64" }, "tag"},
		{"host-binaries tag arch", func(m *manifest.Manifest) { find(m, hb).Tag = manifesttest.Kubernetes }, "architecture"},
		{"osrepo tag", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").Tag = "rocky9.7" }, "tag"},

		{"image platform", func(m *manifest.Manifest) { find(m, "image/pause").Platform = "linux/arm64" }, "platform"},
		{"image without info", func(m *manifest.Manifest) { find(m, "image/pause").Image = nil }, "image.canonical"},
		{"image canonical digest", func(m *manifest.Manifest) {
			find(m, "image/pause").Image.Canonical = "registry.k8s.io/pause@" + digest.FromString("x").String()
		}, "canonical"},
		{"image canonical tag", func(m *manifest.Manifest) { find(m, "image/pause").Image.Canonical = "registry.k8s.io/pause:3.9" }, "differs"},
		{"image canonical repository", func(m *manifest.Manifest) { find(m, "image/pause").Image.Canonical = "registry.k8s.io/pause2:3.10.1" }, "repository"},
		{"image canonical port", func(m *manifest.Manifest) {
			a := find(m, "image/pause")
			a.Image.Canonical = "registry.k8s.io:443/pause:3.10.1"
		}, "port"},
		{"image upstream digest", func(m *manifest.Manifest) { find(m, "image/pause").Image.UpstreamIndexDigest = "sha256:x" }, "upstreamIndexDigest"},
		// 镜像的 artifactType 只能是它自己那种 manifest 的 config 类型（mirror verify 按 config 核对）。
		{"docker image with an OCI config artifactType", func(m *manifest.Manifest) {
			a := find(m, "image/pause")
			a.MediaType, a.ArtifactType = manifest.MediaTypeDockerManifest, ocispec.MediaTypeImageConfig
		}, "does not go with"},
		{"OCI image with a docker config artifactType", func(m *manifest.Manifest) {
			find(m, "image/pause").ArtifactType = manifest.MediaTypeDockerImageConfig
		}, "does not go with"},
		{"image with an artifact artifactType", func(m *manifest.Manifest) { find(m, "image/pause").ArtifactType = oci.ArtifactTypeTool }, "artifactType"},
		{"unknown role", func(m *manifest.Manifest) { find(m, "image/pause").Roles = []string{"system"} }, "unknown role"},
		{"duplicate role", func(m *manifest.Manifest) {
			find(m, "image/pause").Roles = []string{manifest.RoleHubSystem, manifest.RoleHubSystem, manifest.RoleMemberSystem}
		}, "duplicate role"},
		{"bad hub-extension role", func(m *manifest.Manifest) {
			find(m, "image/pause").Roles = append(find(m, "image/pause").Roles, "hub-extension:Cluster_Lifecycle")
		}, "unknown role"},
		{"roles on a non-image", func(m *manifest.Manifest) { find(m, "docs").Roles = []string{manifest.RoleHubSystem} }, "only images have roles"},
		{"platform on a non-image", func(m *manifest.Manifest) { find(m, "docs").Platform = "linux/amd64" }, "only images have a platform"},
		{"image info on a non-image", func(m *manifest.Manifest) { find(m, "docs").Image = &manifest.ImageInfo{Canonical: "x"} }, "only images"},

		{"host-images without info", func(m *manifest.Manifest) { find(m, hi).HostImages = nil }, "hostImages"},
		{"host-images kubernetes", func(m *manifest.Manifest) { find(m, hi).HostImages.Kubernetes = "1.36.8" }, "kubernetes"},
		{"host-images empty", func(m *manifest.Manifest) { find(m, hi).HostImages.Images = nil }, "at least one image"},
		{"host-images unknown image", func(m *manifest.Manifest) { find(m, hi).HostImages.Images[0] = "image/etcd" }, "unknown artifact"},
		{"host-images image without member role", func(m *manifest.Manifest) {
			find(m, "image/kube-apiserver").Roles = []string{manifest.RoleHubSystem}
		}, "member-system"},
		{"host-images duplicate", func(m *manifest.Manifest) {
			h := find(m, hi).HostImages
			h.Images = append(h.Images, h.Images[0])
		}, "duplicate image"},
		{"hostImages on another kind", func(m *manifest.Manifest) { find(m, "docs").HostImages = &manifest.HostImagesInfo{} }, "only host-images"},

		{"osrepo without info", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo = nil }, "needs osrepo"},
		{"osrepo distro", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.Distro = "centos" }, "distro"},
		{"osrepo format", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.Format = manifest.FormatDeb }, "format"},
		{"osrepo variant mismatch", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.VersionID = "9.6" }, "does not match"},
		{"osrepo keyring relative", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.VendorKeyring = "etc/pki/key" }, "vendorKeyring"},
		{"osrepo keyring injection", func(m *manifest.Manifest) {
			find(m, "osrepo/ubuntu24.04").OSRepo.VendorKeyring = "/usr/share/k.gpg trusted=yes"
		}, "vendorKeyring"},
		{"osrepo metadata path", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.Metadata[0].Path = "../repomd.xml" }, "clean relative"},
		{"osrepo without repomd", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.Metadata[0].Path = "repodata/other.xml" }, "repomd.xml"},
		{"deb metadata path", func(m *manifest.Manifest) {
			find(m, "osrepo/ubuntu24.04").OSRepo.Metadata[0].Path = "dists/noble/Release"
		}, "InRelease"},
		{"osrepo package entry", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").OSRepo.Packages = []string{"chrony"} }, "<name>=<version>"},
		{"osrepo in the base package", func(m *manifest.Manifest) { find(m, "osrepo/rocky9.7").Package = m.Packages[0].Name }, "osrepo package"},
		{"osrepo info on another kind", func(m *manifest.Manifest) { find(m, "docs").OSRepo = &manifest.OSRepoInfo{} }, "only osrepo"},

		{"missing SBOM", func(m *manifest.Manifest) { find(m, hb).SBOMs = nil }, "needs an SBOM"},
		{"SBOM format", func(m *manifest.Manifest) { find(m, hb).SBOMs[0].Format = "cyclonedx-json" }, "format"},
		{"SBOM scope", func(m *manifest.Manifest) { find(m, hb).SBOMs[0].Scope = manifest.ScopeImage }, "scope"},
		{"SBOM digest", func(m *manifest.Manifest) { find(m, hb).SBOMs[0].Digest = "sha256:1" }, "digest"},
		{"two SBOMs with one scope", func(m *manifest.Manifest) {
			a := find(m, "image/pause")
			s := a.SBOMs[0]
			s.Digest = digest.FromString("second")
			a.SBOMs = append(a.SBOMs, s)
		}, "two SBOMs"},

		{"first-party extension name", func(m *manifest.Manifest) { m.Policy.FirstPartyExtensionNames = []string{"Cluster.Lifecycle"} }, "DNS label"},
		{"duplicate protected namespace", func(m *manifest.Manifest) { m.Policy.ProtectedNamespaces = []string{"matr-keys", "matr-keys"} }, "duplicate"},
		{"system extension not an object", func(m *manifest.Manifest) { m.Policy.SystemExtensions = []json.RawMessage{json.RawMessage(`[1]`)} }, "JSON object"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := clone(t, base)
			c.mutate(m)
			err := m.Validate()
			if err == nil {
				t.Fatal("accepted")
			}
			if !errors.Is(err, manifest.ErrInvalid) {
				t.Fatalf("not ErrInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not mention %q", err, c.want)
			}
		})
	}

	// 允许的写法。
	ok := []struct {
		name   string
		mutate func(m *manifest.Manifest)
	}{
		{"release candidate", func(m *manifest.Manifest) { renameVersion(m, "v0.3.0-rc.1") }},
		{"K-69 build of the next beta", func(m *manifest.Manifest) { renameVersion(m, "v0.3.0-beta.1.7") }},
		{"K-69 checkpoint build", func(m *manifest.Manifest) { renameVersion(m, "v0.3.0-alpha.1.3") }},
		{"hub-extension role", func(m *manifest.Manifest) {
			a := find(m, "image/pause")
			a.Roles = append(a.Roles, manifest.RoleHubExtensionPrefix+"cluster-lifecycle")
		}},
		{"docker schema 2 image", func(m *manifest.Manifest) {
			find(m, "image/pause").MediaType = manifest.MediaTypeDockerManifest
		}},
		{"docker schema 2 image with its config type", func(m *manifest.Manifest) {
			a := find(m, "image/pause")
			a.MediaType, a.ArtifactType = manifest.MediaTypeDockerManifest, manifest.MediaTypeDockerImageConfig
		}},
		{"OCI image with its config type", func(m *manifest.Manifest) { find(m, "image/pause").ArtifactType = ocispec.MediaTypeImageConfig }},
		{"signer validity window", func(m *manifest.Manifest) {
			nb := ts.Add(-time.Hour)
			m.Signers.Artifacts[0].NotBefore, m.Signers.Artifacts[0].NotAfter = &nb, &ts
		}},
		{"system extension object", func(m *manifest.Manifest) {
			m.Policy.SystemExtensions = []json.RawMessage{json.RawMessage(`{"name":"x"}`)}
		}},
	}
	for _, c := range ok {
		t.Run("ok/"+c.name, func(t *testing.T) {
			m := clone(t, base)
			c.mutate(m)
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// renameVersion 改清单的版本，并把带版本的包名、标签一起改掉。
func renameVersion(m *manifest.Manifest, v string) {
	old := m.Version
	m.Version = v
	for i := range m.Packages {
		m.Packages[i].Name = strings.Replace(m.Packages[i].Name, old, v, 1)
	}
	for i := range m.Artifacts {
		a := &m.Artifacts[i]
		a.Package = strings.Replace(a.Package, old, v, 1)
		switch a.Kind {
		case manifest.KindHostImages, manifest.KindHostAgent, manifest.KindInstaller, manifest.KindLicenses, manifest.KindOSRepo, manifest.KindDocs:
			a.Tag = strings.Replace(a.Tag, old, v, 1)
		}
	}
}

func TestValidVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.3.0": true, "v1.0.0": true, "v0.3.0-alpha.1": true, "v0.3.0-alpha.1.12": true, "v0.3.0-beta.2.0": true,
		"v0.3.0-rc.1": true, "v0.3.0-dev.0": false, "v0.3.0-e2e.1": false, "v0.3.0-rc.1+abc": false, "v0.3": false,
		"0.3.0": false, "v0.3.0-RC.1": false, "v00.3.0": false, "v0.3.0-rc.1.1.1": false, "": false,
	} {
		if got := manifest.ValidVersion(v); got != want {
			t.Errorf("ValidVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestLocalPath(t *testing.T) {
	for p, want := range map[string]bool{
		"repodata/repomd.xml": true, "a": true, "": false, "/abs": false, "a/../b": false, "../a": false,
		"./a": false, "a//b": false, "a/": false, `a\b`: false, "a\x00": false, ".": false,
	} {
		if got := manifest.LocalPath(p); got != want {
			t.Errorf("LocalPath(%q) = %v, want %v", p, got, want)
		}
	}
}
