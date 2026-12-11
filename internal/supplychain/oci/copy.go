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

package oci

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/errdef"
)

// ErrTagConflict 表示目标仓库里的标签已指向另一个 digest。
var ErrTagConflict = errors.New("oci: tag already points to a different digest")

// CopyOptions 控制一次复制。
type CopyOptions struct {
	// Concurrency 是 oras-go 复制一个图时的并发数；0 取 oras-go 的默认值。
	Concurrency int
	// OverwriteTags 为真时目标标签已指向别的 digest 也改指过来；默认报 ErrTagConflict。
	OverwriteTags bool
	// SkipReferrers 为真时只复制制品本身，不复制签名、SBOM 等 referrer。
	SkipReferrers bool
}

// ReferrerCopy 是复制过的一个 referrer。
type ReferrerCopy struct {
	Subject      digest.Digest `json:"subject"`
	Digest       digest.Digest `json:"digest"`
	ArtifactType string        `json:"artifactType,omitempty"`
	// Source 是在源里找到它的路（ReferrersReport.Source）。
	Source string `json:"source"`
}

// CopyReport 记下一次 CopyArtifact 做了什么。
type CopyReport struct {
	Source string        `json:"source"`
	Target string        `json:"target"`
	Tag    string        `json:"tag,omitempty"`
	Digest digest.Digest `json:"digest"`
	// Copied、Skipped、Mounted 是节点数（manifest、index、config、层），BytesCopied 是实际传输的字节数。
	// 重复运行时 Copied 与 BytesCopied 为 0。
	Copied      int   `json:"copied"`
	Skipped     int   `json:"skipped"`
	Mounted     int   `json:"mounted"`
	BytesCopied int64 `json:"bytesCopied"`
	// Referrers 是复制过的 referrer（含 referrer 的 referrer）。
	Referrers []ReferrerCopy `json:"referrers,omitempty"`
	// TargetReferrersAPI 是目标仓库探测到的 Referrers API 能力；layout 目标为 nil。
	TargetReferrersAPI *bool `json:"targetReferrersAPI,omitempty"`
}

func (r *CopyReport) counters() (oras.CopyGraphOptions, func() (copied, skipped, mounted int, bytes int64)) {
	var mu sync.Mutex
	var c, s, m int
	var b int64
	o := oras.DefaultCopyGraphOptions
	o.PostCopy = func(_ context.Context, d ocispec.Descriptor) error {
		mu.Lock()
		defer mu.Unlock()
		c++
		b += d.Size
		return nil
	}
	o.OnCopySkipped = func(_ context.Context, _ ocispec.Descriptor) error {
		mu.Lock()
		defer mu.Unlock()
		s++
		return nil
	}
	o.OnMounted = func(_ context.Context, _ ocispec.Descriptor) error {
		mu.Lock()
		defer mu.Unlock()
		m++
		return nil
	}
	return o, func() (int, int, int, int64) {
		mu.Lock()
		defer mu.Unlock()
		return c, s, m, b
	}
}

// CopyArtifact 把源仓库 srcRepo 里的 desc（连同它引用的全部 manifest、config 与层）复制到目标仓库
// dstRepo，tag 非空时在目标打上标签，然后递归复制它的全部 referrer。digest 不变。
//
// 顺序沿用验证 10 的原型（RFC 0003 §14.1）：先复制制品，再在目标仓库已存在之后探测一次 Referrers API
// 并告诉 oras-go，最后复制 referrer；目标没有 API 时由 oras-go 维护回退标签。同一仓库内的再次运行
// 不重传任何内容（oras-go 先查目标是否已有每个节点）。
func CopyArtifact(ctx context.Context, src, dst Endpoint, srcRepo, dstRepo string, desc ocispec.Descriptor, tag string, o CopyOptions) (CopyReport, error) {
	rep := CopyReport{Source: src.RepoRef(srcRepo), Target: dst.RepoRef(dstRepo), Tag: tag, Digest: desc.Digest}
	s, err := src.Repo(srcRepo)
	if err != nil {
		return rep, err
	}
	d, err := dst.Repo(dstRepo)
	if err != nil {
		return rep, err
	}
	if tag != "" {
		cur, err := d.Resolve(ctx, tag)
		switch {
		case err == nil:
			if cur.Digest != desc.Digest && !o.OverwriteTags {
				return rep, fmt.Errorf("%w: %s:%s is %s, want %s", ErrTagConflict, rep.Target, tag, cur.Digest, desc.Digest)
			}
		case errors.Is(err, errdef.ErrNotFound) || isNameUnknown(err):
		default:
			return rep, fmt.Errorf("oci: resolve %s:%s: %w", rep.Target, tag, err)
		}
	}

	gopts, counts := rep.counters()
	if o.Concurrency > 0 {
		gopts.Concurrency = o.Concurrency
	}
	if !src.IsLayout() && !dst.IsLayout() && src.Registry == dst.Registry && src.RepoPath(srcRepo) != dst.RepoPath(dstRepo) {
		// 同一个仓库服务内跨仓库复制：先尝试挂载（cross-repo blob mount），不支持时 oras-go 退回上传。
		from := src.RepoPath(srcRepo)
		gopts.MountFrom = func(context.Context, ocispec.Descriptor) ([]string, error) { return []string{from}, nil }
	}
	if err := oras.CopyGraph(ctx, s, d, desc, gopts); err != nil {
		return rep, fmt.Errorf("oci: copy %s@%s to %s: %w", rep.Source, desc.Digest, rep.Target, err)
	}
	if tag != "" {
		if err := d.Tag(ctx, desc, tag); err != nil {
			return rep, fmt.Errorf("oci: tag %s:%s: %w", rep.Target, tag, err)
		}
	}

	if !dst.IsLayout() {
		ok, err := dst.ProbeReferrersAPI(ctx, dstRepo, desc)
		if err != nil {
			return rep, err
		}
		rep.TargetReferrersAPI = &ok
		// 重新打开：复制制品时 oras-go 可能已自行认定了能力；新实例带上探测结果。
		if d, err = dst.Repo(dstRepo); err != nil {
			return rep, err
		}
	}
	if !o.SkipReferrers {
		rc := referrerCopier{src: src, srcRepo: srcRepo, s: s, d: d, dstFallback: rep.TargetReferrersAPI != nil && !*rep.TargetReferrersAPI, gopts: gopts, rep: &rep, seen: map[digest.Digest]bool{}}
		if err := rc.copy(ctx, desc); err != nil {
			return rep, err
		}
	}
	rep.Copied, rep.Skipped, rep.Mounted, rep.BytesCopied = counts()
	return rep, nil
}

