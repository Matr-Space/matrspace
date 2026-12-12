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
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

func TestLoadVerifiedHappyPath(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	for pkg := range r.Dirs {
		ep := r.Endpoint(t, pkg)
		for _, ref := range []string{"v0.3.0", r.Descriptor.Digest.String()} {
			m, desc, err := manifest.LoadVerified(ctx, ep, ref, r.Roots)
			if err != nil {
				t.Fatalf("%s %s: %v", pkg, ref, err)
			}
			if desc.Digest != r.Descriptor.Digest || desc.MediaType != ocispec.MediaTypeImageManifest || desc.ArtifactType != oci.ArtifactTypeReleaseManifest {
				t.Fatalf("descriptor = %+v", desc)
			}
			if m.Version != "v0.3.0" || len(m.Artifacts) != len(r.Manifest.Artifacts) {
				t.Fatalf("manifest = %s with %d artifacts", m.Version, len(m.Artifacts))
			}
		}
	}
	v, err := manifest.Load(ctx, r.Endpoint(t, r.BasePackage()), "v0.3.0", r.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Roots) != 1 || v.Roots[0].ID != manifesttest.RootKeyID || !v.Signature.Verified || v.Signature.Source != "layout" {
		t.Fatalf("verified by %+v, signature %+v", v.Roots, v.Signature)
	}
	vs, err := manifest.Versions(ctx, r.Endpoint(t, r.BasePackage()))
	if err != nil || len(vs) != 1 || vs[0] != "v0.3.0" {
		t.Fatalf("versions = %v, %v", vs, err)
	}
}

func TestLoadVerifiedFromRegistries(t *testing.T) {
	ctx := context.Background()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{OSRepos: []string{}})
	src := r.Endpoint(t, r.BasePackage())
	// 有 Referrers API 的仓库（zot 的行为）与只有回退标签的仓库（distribution 的行为）。
	for _, api := range []bool{true, false} {
		reg := ocitest.NewRegistry(t, api)
		dst := reg.Endpoint(t, "matrspace")
		if _, err := oci.CopyArtifact(ctx, src, dst, manifest.Repository, manifest.Repository, r.Descriptor, "v0.3.0", oci.CopyOptions{}); err != nil {
			t.Fatal(err)
		}
		v, err := manifest.Load(ctx, dst, "v0.3.0", r.Roots)
		if err != nil {
			t.Fatalf("referrers API %v: %v", api, err)
		}
		wantSource := "referrers-api"
		if !api {
			wantSource = "fallback-tag"
		}
		if v.Signature.Source != wantSource {
			t.Fatalf("signature source = %s, want %s", v.Signature.Source, wantSource)
		}
		// 回退标签不算版本。
		if vs, err := manifest.Versions(ctx, dst); err != nil || len(vs) != 1 {
			t.Fatalf("versions = %v, %v", vs, err)
		}
	}
	// 仓库里还没有这个仓库路径时，版本列表为空而不是报错。
	empty := ocitest.NewRegistry(t, true).Endpoint(t, "matrspace")
	if vs, err := manifest.Versions(ctx, empty); err != nil || len(vs) != 0 {
		t.Fatalf("versions of an empty registry = %v, %v", vs, err)
	}
	if _, _, err := manifest.LoadVerified(ctx, empty, "v0.3.0", r.Roots); !errors.Is(err, manifest.ErrNotFound) {
		t.Fatalf("missing manifest: %v", err)
	}
}

