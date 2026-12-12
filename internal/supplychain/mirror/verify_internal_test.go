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

package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/stage"
)

// checkTop 与 Validate、stage 用同一套规则：docker schema 2 的镜像按 config 认 artifactType；文件类制品的层
// 必须与种类配套。这里直接构造内容，不经过签名的清单（清单校验会先挡住一部分写法）。
func TestCheckTop(t *testing.T) {
	ctx := context.Background()
	ep, err := oci.NewLayout(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}

	// docker schema 2 的平台 manifest：没有 artifactType 字段。
	img, err := ep.Repo("images/registry.k8s.io/coredns/coredns")
	if err != nil {
		t.Fatal(err)
	}
	cfgJSON, err := json.Marshal(ocispec.Image{Platform: ocispec.Platform{OS: "linux", Architecture: "amd64"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := oci.PushBlob(ctx, img, manifest.MediaTypeDockerImageConfig, cfgJSON)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := oci.PushBlob(ctx, img, "application/vnd.docker.image.rootfs.diff.tar.gzip", []byte("layer"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": manifest.MediaTypeDockerManifest,
		"config": cfg, "layers": []ocispec.Descriptor{layer}})
	if err != nil {
		t.Fatal(err)
	}
	dd, err := oci.PushBlob(ctx, img, manifest.MediaTypeDockerManifest, body)
	if err != nil {
		t.Fatal(err)
	}
	dockerImage := func(artifactType string) manifest.Artifact {
		return manifest.Artifact{Name: "image/coredns", Kind: manifest.KindImage, Platform: "linux/amd64",
			Digest: dd.Digest, MediaType: dd.MediaType, Size: dd.Size, ArtifactType: artifactType}
	}

	// 主机二进制夹带一个离线软件源层；离线软件源有两层。
	files := func(repository, kind, artifactType string, layers ...oci.Layer) (oci.Target, manifest.Artifact) {
		repo, err := ep.Repo(repository)
		if err != nil {
			t.Fatal(err)
		}
		d, err := oci.PushArtifact(ctx, repo, artifactType, layers, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return repo, manifest.Artifact{Name: kind + "/test", Kind: kind, Digest: d.Digest, MediaType: d.MediaType, Size: d.Size, ArtifactType: artifactType}
	}
	osrepoLayer := manifesttest.ArchiveLayer(t, oci.MediaTypeOSRepoLayer, "", []oci.File{{Name: "etc/cron.d/job", Data: []byte("x")}})
	fileLayer := manifesttest.FileLayer(t, "kubeadm", 0o755, []byte("x"))
	hbRepo, hbStray := files("host/binaries", manifest.KindHostBinaries, oci.ArtifactTypeHostBinaries, fileLayer, osrepoLayer)
	_, hbGood := files("host/binaries", manifest.KindHostBinaries, oci.ArtifactTypeHostBinaries, fileLayer)
	osRepo, osTwo := files("host/osrepo", manifest.KindOSRepo, oci.ArtifactTypeOSRepo, osrepoLayer, osrepoLayer)

	cases := []struct {
		name string
		repo oci.Target
		a    manifest.Artifact
		want error
	}{
		{"docker image recorded with its config type", img, dockerImage(manifest.MediaTypeDockerImageConfig), nil},
		{"docker image without artifactType", img, dockerImage(""), nil},
		{"docker image recorded with the OCI config type", img, dockerImage(ocispec.MediaTypeImageConfig), stage.ErrMalformed},
		{"host binaries", hbRepo, hbGood, nil},
		{"host binaries with an osrepo layer", hbRepo, hbStray, stage.ErrMalformed},
		{"osrepo with two layers", osRepo, osTwo, stage.ErrMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkTop(ctx, c.repo, c.a)
			if (c.want == nil && err != nil) || (c.want != nil && !errors.Is(err, c.want)) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}
