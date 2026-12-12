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
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/stage"
)

func TestStageImages(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	name := "host-images/" + manifesttest.Kubernetes
	dir := filepath.Join(t.TempDir(), "artifacts", "pack")
	set, err := stage.StageImages(ctx, ep, r.Manifest, name, dir)
	if err != nil {
		t.Fatal(err)
	}
	if set.Kubernetes != manifesttest.Kubernetes || set.Index.Digest == "" || len(set.Images) != 3 {
		t.Fatalf("set = %+v", set)
	}
	want := []string{"registry.k8s.io/kube-apiserver:" + manifesttest.Kubernetes, "registry.k8s.io/pause:3.10.1", "registry.matrspace.invalid/matrspace/matr-agent:v0.3.0"}
	for i, im := range set.Images {
		if im.Canonical != want[i] {
			t.Fatalf("image %d = %s, want %s", i, im.Canonical, want[i])
		}
		// 交给 ImportImages 的存储里有平台 manifest 与它的 config、层。
		var m ocispec.Manifest
		if _, err := oci.FetchJSON(ctx, set.Store, im.Descriptor, &m); err != nil {
			t.Fatal(err)
		}
		for _, d := range append([]ocispec.Descriptor{m.Config}, m.Layers...) {
			if _, err := content.FetchAll(ctx, set.Store, d); err != nil {
				t.Fatalf("%s: %v", d.Digest, err)
			}
		}
	}
	// 本机 layout 可以单独打开，标签与仓库里的一样。
	local, err := oci.NewLayout(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := local.Resolve(ctx, "host/images", set.Artifact.Tag); err != nil || d.Digest != set.Index.Digest {
		t.Fatalf("tag in the staged layout: %v %v", d, err)
	}
	// 重复运行只补缺的内容。
	if _, err := stage.StageImages(ctx, ep, r.Manifest, name, dir); err != nil {
		t.Fatalf("second run: %v", err)
	}
	// 本机 layout 里的 blob 被改过：重复运行时深度核对发现它。
	var cfg ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, set.Store, set.Images[0].Descriptor, &cfg); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(dir, "blobs", "sha256", cfg.Layers[0].Digest.Encoded())
	b, err := os.ReadFile(blob)
	if err != nil {
		t.Fatal(err)
	}
	b[0] ^= 0xff
	writeBlob(t, blob, b)
	if _, err := stage.StageImages(ctx, ep, r.Manifest, name, dir); !errors.Is(err, stage.ErrContentMismatch) {
		t.Fatalf("tampered staged blob: %v", err)
	}
}

func TestStageImagesFromRegistry(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	reg := ocitest.NewRegistry(t, false).Endpoint(t, "matrspace")
	a := artifact(t, r, "host-images/"+manifesttest.Kubernetes)
	if _, err := oci.CopyArtifact(ctx, ep, reg, a.Repository, a.Repository, a.Descriptor(), a.Tag, oci.CopyOptions{}); err != nil {
		t.Fatal(err)
	}
	set, err := stage.StageImages(ctx, reg, r.Manifest, a.Name, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Images) != 3 {
		t.Fatalf("images = %+v", set.Images)
	}
}

func TestStageImagesMismatch(t *testing.T) {
	ctx := context.Background()
	// 清单只列两张镜像，index 里有三张。
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{OSRepos: []string{}, Mutate: func(m *manifest.Manifest) {
		for i := range m.Artifacts {
			if m.Artifacts[i].Kind == manifest.KindHostImages {
				m.Artifacts[i].HostImages.Images = m.Artifacts[i].HostImages.Images[:2]
			}
		}
	}})
	_, err := stage.StageImages(ctx, r.Endpoint(t, r.BasePackage()), r.Manifest, "host-images/"+manifesttest.Kubernetes, t.TempDir())
	if !errors.Is(err, stage.ErrHostImagesMismatch) {
		t.Fatalf("err = %v", err)
	}
	if _, err := stage.StageImages(ctx, r.Endpoint(t, r.BasePackage()), r.Manifest, "image/pause", t.TempDir()); !errors.Is(err, stage.ErrMalformed) {
		t.Fatalf("not a pack: %v", err)
	}
}