func TestLoadVerifiedErrors(t *testing.T) {
	ctx := context.Background()
	keys := manifesttest.NewKeys(t)
	good := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{}})
	ep := good.Endpoint(t, good.BasePackage())
	otherRoot := manifesttest.TrustKey(t, "other-root", manifesttest.NewKeypair(t))

	t.Run("no roots", func(t *testing.T) {
		if _, _, err := manifest.LoadVerified(ctx, ep, "v0.3.0", nil); !errors.Is(err, manifest.ErrNoTrustRoots) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("wrong root", func(t *testing.T) {
		_, _, err := manifest.LoadVerified(ctx, ep, "v0.3.0", []trust.PublicKey{otherRoot})
		if !errors.Is(err, sigverify.ErrSignatureInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("signed by the release key, not the root", func(t *testing.T) {
		r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{}, ManifestSigner: keys.Release})
		_, _, err := manifest.LoadVerified(ctx, r.Endpoint(t, r.BasePackage()), "v0.3.0", r.Roots)
		if !errors.Is(err, sigverify.ErrSignatureInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("unsigned", func(t *testing.T) {
		dir := t.TempDir()
		lep, err := oci.NewLayout(dir, true)
		if err != nil {
			t.Fatal(err)
		}
		pushManifest(t, lep, mustEncode(t, good.Manifest), "v0.3.0", nil)
		_, _, err = manifest.LoadVerified(ctx, lep, "v0.3.0", good.Roots)
		if !errors.Is(err, sigverify.ErrSignatureUnavailable) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing tag", func(t *testing.T) {
		if _, _, err := manifest.LoadVerified(ctx, ep, "v0.3.1", good.Roots); !errors.Is(err, manifest.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("bad reference", func(t *testing.T) {
		for _, ref := range []string{"latest", "v0.3", "v0.3.0-dev.1", "sha512:" + strings.Repeat("a", 128)} {
			if _, _, err := manifest.LoadVerified(ctx, ep, ref, good.Roots); err == nil {
				t.Fatalf("%s accepted", ref)
			}
		}
	})
	t.Run("tag moved to another signed version", func(t *testing.T) {
		// 一份签过名的 v0.2.0 清单被打上 v0.3.0 的标签：验签通过，版本对不上。
		old := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{}, Version: "v0.2.0"})
		oep := old.Endpoint(t, old.BasePackage())
		repo, err := oep.Repo(manifest.Repository)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Tag(ctx, old.Descriptor, "v0.3.0"); err != nil {
			t.Fatal(err)
		}
		_, _, err = manifest.LoadVerified(ctx, oep, "v0.3.0", old.Roots)
		if !errors.Is(err, manifest.ErrVersionMismatch) {
			t.Fatalf("err = %v", err)
		}
		// 按 digest 取不比对标签。
		if _, _, err := manifest.LoadVerified(ctx, oep, old.Descriptor.Digest.String(), old.Roots); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("artifact shape", func(t *testing.T) {
		body := mustEncode(t, good.Manifest)
		cases := []struct {
			name   string
			push   func(t *testing.T, repo oci.Target) ocispec.Descriptor
			expect error
		}{
			{"wrong artifactType", func(t *testing.T, repo oci.Target) ocispec.Descriptor {
				return mustPush(t, repo, "application/vnd.example.other", []oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: body}})
			}, manifest.ErrMalformed},
			{"two layers", func(t *testing.T, repo oci.Target) ocispec.Descriptor {
				return mustPush(t, repo, oci.ArtifactTypeReleaseManifest, []oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: body}, {MediaType: oci.MediaTypeReleaseManifest, Data: []byte("{}")}})
			}, manifest.ErrMalformed},
			{"wrong layer type", func(t *testing.T, repo oci.Target) ocispec.Descriptor {
				return mustPush(t, repo, oci.ArtifactTypeReleaseManifest, []oci.Layer{{MediaType: "application/json", Data: body}})
			}, manifest.ErrMalformed},
			{"oversized layer", func(t *testing.T, repo oci.Target) ocispec.Descriptor {
				big := append([]byte(`{"x":"`), make([]byte, manifest.MaxLayerBytes)...)
				return mustPush(t, repo, oci.ArtifactTypeReleaseManifest, []oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: big}})
			}, manifest.ErrMalformed},
			{"unknown field", func(t *testing.T, repo oci.Target) ocispec.Descriptor {
				bad := []byte(strings.Replace(string(body), `"channel"`, `"extra":1,"channel"`, 1))
				return mustPush(t, repo, oci.ArtifactTypeReleaseManifest, []oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: bad}})
			}, manifest.ErrInvalid},
			{"invalid content", func(t *testing.T, repo oci.Target) ocispec.Descriptor {
				m := *good.Manifest
				m.Channel = "subscription"
				return mustPush(t, repo, oci.ArtifactTypeReleaseManifest, []oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: mustEncode(t, &m)}})
			}, manifest.ErrInvalid},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				lep, err := oci.NewLayout(t.TempDir(), true)
				if err != nil {
					t.Fatal(err)
				}
				repo, err := lep.Repo(manifest.Repository)
				if err != nil {
					t.Fatal(err)
				}
				desc := c.push(t, repo)
				if err := repo.Tag(ctx, desc, "v0.3.0"); err != nil {
					t.Fatal(err)
				}
				if _, err := sign.SignArtifact(ctx, repo, desc, keys.Root); err != nil {
					t.Fatal(err)
				}
				_, _, err = manifest.LoadVerified(ctx, lep, "v0.3.0", good.Roots)
				if !errors.Is(err, c.expect) {
					t.Fatalf("err = %v, want %v", err, c.expect)
				}
			})
		}
	})
	t.Run("tampered layer in layout", func(t *testing.T) {
		r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{Keys: &keys, OSRepos: []string{}})
		lep := r.Endpoint(t, r.BasePackage())
		var om ocispec.Manifest
		repo, _ := lep.Repo(manifest.Repository)
		if _, err := oci.FetchJSON(ctx, repo, r.Descriptor, &om); err != nil {
			t.Fatal(err)
		}
		blob := filepath.Join(lep.Layout, "blobs", "sha256", om.Layers[0].Digest.Encoded())
		b, err := os.ReadFile(blob)
		if err != nil {
			t.Fatal(err)
		}
		b[len(b)/2] ^= 0x01
		// oras-go 把 blob 写成只读。
		if err := os.Chmod(blob, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(blob, b, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := manifest.LoadVerified(ctx, lep, "v0.3.0", r.Roots); !errors.Is(err, manifest.ErrMalformed) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestSignerMaterial(t *testing.T) {
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{OSRepos: []string{}})
	m := *r.Manifest
	nb := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	na := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	m.Signers.Artifacts = append([]manifest.PublicKey(nil), m.Signers.Artifacts...)
	m.Signers.Artifacts[0].NotBefore, m.Signers.Artifacts[0].NotAfter = &nb, &na
	extOnly := manifesttest.Signer(t, "ext-only", manifesttest.NewKeypair(t))
	extOnly.Uses = []string{manifest.UseExtensions}
	m.Signers.Artifacts = append(m.Signers.Artifacts, extOnly)
	mat, err := m.SignerMaterial()
	if err != nil {
		t.Fatal(err)
	}
	// 发布验签不看有效期；只用于扩展的钥匙不参与发布验签。
	if len(mat.Keys) != 1 || mat.Keys[0].ID != manifesttest.ReleaseKeyID || !mat.Keys[0].NotBefore.IsZero() || !mat.Keys[0].NotAfter.IsZero() {
		t.Fatalf("material = %+v", mat.Keys)
	}
}

func mustEncode(t *testing.T, m *manifest.Manifest) []byte {
	t.Helper()
	b, err := manifest.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustPush(t *testing.T, repo oci.Target, artifactType string, layers []oci.Layer) ocispec.Descriptor {
	t.Helper()
	d, err := oci.PushArtifact(context.Background(), repo, artifactType, layers, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func pushManifest(t *testing.T, ep oci.Endpoint, body []byte, tag string, root *sign.Keypair) ocispec.Descriptor {
	t.Helper()
	ctx := context.Background()
	repo, err := ep.Repo(manifest.Repository)
	if err != nil {
		t.Fatal(err)
	}
	desc := mustPush(t, repo, oci.ArtifactTypeReleaseManifest, []oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: body}})
	if err := repo.Tag(ctx, desc, tag); err != nil {
		t.Fatal(err)
	}
	if root != nil {
		if _, err := sign.SignArtifact(ctx, repo, desc, root); err != nil {
			t.Fatal(err)
		}
	}
	return desc
}
