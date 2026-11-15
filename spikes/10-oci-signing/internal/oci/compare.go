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
	"encoding/json"
	"sort"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// TagCompare 是一个标签在源与目标两边的对照（矩阵第 ② 项）。
type TagCompare struct {
	Tag              string   `json:"tag"`
	SrcDigest        string   `json:"srcDigest"`
	DstDigest        string   `json:"dstDigest,omitempty"`
	DigestEqual      bool     `json:"digestEqual"`
	DstArtifactType  string   `json:"dstArtifactType,omitempty"`
	ChildrenTotal    int      `json:"childrenTotal"`
	ChildrenFetched  int      `json:"childrenFetched"`
	ChildrenMissing  []string `json:"childrenMissing,omitempty"`
	SrcReferrers     []string `json:"srcReferrers"`
	DstReferrers     []string `json:"dstReferrers"`
	MissingReferrers []string `json:"missingReferrers,omitempty"`
	DstRefSource     string   `json:"dstReferrerSource"`
	DstAPIStatus     int      `json:"dstReferrersAPIStatus"`
	DstFallbackTag   bool     `json:"dstFallbackTag"`
	Error            string   `json:"error,omitempty"`
	OK               bool     `json:"ok"`
}

// fetchTree 按 digest 取回一个 manifest 或 index 及其引用的全部节点，返回取不到的节点。
func fetchTree(ctx context.Context, t Target, d ocispec.Descriptor) (total int, missing []string) {
	total++
	b, err := FetchJSON(ctx, t, d, nil)
	if err != nil {
		return total, []string{d.Digest.String() + ": " + err.Error()}
	}
	switch d.MediaType {
	case ocispec.MediaTypeImageIndex:
		var idx ocispec.Index
		if err := json.Unmarshal(b, &idx); err != nil {
			return total, []string{d.Digest.String() + ": " + err.Error()}
		}
		for _, c := range idx.Manifests {
			n, m := fetchTree(ctx, t, c)
			total += n
			missing = append(missing, m...)
		}
	case ocispec.MediaTypeImageManifest:
		var m ocispec.Manifest
		if err := json.Unmarshal(b, &m); err != nil {
			return total, []string{d.Digest.String() + ": " + err.Error()}
		}
		for _, l := range append([]ocispec.Descriptor{m.Config}, m.Layers...) {
			total++
			if _, err := FetchJSON(ctx, t, l, nil); err != nil {
				missing = append(missing, l.Digest.String()+": "+err.Error())
			}
		}
	}
	return total, missing
}

func digests(ds []ocispec.Descriptor) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Digest.String())
	}
	sort.Strings(out)
	return out
}

// Compare 对照源与目标里同一仓库的标签：顶层 digest 是否相同，目标里子项与层是否齐全，
// 源里的 referrer 是否都能在目标里查到（经 Referrers API 或回退标签任一）。
func Compare(ctx context.Context, src, dst Endpoint, srcName, dstName string, tags []string) ([]TagCompare, error) {
	s, _, err := src.Repo(srcName)
	if err != nil {
		return nil, err
	}
	d, _, err := dst.Repo(dstName)
	if err != nil {
		return nil, err
	}
	var out []TagCompare
	for _, tag := range tags {
		c := TagCompare{Tag: tag}
		sd, err := s.Resolve(ctx, tag)
		if err != nil {
			c.Error = "src resolve: " + err.Error()
			out = append(out, c)
			continue
		}
		c.SrcDigest = sd.Digest.String()
		dd, err := d.Resolve(ctx, tag)
		if err != nil {
			c.Error = "dst resolve: " + err.Error()
			out = append(out, c)
			continue
		}
		c.DstDigest = dd.Digest.String()
		c.DigestEqual = sd.Digest == dd.Digest
		var hdr struct {
			ArtifactType string `json:"artifactType"`
		}
		if _, err := FetchJSON(ctx, d, dd, &hdr); err == nil {
			c.DstArtifactType = hdr.ArtifactType
		}
		n, miss := fetchTree(ctx, d, dd)
		c.ChildrenTotal, c.ChildrenFetched, c.ChildrenMissing = n, n-len(miss), miss
		sr, err := src.Discover(ctx, srcName, sd)
		if err != nil {
			c.Error = "src discover: " + err.Error()
			out = append(out, c)
			continue
		}
		dr, err := dst.Discover(ctx, dstName, dd)
		if err != nil {
			c.Error = "dst discover: " + err.Error()
			out = append(out, c)
			continue
		}
		c.SrcReferrers, c.DstReferrers = digests(sr.All()), digests(dr.All())
		c.DstRefSource, c.DstAPIStatus, c.DstFallbackTag = dr.Source(), dr.APIStatus, dr.FallbackFound
		have := map[string]bool{}
		for _, x := range c.DstReferrers {
			have[x] = true
		}
		for _, x := range c.SrcReferrers {
			if !have[x] {
				c.MissingReferrers = append(c.MissingReferrers, x)
			}
		}
		// referrer 本身的内容也要取得到
		for _, r := range dr.All() {
			_, m := fetchTree(ctx, d, r)
			c.ChildrenMissing = append(c.ChildrenMissing, m...)
		}
		c.OK = c.DigestEqual && len(c.ChildrenMissing) == 0 && len(c.MissingReferrers) == 0
		out = append(out, c)
	}
	return out, nil
}
