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

package stage

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// ErrHostImagesMismatch 表示系统镜像包的 index 与版本清单对不上：子项不是清单列出的那些镜像，或规范名不同。
var ErrHostImagesMismatch = errors.New("stage: host-images index does not match the release manifest")

// Image 是系统镜像包里的一个镜像。
type Image struct {
	// Name 是镜像制品的名字，如 image/kube-apiserver。
	Name string
	// Canonical 是导入 containerd 用的规范名（决定 K-100）。
	Canonical string
	// Descriptor 是 linux/<架构> 平台 manifest 的描述符。
	Descriptor ocispec.Descriptor
	Roles      []string
}

// ImageSet 是落到本机的系统镜像包。
type ImageSet struct {
	// Artifact 是 host-images 制品。
	Artifact manifest.Artifact
	// Kubernetes 是这包镜像对应的 Kubernetes 版本。
	Kubernetes string
	// Dir 是本机 OCI layout 的目录。
	Dir string
	// Index 是系统镜像包 index 的描述符。
	Index ocispec.Descriptor
	// Images 按清单 hostImages.images 的顺序。
	Images []Image
	// Store 读这个 layout 的内容，交给 hostops.ImportImages。
	Store content.ReadOnlyStorage
}

// StageImages 把版本清单 m 里名为 hostImagesName 的系统镜像包从端点 ep 复制进本机目录 dir 的 OCI layout
// （RFC 0004 §7.3 第 4 步：主机 agent 用 /var/lib/matr-hostagent/artifacts/<digest>，按内容寻址），供
// hostops.ImportImages 以规范名导入并钉住（RFC 0004 §7.4）。
//
// index 按清单里的 digest 取回，它的子项必须恰好是清单 hostImages.images 列出的镜像制品（digest、媒体类型
// 与大小相同），每个子项的 io.containerd.image.name 注解等于该镜像的规范名。复制之后把本机 layout 里的
// 整张图再深度核对一遍：dir 里早先就有的 blob 复制时被跳过，也要确认它们没被改过。dir 可以已经是一个
// layout（重复运行只补缺的内容）。
//
// layout 直接建在 dir 里，按内容寻址的目录名由调用方给出（lc §9.7.3 第 5 步的调用方式）；实现规格
// supplychain §10 原写的 dir/<digest>/oci 由调用方传 artifacts/<digest> 得到同样的效果。
func StageImages(ctx context.Context, ep oci.Endpoint, m *manifest.Manifest, hostImagesName, dir string) (*ImageSet, error) {
	a, ok := m.FindArtifact(hostImagesName)
	if !ok {
		return nil, fmt.Errorf("%w: no artifact %q in the release manifest", ErrMalformed, hostImagesName)
	}
	if a.Kind != manifest.KindHostImages || a.HostImages == nil || a.MediaType != ocispec.MediaTypeImageIndex {
		return nil, fmt.Errorf("%w: %s is not a host-images artifact", ErrMalformed, a.Name)
	}
	set := &ImageSet{Artifact: *a, Kubernetes: a.HostImages.Kubernetes, Dir: dir, Index: a.Descriptor()}
	want := map[digest.Digest]Image{}
	for _, n := range a.HostImages.Images {
		img, ok := m.FindArtifact(n)
		if !ok || img.Kind != manifest.KindImage || img.Image == nil {
			return nil, fmt.Errorf("%w: %s lists %q, which is not an image artifact", ErrMalformed, a.Name, n)
		}
		im := Image{Name: img.Name, Canonical: img.Image.Canonical, Roles: img.Roles,
			Descriptor: ocispec.Descriptor{MediaType: img.MediaType, Digest: img.Digest, Size: img.Size}}
		want[img.Digest] = im
		set.Images = append(set.Images, im)
	}

	src, err := ep.Repo(a.Repository)
	if err != nil {
		return nil, err
	}
	if err := checkHostImagesIndex(ctx, src, *a, want); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("stage: %w", err)
	}
	local, err := oci.NewLayout(dir, true)
	if err != nil {
		return nil, err
	}
	// 本机 layout 是自己的：标签已指向别的 digest（同一目录装过另一次构建）时改指过来。
	if _, err := oci.CopyArtifact(ctx, ep, local, a.Repository, a.Repository, a.Descriptor(), a.Tag,
		oci.CopyOptions{SkipReferrers: true, OverwriteTags: true}); err != nil {
		return nil, classifyFetch(err, oci.IsLocal(src))
	}
	dst, err := local.Repo(a.Repository)
	if err != nil {
		return nil, err
	}
	if _, err := VerifyGraph(ctx, dst, a.Descriptor(), GraphOptions{Deep: true}); err != nil {
		return nil, fmt.Errorf("stage: staged %s in %s: %w", a.Name, dir, err)
	}
	set.Store = dst
	return set, nil
}

// checkHostImagesIndex 取回系统镜像包的 index 并与清单比对。
func checkHostImagesIndex(ctx context.Context, f content.Fetcher, a manifest.Artifact, want map[digest.Digest]Image) error {
	var idx ocispec.Index
	if _, err := oci.FetchJSON(ctx, f, a.Descriptor(), &idx); err != nil {
		return classifyFetch(err, oci.IsLocal(f))
	}
	return CheckHostImagesIndex(idx, a, want)
}

// CheckHostImagesIndex 比对系统镜像包的 index 与清单：artifactType、子项集合、每个子项的描述符与规范名。
// want 按镜像 digest 索引。
func CheckHostImagesIndex(idx ocispec.Index, a manifest.Artifact, want map[digest.Digest]Image) error {
	if idx.MediaType != ocispec.MediaTypeImageIndex || idx.ArtifactType != oci.ArtifactTypeHostImages {
		return fmt.Errorf("%w: %s is %q/%q", ErrHostImagesMismatch, a.Name, idx.MediaType, idx.ArtifactType)
	}
	if len(idx.Manifests) != len(want) {
		return fmt.Errorf("%w: %s has %d children, the release manifest lists %d images", ErrHostImagesMismatch, a.Name, len(idx.Manifests), len(want))
	}
	seen := map[digest.Digest]bool{}
	for _, c := range idx.Manifests {
		im, ok := want[c.Digest]
		if !ok || seen[c.Digest] {
			return fmt.Errorf("%w: %s has child %s, which the release manifest does not list for it", ErrHostImagesMismatch, a.Name, c.Digest)
		}
		seen[c.Digest] = true
		if c.MediaType != im.Descriptor.MediaType || c.Size != im.Descriptor.Size {
			return fmt.Errorf("%w: child %s of %s is %s/%d, the release manifest says %s/%d", ErrHostImagesMismatch,
				c.Digest, a.Name, c.MediaType, c.Size, im.Descriptor.MediaType, im.Descriptor.Size)
		}
		if got := c.Annotations[oci.AnnotationContainerdName]; got != im.Canonical {
			return fmt.Errorf("%w: child %s of %s is named %q, the release manifest says %q", ErrHostImagesMismatch, c.Digest, a.Name, got, im.Canonical)
		}
	}
	return nil
}
