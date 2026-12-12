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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// docker 的 manifest 类型：上游镜像的平台 manifest 可能是 schema 2。
const (
	mediaTypeDockerManifest     = manifest.MediaTypeDockerManifest
	mediaTypeDockerManifestList = "application/vnd.docker.distribution.manifest.list.v2+json"
)

// DefaultMaxNodes 是 VerifyGraph 一次走过的节点数上限。
const DefaultMaxNodes = 100000

// ErrMissing 表示图里的某个节点不在存储里。
var ErrMissing = errors.New("stage: content missing")

// GraphOptions 控制 VerifyGraph。
type GraphOptions struct {
	// Deep 为真时逐个读 blob 核对 digest 与大小（matrctl mirror verify 的默认）；为假时只确认 blob 存在
	// （--shallow，用于刚推送完的快速检查）。manifest 与 index 两种模式都取回核对，因为要靠它们找子节点。
	Deep bool
	// Hashed 记下本次运行里已经深度核对过的 blob（digest → struct{}），多次调用共用，同一个层只读一遍；
	// 已核对过的 blob 再遇到时只确认存在（远端仓库按仓库授权，别的仓库里有不代表这里有）。可以为 nil。
	Hashed *sync.Map
	// MaxNodes 是节点数上限；0 取 DefaultMaxNodes。
	MaxNodes int
}

// GraphStats 是一次 VerifyGraph 的统计。
type GraphStats struct {
	Manifests   int   `json:"manifests"`
	Blobs       int   `json:"blobs"`
	BytesHashed int64 `json:"bytesHashed"`
}

// Storage 是 VerifyGraph 需要的存储：能取内容、能判断内容在不在（oci.Target 与 layout 都是）。
type Storage interface {
	content.Fetcher
	Exists(ctx context.Context, target ocispec.Descriptor) (bool, error)
}

// IsManifest 判断媒体类型是不是 manifest 或 index（OCI 或 docker schema 2）。
func IsManifest(mediaType string) bool {
	switch mediaType {
	case ocispec.MediaTypeImageManifest, ocispec.MediaTypeImageIndex, mediaTypeDockerManifest, mediaTypeDockerManifestList:
		return true
	}
	return false
}

// VerifyGraph 从 root 出发走遍它引用的全部节点（index 的子项、manifest 的 config 与层；不沿 subject 往上走，
// 签名与 SBOM 由调用方另行核对）：manifest 与 index 取回并核对 digest 与大小，blob 在 Deep 时读一遍核对，
// 否则只确认存在。内容对不上返回 ErrContentMismatch，缺失返回 ErrMissing。
func VerifyGraph(ctx context.Context, s Storage, root ocispec.Descriptor, o GraphOptions) (GraphStats, error) {
	var st GraphStats
	maxNodes := o.MaxNodes
	if maxNodes <= 0 {
		maxNodes = DefaultMaxNodes
	}
	local := oci.IsLocal(s)
	type node struct {
		d      ocispec.Descriptor
		parent digest.Digest
	}
	queue := []node{{d: root}}
	seen := map[digest.Digest]bool{}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if seen[n.d.Digest] {
			continue
		}
		seen[n.d.Digest] = true
		if len(seen) > maxNodes {
			return st, fmt.Errorf("%w: the graph of %s has more than %d nodes", ErrSizeLimit, root.Digest, maxNodes)
		}
		where := n.d.Digest.String()
		if n.parent != "" {
			where += " (referenced by " + n.parent.String() + ")"
		}
		if n.d.Digest.Algorithm() != digest.SHA256 || n.d.Digest.Validate() != nil || n.d.Size < 0 {
			return st, fmt.Errorf("%w: descriptor %s", ErrMalformed, where)
		}
		if IsManifest(n.d.MediaType) {
			children, err := successors(ctx, s, n.d, local)
			if err != nil {
				return st, fmt.Errorf("stage: %s: %w", where, err)
			}
			st.Manifests++
			for _, c := range children {
				queue = append(queue, node{d: c, parent: n.d.Digest})
			}
			continue
		}
		st.Blobs++
		if o.Deep {
			if _, done := loadHashed(o.Hashed, n.d.Digest); !done {
				if err := hashBlob(ctx, s, n.d, local); err != nil {
					return st, fmt.Errorf("stage: %s: %w", where, err)
				}
				st.BytesHashed += n.d.Size
				if o.Hashed != nil {
					o.Hashed.Store(n.d.Digest, struct{}{})
				}
				continue
			}
		}
		ok, err := s.Exists(ctx, n.d)
		if err != nil {
			return st, fmt.Errorf("stage: %s: %w", where, err)
		}
		if !ok {
			return st, fmt.Errorf("%w: %s", ErrMissing, where)
		}
	}
	return st, nil
}

func loadHashed(m *sync.Map, d digest.Digest) (any, bool) {
	if m == nil {
		return nil, false
	}
	return m.Load(d)
}

// successors 取回一个 manifest 或 index，返回它的子节点。JSON 里写的媒体类型与描述符不一致时拒绝：digest
// 相同而解读不同，说明描述符被改过。
func successors(ctx context.Context, f content.Fetcher, d ocispec.Descriptor, local bool) ([]ocispec.Descriptor, error) {
	b, err := oci.FetchJSON(ctx, f, d, nil)
	if err != nil {
		return nil, classifyFetch(err, local)
	}
	var v struct {
		MediaType string               `json:"mediaType"`
		Config    *ocispec.Descriptor  `json:"config"`
		Layers    []ocispec.Descriptor `json:"layers"`
		Manifests []ocispec.Descriptor `json:"manifests"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if v.MediaType != "" && v.MediaType != d.MediaType {
		return nil, fmt.Errorf("%w: content declares %q, the descriptor says %q", ErrMalformed, v.MediaType, d.MediaType)
	}
	switch d.MediaType {
	case ocispec.MediaTypeImageIndex, mediaTypeDockerManifestList:
		if v.Config != nil || len(v.Layers) > 0 {
			return nil, fmt.Errorf("%w: an index with config or layers", ErrMalformed)
		}
		return v.Manifests, nil
	}
	if v.Config == nil || len(v.Manifests) > 0 {
		return nil, fmt.Errorf("%w: a manifest without config or with manifests", ErrMalformed)
	}
	return append([]ocispec.Descriptor{*v.Config}, v.Layers...), nil
}

// hashBlob 读一遍 blob 核对 digest 与大小。
func hashBlob(ctx context.Context, f content.Fetcher, d ocispec.Descriptor, local bool) error {
	rc, err := f.Fetch(ctx, d)
	if err != nil {
		return classifyFetch(err, local)
	}
	defer rc.Close()
	vr := content.NewVerifyReader(rc, d)
	if _, err := io.Copy(io.Discard, vr); err != nil {
		return classifyFetch(err, local)
	}
	if err := vr.Verify(); err != nil {
		return classifyFetch(err, true)
	}
	return nil
}

func classifyFetch(err error, local bool) error {
	if errors.Is(err, errdef.ErrNotFound) {
		return fmt.Errorf("%w: %w", ErrMissing, err)
	}
	return fetchErr("content", err, local)
}