type referrerCopier struct {
	src         Endpoint
	srcRepo     string
	s, d        Target
	dstFallback bool
	gopts       oras.CopyGraphOptions
	rep         *CopyReport
	seen        map[digest.Digest]bool
}

func (c *referrerCopier) copy(ctx context.Context, subject ocispec.Descriptor) error {
	rr, err := c.src.Discover(ctx, c.srcRepo, subject)
	if err != nil {
		return err
	}
	for _, r := range rr.All() {
		if c.seen[r.Digest] {
			continue
		}
		c.seen[r.Digest] = true
		existed, err := c.d.Exists(ctx, r)
		if err != nil {
			return fmt.Errorf("oci: check referrer %s in %s: %w", r.Digest, c.rep.Target, err)
		}
		if err := oras.CopyGraph(ctx, c.s, c.d, r, c.gopts); err != nil {
			return fmt.Errorf("oci: copy referrer %s: %w", r.Digest, err)
		}
		if existed && c.dstFallback {
			// 目标没有 API 而 referrer 早已在目标里（例如经 Harbor 复制推过去的签名，验证 10 §5.9）：
			// oras-go 跳过了已有的 manifest，回退索引里可能没有它。重推一次 manifest，oras-go 会把它
			// 补进回退索引（已在索引里时不改动）。
			b, err := FetchJSON(ctx, c.s, r, nil)
			if err != nil {
				return fmt.Errorf("oci: fetch referrer %s: %w", r.Digest, err)
			}
			if err := c.d.Push(ctx, r, bytes.NewReader(b)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
				return fmt.Errorf("oci: re-index referrer %s: %w", r.Digest, err)
			}
		}
		c.rep.Referrers = append(c.rep.Referrers, ReferrerCopy{Subject: subject.Digest, Digest: r.Digest, ArtifactType: r.ArtifactType, Source: rr.Source()})
		// referrer 也可能有 referrer（例如 SBOM 的签名）。
		if err := c.copy(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// MirrorReport 记下一次 MirrorRepository 做了什么。
type MirrorReport struct {
	Source string `json:"source"`
	Target string `json:"target"`
	// Tags 是复制过的标签与它们的 digest。
	Tags map[string]digest.Digest `json:"tags"`
	// SkippedTags 是源里跳过的回退标签（按目标的能力重新生成）。
	SkippedTags []string     `json:"skippedTags,omitempty"`
	Artifacts   []CopyReport `json:"artifacts"`
}

// MirrorRepository 把源仓库的标签（tags 为空时是全部标签，滤掉回退标签）逐个经 CopyArtifact 复制到目标，
// 是 matrctl ext mirror 的最小形态（RFC 0003 §14.1）。
func MirrorRepository(ctx context.Context, src, dst Endpoint, srcRepo, dstRepo string, tags []string, o CopyOptions) (MirrorReport, error) {
	rep := MirrorReport{Source: src.RepoRef(srcRepo), Target: dst.RepoRef(dstRepo), Tags: map[string]digest.Digest{}}
	s, err := src.Repo(srcRepo)
	if err != nil {
		return rep, err
	}
	if len(tags) == 0 {
		err := s.Tags(ctx, "", func(all []string) error {
			for _, t := range all {
				if FallbackTagRE.MatchString(t) {
					rep.SkippedTags = append(rep.SkippedTags, t)
					continue
				}
				tags = append(tags, t)
			}
			return nil
		})
		if err != nil {
			return rep, fmt.Errorf("oci: list tags of %s: %w", rep.Source, err)
		}
	}
	for _, tag := range tags {
		desc, err := s.Resolve(ctx, tag)
		if err != nil {
			return rep, fmt.Errorf("oci: resolve %s:%s: %w", rep.Source, tag, err)
		}
		cr, err := CopyArtifact(ctx, src, dst, srcRepo, dstRepo, desc, tag, o)
		rep.Artifacts = append(rep.Artifacts, cr)
		if err != nil {
			return rep, err
		}
		rep.Tags[tag] = desc.Digest
	}
	return rep, nil
}
