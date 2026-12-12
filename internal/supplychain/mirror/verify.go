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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/sync/errgroup"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/stage"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

// DefaultParallel 是并发处理的制品数（--parallel）。
const DefaultParallel = 4

// maxSBOMBytes 是一份 SBOM 的上限。SBOM 的 digest 在签名的清单里，大小由它的 referrer manifest 给出；
// 这个上限只防清单本身写错。
const maxSBOMBytes = 256 << 20

// SPDXVersion 是 SBOM 要求的 spdxVersion（决定 K-98）。
const SPDXVersion = "SPDX-2.3"

// VerifyOptions 是 Verify 的选项。
type VerifyOptions struct {
	// Version 与 ManifestDigest 指定要核对的版本，可以都给（此时清单里的版本必须是 Version）；都不给时
	// 端点里必须恰好有一个版本。
	Version        string
	ManifestDigest digest.Digest
	// Packages 默认 all：出口标准第 5 条的“全部制品”，缺一个包也算失败。
	Packages Selection
	// Shallow 只确认 blob 在场、不逐个重算 digest（推送之后的快速检查）；manifest 与 index 照样取回核对。
	Shallow bool
	// StrictTags 把标签不指向清单里的 digest 从告警升为失败。
	StrictTags bool
	// SBOMOut 非空时把每份 SBOM 写到 <SBOMOut>/<制品名>/<范围>.spdx.json。
	SBOMOut string
	// Roots 是验版本清单的根公钥（编进 matrctl 的那几把，开发构建可加开发根）。
	Roots []trust.PublicKey
	// Parallel 是并发核对的制品数；0 取 DefaultParallel。
	Parallel int
}