func TestCheckHostImagesIndex(t *testing.T) {
	a := manifest.Artifact{Name: "host-images/v1.36.8"}
	d1 := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromString("1"), Size: 10}
	d2 := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromString("2"), Size: 20}
	want := map[digest.Digest]stage.Image{
		d1.Digest: {Canonical: "registry.k8s.io/pause:3.10.1", Descriptor: d1},
		d2.Digest: {Canonical: "registry.k8s.io/etcd:3.6.17-0", Descriptor: d2},
	}
	child := func(d ocispec.Descriptor, name string) ocispec.Descriptor {
		d.Annotations = map[string]string{oci.AnnotationContainerdName: name}
		return d
	}
	good := ocispec.Index{MediaType: ocispec.MediaTypeImageIndex, ArtifactType: oci.ArtifactTypeHostImages,
		Manifests: []ocispec.Descriptor{child(d1, "registry.k8s.io/pause:3.10.1"), child(d2, "registry.k8s.io/etcd:3.6.17-0")}}
	if err := stage.CheckHostImagesIndex(good, a, want); err != nil {
		t.Fatal(err)
	}
	mutations := map[string]func(*ocispec.Index){
		"artifactType":    func(i *ocispec.Index) { i.ArtifactType = "" },
		"missing child":   func(i *ocispec.Index) { i.Manifests = i.Manifests[:1] },
		"duplicate child": func(i *ocispec.Index) { i.Manifests[1] = i.Manifests[0] },
		"unknown child": func(i *ocispec.Index) {
			i.Manifests[1] = child(ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromString("3"), Size: 20}, "x")
		},
		"renamed": func(i *ocispec.Index) {
			i.Manifests[0].Annotations[oci.AnnotationContainerdName] = "evil.example/pause:3.10.1"
		},
		"size":        func(i *ocispec.Index) { i.Manifests[0].Size++ },
		"media type":  func(i *ocispec.Index) { i.Manifests[0].MediaType = ocispec.MediaTypeImageIndex },
		"no name tag": func(i *ocispec.Index) { delete(i.Manifests[1].Annotations, oci.AnnotationContainerdName) },
	}
	for name, mut := range mutations {
		idx := good
		idx.Manifests = []ocispec.Descriptor{child(d1, "registry.k8s.io/pause:3.10.1"), child(d2, "registry.k8s.io/etcd:3.6.17-0")}
		mut(&idx)
		if err := stage.CheckHostImagesIndex(idx, a, want); !errors.Is(err, stage.ErrHostImagesMismatch) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestVerifyGraph(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	a := artifact(t, r, "host-images/"+manifesttest.Kubernetes)
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		t.Fatal(err)
	}
	hashed := &sync.Map{}
	st, err := stage.VerifyGraph(ctx, repo, a.Descriptor(), stage.GraphOptions{Deep: true, Hashed: hashed})
	if err != nil {
		t.Fatal(err)
	}
	// index + 3 个平台 manifest；每个镜像一个 config、一层。
	if st.Manifests != 4 || st.Blobs != 6 || st.BytesHashed == 0 {
		t.Fatalf("stats = %+v", st)
	}
	// 共用记录时第二次不再读 blob。
	st2, err := stage.VerifyGraph(ctx, repo, a.Descriptor(), stage.GraphOptions{Deep: true, Hashed: hashed})
	if err != nil || st2.BytesHashed != 0 {
		t.Fatalf("second walk: %+v %v", st2, err)
	}
	// 删掉一个 blob：缺失。
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, repo, artifact(t, r, "image/pause").Descriptor(), &m); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ep.Layout, "blobs", "sha256", m.Config.Digest.Encoded())); err != nil {
		t.Fatal(err)
	}
	for _, deep := range []bool{true, false} {
		if _, err := stage.VerifyGraph(ctx, repo, a.Descriptor(), stage.GraphOptions{Deep: deep}); !errors.Is(err, stage.ErrMissing) {
			t.Fatalf("deep=%v: err = %v", deep, err)
		}
	}
	// 描述符的媒体类型与内容不符。
	bad := a.Descriptor()
	bad.MediaType = ocispec.MediaTypeImageManifest
	if _, err := stage.VerifyGraph(ctx, repo, bad, stage.GraphOptions{}); !errors.Is(err, stage.ErrMalformed) {
		t.Fatalf("media type mismatch: %v", err)
	}
}
