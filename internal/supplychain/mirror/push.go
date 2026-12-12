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
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/sync/errgroup"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

// PushOptions 是 Push 的选项。
type PushOptions struct {
	// Version 指定版本；不给时各个源里合起来必须恰好有一个版本。
	Version string
	// Packages 默认 present：源里有的包都复制（基础包可以不在，例如之后再导入离线软件源包）。
	Packages Selection
	// Parallel 是并发复制的制品数；0 取 DefaultParallel。
	Parallel int
	// OverwriteTags 为真时目标标签已指向别的 digest 也改指过来；默认报错。
	OverwriteTags bool
	// SkipVerify 为真时推送之后不核对目标。
	SkipVerify bool
	// Roots 是验版本清单的根公钥。
	Roots []trust.PublicKey
}

// Push 把一个版本从 sources（离线包目录、OCI layout 或仓库，可以多个）复制到 dst（实现规格 supplychain §11.2
// Push）：
//  1. 各个源里找版本清单；按根公钥验第一个能验过的，其余带清单的源必须是同一个 digest（否则是不同构建的包）；
//  2. 按范围选包，范围内每个制品都要在某个源里找到，缺了就在复制之前报错；
//  3. 每个制品从找到它的源复制到目标（digest 不变，referrer 一并复制；已有的节点跳过，重复运行不重传）；
//  4. 全部成功之后才复制版本清单与它的根签名：清单是提交点，读者看到清单时制品都已就位；
//  5. 不跳过时对目标做浅层核对。
//
// 返回的报告列出每个制品；有失败时错误包着 ErrPushFailed、ErrIncomplete、ErrDifferentBuilds 或 ErrVerifyFailed。
func Push(ctx context.Context, sources []oci.Endpoint, dst oci.Endpoint, o PushOptions) (*PushReport, error) {
	start := time.Now()
	rep := &PushReport{Target: dst.String()}
	defer func() { rep.DurationMillis = time.Since(start).Milliseconds() }()
	for _, s := range sources {
		rep.Sources = append(rep.Sources, s.String())
	}
	fail := func(err error) (*PushReport, error) {
		rep.Problems = append(rep.Problems, problem(err))
		return rep, err
	}
	if len(sources) == 0 {
		return fail(errors.New("mirror: no source"))
	}

	// 1. 版本清单。
	v, msrc, err := loadFromSources(ctx, sources, o.Version, o.Roots)
	if err != nil {
		return fail(err)
	}
	m := v.Manifest
	rep.Version, rep.ManifestDigest = m.Version, v.Descriptor.Digest

	// 2. 范围与每个制品的来源。
	where := map[string]int{} // 制品名 → 源的下标
	locate := func(ctx context.Context, a manifest.Artifact) (int, error) {
		if i, ok := where[a.Name]; ok {
			return i, nil
		}
		for i, s := range sources {
			ok, err := exists(ctx, s, a)
			if err != nil {
				return -1, err
			}
			if ok {
				where[a.Name] = i
				return i, nil
			}
		}
		where[a.Name] = -1
		return -1, nil
	}
	pkgs, err := selectPackages(ctx, m, o.Packages, ScopePresent, func(ctx context.Context, pkg string) (bool, error) {
		for _, a := range m.ArtifactsOf(pkg) {
			i, err := locate(ctx, a)
			if err != nil || i >= 0 {
				return i >= 0, err
			}
		}
		return false, nil
	})
	if err != nil {
		return fail(err)
	}
	rep.Packages = pkgs
	var arts []manifest.Artifact
	var missing []string
	for _, p := range pkgs {
		for _, a := range m.ArtifactsOf(p) {
			i, err := locate(ctx, a)
			if err != nil {
				return fail(err)
			}
			if i < 0 {
				missing = append(missing, a.Name)
				continue
			}
			arts = append(arts, a)
		}
	}
	if len(missing) > 0 {
		return fail(fmt.Errorf("%w: %d artifacts of %s are in no source: %s", ErrIncomplete, len(missing), strings.Join(pkgs, ", "), strings.Join(missing, ", ")))
	}

	// 3. 制品。
	rep.Artifacts = make([]PushedArtifact, len(arts))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(parallel(o.Parallel))
	for i, a := range arts {
		src := sources[where[a.Name]]
		g.Go(func() error {
			rep.Artifacts[i] = copyOne(gctx, src, dst, a.Name, a.Package, a.Repository, a.Descriptor(), a.Tag, o.OverwriteTags)
			return nil
		})
	}
	_ = g.Wait()
	var failed []string
	for _, pa := range rep.Artifacts {
		rep.BytesUploaded += pa.BytesUploaded
		if pa.Error != "" {
			rep.Failed++
			failed = append(failed, pa.Name+": "+pa.Error)
		}
	}
	if rep.Failed > 0 {
		// 不复制清单：目标里没有这个版本的清单，Verify 报“清单缺失”，不会把半套内容当作完整的版本。
		return rep, fmt.Errorf("%w: %d of %d artifacts were not copied, the release manifest was not pushed: %s",
			ErrPushFailed, rep.Failed, len(arts), strings.Join(failed, "; "))
	}

	// 4. 版本清单（提交点）。
	mc := copyOne(ctx, msrc, dst, manifest.Repository, "", manifest.Repository, v.Descriptor, m.Version, o.OverwriteTags)
	rep.Manifest = &mc
	rep.BytesUploaded += mc.BytesUploaded
	if mc.Error != "" {
		rep.Failed++
		return rep, fmt.Errorf("%w: release manifest: %s", ErrPushFailed, mc.Error)
	}

	// 5. 浅层核对目标。
	if !o.SkipVerify {
		vr, err := Verify(ctx, dst, VerifyOptions{ManifestDigest: v.Descriptor.Digest, Version: m.Version,
			Packages: Selection{Mode: ScopeList, Names: pkgs}, Shallow: true, Roots: o.Roots, Parallel: o.Parallel})
		rep.Verify = vr
		if err != nil {
			return rep, err
		}
	}
	rep.OK = true
	return rep, nil
}