// Verify 离线核对端点 ep 里的一个版本（实现规格 supplychain §11.2 Verify）。全部通过时返回的报告 OK 为真、
// 错误为 nil；否则错误包着 ErrVerifyFailed（或取不到清单时的 ErrNoManifest 等），报告列出每一处。
func Verify(ctx context.Context, ep oci.Endpoint, o VerifyOptions) (*VerifyReport, error) {
	start := time.Now()
	rep := &VerifyReport{Endpoint: ep.String(), Mode: "deep"}
	if o.Shallow {
		rep.Mode = "shallow"
	}
	defer func() { rep.DurationMillis = time.Since(start).Milliseconds() }()
	fail := func(err error) (*VerifyReport, error) {
		rep.Problems = append(rep.Problems, problem(err))
		rep.Failed++
		return rep, err
	}

	ref, err := resolveRef(ctx, ep, o.Version, o.ManifestDigest)
	if err != nil {
		return fail(err)
	}
	v, err := manifest.Load(ctx, ep, ref, o.Roots)
	if err != nil {
		if errors.Is(err, manifest.ErrNotFound) {
			err = fmt.Errorf("%w: %w", ErrNoManifest, err)
		}
		return fail(err)
	}
	m := v.Manifest
	if o.Version != "" && m.Version != o.Version {
		return fail(fmt.Errorf("%w: %s holds the manifest of %s, not %s", manifest.ErrVersionMismatch, v.Descriptor.Digest, m.Version, o.Version))
	}
	rep.Version, rep.ManifestDigest = m.Version, v.Descriptor.Digest
	for _, r := range v.Roots {
		rep.RootFingerprints = append(rep.RootFingerprints, r.Fingerprint)
		rep.DevRoots = rep.DevRoots || r.Dev
	}

	pkgs, err := selectPackages(ctx, m, o.Packages, ScopeAll, func(ctx context.Context, pkg string) (bool, error) {
		for _, a := range m.ArtifactsOf(pkg) {
			ok, err := exists(ctx, ep, a)
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	})
	if err != nil {
		return fail(err)
	}
	rep.Packages = pkgs

	mat, err := m.SignerMaterial()
	if err != nil {
		return fail(err)
	}
	verifier, err := sigverify.NewVerifier(mat, sigverify.Options{Time: sigverify.CurrentTime})
	if err != nil {
		return fail(err)
	}
	vc := &verifyCtx{ep: ep, m: m, o: o, verifier: verifier, hashed: &sync.Map{}}

	var arts []manifest.Artifact
	for _, p := range pkgs {
		arts = append(arts, m.ArtifactsOf(p)...)
	}
	rep.Artifacts = make([]ArtifactReport, len(arts))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(parallel(o.Parallel))
	for i, a := range arts {
		g.Go(func() error {
			rep.Artifacts[i] = vc.artifact(gctx, a)
			return nil
		})
	}
	_ = g.Wait()
	rep.OK = true
	for _, a := range rep.Artifacts {
		if !a.Verified {
			rep.Failed++
			rep.OK = false
		}
		rep.Warnings += len(a.Warnings)
	}
	if !rep.OK {
		return rep, fmt.Errorf("%w: %d of %d artifacts of %s failed (first: %s)", ErrVerifyFailed, rep.Failed, len(arts), m.Version, firstFailure(rep))
	}
	return rep, nil
}

func parallel(n int) int {
	if n <= 0 {
		return DefaultParallel
	}
	return n
}

func firstFailure(rep *VerifyReport) string {
	for _, a := range rep.Artifacts {
		if len(a.Problems) > 0 {
			return a.Name + ": " + a.Problems[0].Message
		}
	}
	return "unknown"
}

// resolveRef 决定按什么取清单：给了 digest 用 digest，给了版本用版本，都没给时端点里必须恰好有一个版本。
func resolveRef(ctx context.Context, ep oci.Endpoint, version string, d digest.Digest) (string, error) {
	switch {
	case d != "":
		return d.String(), nil
	case version != "":
		return version, nil
	}
	vs, err := manifest.Versions(ctx, ep)
	if err != nil {
		return "", err
	}
	switch len(vs) {
	case 0:
		return "", fmt.Errorf("%w in %s", ErrNoManifest, ep.RepoRef(manifest.Repository))
	case 1:
		return vs[0], nil
	}
	return "", fmt.Errorf("%w: %s has %s", ErrVersionAmbiguous, ep.RepoRef(manifest.Repository), strings.Join(vs, ", "))
}

type verifyCtx struct {
	ep       oci.Endpoint
	m        *manifest.Manifest
	o        VerifyOptions
	verifier *sigverify.Verifier
	// hashed 记下深度核对过的 blob：镜像之间共用的层只读一遍。
	hashed *sync.Map
}

// artifact 核对一个制品，问题都记进报告，不中途返回。
func (vc *verifyCtx) artifact(ctx context.Context, a manifest.Artifact) ArtifactReport {
	r := ArtifactReport{Name: a.Name, Kind: a.Kind, Package: a.Package, Repository: a.Repository, Tag: a.Tag, Digest: a.Digest}
	add := func(err error) { r.Problems = append(r.Problems, problem(fmt.Errorf("%s: %w", a.Name, err))) }
	repo, err := vc.ep.Repo(a.Repository)
	if err != nil {
		add(err)
		return r
	}
	desc := a.Descriptor()
	ok, err := exists(ctx, vc.ep, a)
	switch {
	case err != nil:
		add(err)
		return r
	case !ok:
		add(fmt.Errorf("%w: not found in %s", stage.ErrMissing, vc.ep.RepoRef(a.Repository)))
		return r
	}

	// 1. 顶层对象的形状，以及它引用的整张图（深度：逐个 blob 重算 digest）。
	if err := checkTop(ctx, repo, a); err != nil {
		add(err)
		return r
	}
	if a.Kind == manifest.KindOSRepo && !vc.o.Shallow {
		// 离线软件源的层只读一遍：在数据流里取元数据文件的 digest，同时核对层的 digest。
		l, err := stage.VerifyOSRepoMetadata(ctx, repo, a)
		if err != nil {
			add(err)
		} else {
			vc.hashed.Store(l.Digest, struct{}{})
			r.BytesHashed += l.Size
		}
	}
	st, err := stage.VerifyGraph(ctx, repo, desc, stage.GraphOptions{Deep: !vc.o.Shallow, Hashed: vc.hashed})
	r.Manifests, r.Blobs, r.BytesHashed = st.Manifests, st.Blobs, r.BytesHashed+st.BytesHashed
	if err != nil {
		add(err)
	}
	if a.Kind == manifest.KindHostImages {
		if err := vc.hostImages(ctx, repo, a); err != nil {
			add(err)
		}
	}

	// 2. 发版公钥的签名，至少一个有效。
	sig, err := vc.verifier.VerifySubject(ctx, vc.ep, a.Repository, desc)
	r.SignatureSource = sig.Source
	for _, b := range sig.Bundles {
		if b.Verified && !slices.Contains(r.SignedBy, b.Key) {
			r.SignedBy = append(r.SignedBy, b.Key)
		}
	}
	if err != nil {
		add(err)
	}

	// 3. SBOM：清单列出的每一份都在 referrer 里，是 SPDX 2.3。
	if len(a.SBOMs) > 0 {
		r.SBOMs = vc.sboms(ctx, repo, a, add)
	}

	// 4. 标签只报告，从不用于解析。
	if d, err := repo.Resolve(ctx, a.Tag); err != nil || d.Digest != a.Digest {
		msg := fmt.Sprintf("%s: tag %s does not point to %s", a.Name, a.Tag, a.Digest)
		switch {
		case err != nil && Reason(err) != ReasonMissing:
			msg = fmt.Sprintf("%s: resolve tag %s: %v", a.Name, a.Tag, err)
		case err == nil:
			msg = fmt.Sprintf("%s: tag %s points to %s, the release manifest says %s", a.Name, a.Tag, d.Digest, a.Digest)
		}
		p := Problem{Reason: ReasonTagMismatch, Message: msg}
		if vc.o.StrictTags {
			r.Problems = append(r.Problems, p)
		} else {
			r.Warnings = append(r.Warnings, p)
		}
	}
	r.Verified = len(r.Problems) == 0
	return r
}

// checkTop 取回制品的顶层 manifest 或 index，核对它与清单写的媒体类型、artifactType 相符；镜像另外核对
// config 的平台，文件类制品另外核对层的媒体类型与层数（与 stage 解出时同一条规则，核对通过的制品在主机上
// 也能解出）。
func checkTop(ctx context.Context, f content.Fetcher, a manifest.Artifact) error {
	var top struct {
		MediaType    string               `json:"mediaType"`
		ArtifactType string               `json:"artifactType"`
		Config       *ocispec.Descriptor  `json:"config"`
		Layers       []ocispec.Descriptor `json:"layers"`
	}
	if _, err := oci.FetchJSON(ctx, f, a.Descriptor(), &top); err != nil {
		if errors.Is(err, content.ErrMismatchedDigest) || errors.Is(err, content.ErrTrailingData) ||
			errors.Is(err, content.ErrInvalidDescriptorSize) || (oci.IsLocal(f) && errors.Is(err, io.ErrUnexpectedEOF)) {
			return fmt.Errorf("%w: %w", stage.ErrContentMismatch, err)
		}
		return err
	}
	if top.MediaType != "" && top.MediaType != a.MediaType {
		return fmt.Errorf("%w: content declares %q, the release manifest says %q", stage.ErrMalformed, top.MediaType, a.MediaType)
	}
	// manifest 没写 artifactType 时以 config 的媒体类型为准：OCI 的规则；docker 的 schema 2 manifest 没有这个
	// 字段，同样看 config（manifest.ImageConfigMediaType，Validate 按同一条规则配对）。
	at := top.ArtifactType
	if at == "" && top.Config != nil && (a.MediaType == ocispec.MediaTypeImageManifest || a.MediaType == manifest.MediaTypeDockerManifest) {
		at = top.Config.MediaType
	}
	if a.ArtifactType != "" && at != a.ArtifactType {
		return fmt.Errorf("%w: artifactType %q, the release manifest says %q", stage.ErrMalformed, at, a.ArtifactType)
	}
	if stage.HoldsFiles(a.Kind) {
		if err := stage.CheckLayers(a, top.Layers); err != nil {
			return err
		}
	}
	if a.Kind == manifest.KindImage && a.Platform != "" && top.Config != nil {
		var cfg ocispec.Image
		if _, err := oci.FetchJSON(ctx, f, *top.Config, &cfg); err != nil {
			return fmt.Errorf("image config: %w", err)
		}
		if got := cfg.OS + "/" + cfg.Architecture; got != a.Platform {
			return fmt.Errorf("%w: image config is for %s, the release manifest says %s", stage.ErrMalformed, got, a.Platform)
		}
	}
	return nil
}

func (vc *verifyCtx) hostImages(ctx context.Context, f content.Fetcher, a manifest.Artifact) error {
	want := map[digest.Digest]stage.Image{}
	for _, n := range a.HostImages.Images {
		img, ok := vc.m.FindArtifact(n)
		if !ok || img.Image == nil {
			return fmt.Errorf("%w: %s lists %q", stage.ErrHostImagesMismatch, a.Name, n)
		}
		want[img.Digest] = stage.Image{Name: img.Name, Canonical: img.Image.Canonical,
			Descriptor: ocispec.Descriptor{MediaType: img.MediaType, Digest: img.Digest, Size: img.Size}}
	}
	var idx ocispec.Index
	if _, err := oci.FetchJSON(ctx, f, a.Descriptor(), &idx); err != nil {
		return err
	}
	return stage.CheckHostImagesIndex(idx, a, want)
}

// sboms 核对清单列出的 SBOM。
func (vc *verifyCtx) sboms(ctx context.Context, f content.Fetcher, a manifest.Artifact, add func(error)) []SBOMReport {
	var out []SBOMReport
	rr, err := vc.ep.Discover(ctx, a.Repository, a.Descriptor())
	if err != nil {
		add(fmt.Errorf("discover SBOMs: %w", err))
		return out
	}
	found := map[digest.Digest]ocispec.Descriptor{}
	for _, d := range rr.All() {
		found[d.Digest] = d
	}
	for _, s := range a.SBOMs {
		sr := SBOMReport{Digest: s.Digest, Scope: s.Scope}
		d, ok := found[s.Digest]
		if !ok {
			add(&sbomError{reason: ReasonSBOMMissing, msg: fmt.Sprintf("SBOM %s (%s) is not among the referrers (looked in: %s)", s.Digest, s.Scope, rr.Source())})
			out = append(out, sr)
			continue
		}
		sr.Found = true
		doc, err := fetchSBOM(ctx, f, a, s, d)
		if err != nil {
			add(err)
			out = append(out, sr)
			continue
		}
		if vc.o.SBOMOut != "" {
			p := filepath.Join(vc.o.SBOMOut, filepath.FromSlash(a.Name), s.Scope+".spdx.json")
			if err := writeFile(p, doc); err != nil {
				add(fmt.Errorf("write SBOM: %w", err))
			} else {
				sr.File = p
			}
		}
		out = append(out, sr)
	}
	return out
}

// sbomError 是 SBOM 的问题（缺失或不合规）。
type sbomError struct {
	reason string
	msg    string
}

func (e *sbomError) Error() string { return e.msg }

// fetchSBOM 取回一份 SBOM：referrer 的形状（SPDX artifactType、subject 是制品、一层 SPDX JSON、范围注解），
// 内容按 digest 核对，spdxVersion 是 SPDX-2.3。返回 SBOM 的 JSON。
func fetchSBOM(ctx context.Context, f content.Fetcher, a manifest.Artifact, s manifest.SBOMRef, d ocispec.Descriptor) ([]byte, error) {
	invalid := func(format string, args ...any) error {
		return &sbomError{reason: ReasonSBOMInvalid, msg: fmt.Sprintf("SBOM %s: ", s.Digest) + fmt.Sprintf(format, args...)}
	}
	var sm ocispec.Manifest
	md := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: s.Digest, Size: d.Size}
	if _, err := oci.FetchJSON(ctx, f, md, &sm); err != nil {
		if Reason(err) == ReasonUnreachable {
			return nil, err
		}
		return nil, invalid("%v", err)
	}
	switch {
	case sm.ArtifactType != oci.ArtifactTypeSPDX:
		return nil, invalid("artifactType %q is not %s", sm.ArtifactType, oci.ArtifactTypeSPDX)
	case sm.Subject == nil || sm.Subject.Digest != a.Digest:
		return nil, invalid("subject is not %s", a.Digest)
	case len(sm.Layers) != 1 || sm.Layers[0].MediaType != oci.MediaTypeSPDX:
		return nil, invalid("want exactly one %s layer", oci.MediaTypeSPDX)
	case sm.Layers[0].Size < 0 || sm.Layers[0].Size > maxSBOMBytes:
		return nil, invalid("layer is %d bytes", sm.Layers[0].Size)
	}
	if scope, ok := sm.Annotations[oci.AnnotationSBOMScope]; ok && scope != s.Scope {
		return nil, invalid("scope annotation %q, the release manifest says %q", scope, s.Scope)
	}
	b, err := content.FetchAll(ctx, f, sm.Layers[0])
	if err != nil {
		if Reason(err) == ReasonUnreachable {
			return nil, err
		}
		return nil, invalid("%v", err)
	}
	var doc struct {
		SPDXVersion string `json:"spdxVersion"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, invalid("not JSON: %v", err)
	}
	if doc.SPDXVersion != SPDXVersion {
		return nil, invalid("spdxVersion %q is not %s", doc.SPDXVersion, SPDXVersion)
	}
	return b, nil
}

func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}
