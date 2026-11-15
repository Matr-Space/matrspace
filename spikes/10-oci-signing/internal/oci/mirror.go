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
	"context"
	"fmt"
	"io"
	"log"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
)

// MirrorReport 记录一次镜像做了什么。
type MirrorReport struct {
	Repo          string            `json:"repo"`
	Tags          map[string]string `json:"tags"`
	Referrers     []string          `json:"referrers"`
	TargetHasAPI  bool              `json:"targetHasReferrersAPI"`
	ProbeStatus   int               `json:"probeStatus"`
	SkippedTags   []string          `json:"skippedTags,omitempty"`
	ReferrerFound map[string]string `json:"referrerSource"`
}

// Mirror 是 `matrctl ext mirror` 最小形态的原型（RFC 0003 §4.6、§14.1）：
// 复制每个标签指向的 index（含全部子项与层），探测目标仓库的 Referrers API，再复制 index 的全部 referrer；
// 目标仓库不提供 Referrers API 时由客户端（oras-go）写回退标签。仓库自带的同步功能不参与。
func Mirror(ctx context.Context, src, dst Endpoint, srcName, dstName string, onlyTags []string, logw io.Writer) (MirrorReport, error) {
	lg := log.New(logw, "mirror ", 0)
	rep := MirrorReport{Repo: srcName + " -> " + dstName, Tags: map[string]string{}, ReferrerFound: map[string]string{}}
	s, _, err := src.Repo(srcName)
	if err != nil {
		return rep, err
	}
	d, dRemote, err := dst.Repo(dstName)
	if err != nil {
		return rep, err
	}
	tags := onlyTags
	if len(tags) == 0 {
		all, err := Tags(ctx, s)
		if err != nil {
			return rep, fmt.Errorf("list tags of %s: %w", srcName, err)
		}
		for _, t := range all {
			// 回退标签按目标仓库的能力重新生成，不照搬。
			if FallbackTagRE.MatchString(t) {
				rep.SkippedTags = append(rep.SkippedTags, t)
				continue
			}
			tags = append(tags, t)
		}
	}
	probed := false
	for _, tag := range tags {
		desc, err := s.Resolve(ctx, tag)
		if err != nil {
			return rep, fmt.Errorf("resolve %s:%s: %w", srcName, tag, err)
		}
		// 1. index 与它引用的全部子项、层（oras-go 按 digest 与大小核对每个节点）。
		if err := oras.CopyGraph(ctx, s, d, desc, oras.DefaultCopyGraphOptions); err != nil {
			return rep, fmt.Errorf("copy %s:%s: %w", srcName, tag, err)
		}
		if err := d.Tag(ctx, desc, tag); err != nil {
			return rep, fmt.Errorf("tag %s:%s: %w", dstName, tag, err)
		}
		rep.Tags[tag] = desc.Digest.String()
		lg.Printf("%s:%s -> %s/%s:%s %s", srcName, tag, dst, dstName, tag, desc.Digest)
		// 2. 在目标仓库里已有这个 index 之后探测 Referrers API（仓库不存在时有的实现回 404，会误判），
		//    把结果告诉 oras-go：有 API 时不写回退标签，没有时由它维护回退标签。
		if !probed && dRemote != nil {
			ok, st, err := dst.ProbeReferrersAPI(ctx, dstName, desc.Digest)
			if err != nil {
				return rep, fmt.Errorf("probe referrers api: %w", err)
			}
			rep.TargetHasAPI, rep.ProbeStatus = ok, st
			if err := dRemote.SetReferrersCapability(ok); err != nil {
				return rep, err
			}
			probed = true
			lg.Printf("%s/%s referrers API: %v (HTTP %d)", dst, dstName, ok, st)
		}
		// 3. 全部 referrer（签名，以及签名的 referrer）。
		if err := mirrorReferrers(ctx, src, srcName, s, d, desc, &rep, lg, map[digest.Digest]bool{}); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

func mirrorReferrers(ctx context.Context, src Endpoint, srcName string, s, d oras.Target, subject ocispec.Descriptor, rep *MirrorReport, lg *log.Logger, seen map[digest.Digest]bool) error {
	rr, err := src.Discover(ctx, srcName, subject)
	if err != nil {
		return fmt.Errorf("discover referrers of %s: %w", subject.Digest, err)
	}
	for _, r := range rr.All() {
		if seen[r.Digest] {
			continue
		}
		seen[r.Digest] = true
		if err := oras.CopyGraph(ctx, s, d, r, oras.DefaultCopyGraphOptions); err != nil {
			return fmt.Errorf("copy referrer %s: %w", r.Digest, err)
		}
		rep.Referrers = append(rep.Referrers, r.Digest.String())
		rep.ReferrerFound[r.Digest.String()] = rr.Source()
		lg.Printf("  referrer %s (%s) via %s", r.Digest, r.ArtifactType, rr.Source())
		if err := mirrorReferrers(ctx, src, srcName, s, d, r, rep, lg, seen); err != nil {
			return err
		}
	}
	return nil
}