// loadFromSources 在各个源里找版本清单，返回按根公钥验过的那一份与它所在的源。
func loadFromSources(ctx context.Context, sources []oci.Endpoint, version string, roots []trust.PublicKey) (*manifest.Verified, oci.Endpoint, error) {
	have := map[string][]int{} // 版本 → 有它的源
	for i, s := range sources {
		vs, err := manifest.Versions(ctx, s)
		if err != nil {
			return nil, oci.Endpoint{}, fmt.Errorf("mirror: source %s: %w", s, err)
		}
		for _, v := range vs {
			have[v] = append(have[v], i)
		}
	}
	if version == "" {
		var all []string
		for v := range have {
			all = append(all, v)
		}
		sort.Strings(all)
		switch len(all) {
		case 0:
			return nil, oci.Endpoint{}, fmt.Errorf("%w in any source", ErrNoManifest)
		case 1:
			version = all[0]
		default:
			return nil, oci.Endpoint{}, fmt.Errorf("%w: the sources hold %s", ErrVersionAmbiguous, strings.Join(all, ", "))
		}
	}
	idx := have[version]
	if len(idx) == 0 {
		return nil, oci.Endpoint{}, fmt.Errorf("%w: no source holds %s", ErrNoManifest, version)
	}
	// 按顺序取第一个能验过的；验不过的源先记下原因。
	var v *manifest.Verified
	var src oci.Endpoint
	var errs []error
	for _, i := range idx {
		got, err := manifest.Load(ctx, sources[i], version, roots)
		if err != nil {
			errs = append(errs, fmt.Errorf("source %s: %w", sources[i], err))
			continue
		}
		v, src = got, sources[i]
		break
	}
	if v == nil {
		return nil, oci.Endpoint{}, errors.Join(errs...)
	}
	// 其余带这个版本的源必须是同一份清单。
	var differ []string
	for _, i := range idx {
		d, err := sources[i].Resolve(ctx, manifest.Repository, version)
		if err != nil {
			return nil, oci.Endpoint{}, fmt.Errorf("mirror: source %s: %w", sources[i], err)
		}
		if d.Digest != v.Descriptor.Digest {
			differ = append(differ, fmt.Sprintf("%s has %s", sources[i], d.Digest))
		}
	}
	if len(differ) > 0 {
		return nil, oci.Endpoint{}, fmt.Errorf("%w: %s of %s is %s, but %s", ErrDifferentBuilds, manifest.Repository, version, v.Descriptor.Digest, strings.Join(differ, "; "))
	}
	return v, src, nil
}

// copyOne 复制一个制品并把结果写成报告的一行。
func copyOne(ctx context.Context, src, dst oci.Endpoint, name, pkg, repo string, desc ocispec.Descriptor, tag string, overwrite bool) PushedArtifact {
	pa := PushedArtifact{Name: name, Package: pkg, Digest: desc.Digest, Source: src.String(), Target: dst.RepoRef(repo), Tag: tag}
	cr, err := oci.CopyArtifact(ctx, src, dst, repo, repo, desc, tag, oci.CopyOptions{OverwriteTags: overwrite})
	pa.BytesUploaded, pa.NodesCopied, pa.NodesSkipped, pa.NodesMounted = cr.BytesCopied, cr.Copied, cr.Skipped, cr.Mounted
	pa.ReferrersCopied = len(cr.Referrers)
	var srcs []string
	for _, r := range cr.Referrers {
		for s := range strings.SplitSeq(r.Source, "+") {
			if !slices.Contains(srcs, s) {
				srcs = append(srcs, s)
			}
		}
	}
	sort.Strings(srcs)
	pa.ReferrerSourceAtSource = strings.Join(srcs, "+")
	pa.TargetReferrersAPI = cr.TargetReferrersAPI
	pa.FallbackTagWritten = cr.TargetReferrersAPI != nil && !*cr.TargetReferrersAPI && pa.ReferrersCopied > 0
	if err != nil {
		pa.Reason, pa.Error = Reason(err), err.Error()
		// 从离线包目录读到的内容比描述符短：文件被截断或改过，重试不会好，不算环境问题。
		if src.IsLayout() && errors.Is(err, io.ErrUnexpectedEOF) {
			pa.Reason = ReasonDigestMismatch
		}
	}
	return pa
}
