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

package component

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"

	"matrspace.com/matrspace/internal/supplychain/oci"
)

// chart 制品的上限与类型（实现规格 components §7.3 第 3 步）。
const (
	// MaxChartManifestBytes 是 chart manifest 的上限。Helm 推送的 manifest 不过几百字节。
	MaxChartManifestBytes = 64 << 10
	// MaxChartBytes 是 chart 内容层（.tgz）的上限。GPU Operator 这一级的 chart 压缩后不到 1 MiB。
	MaxChartBytes = 10 << 20
	// MediaTypeHelmProvenance 是 Helm 的 provenance 层：允许有一个，不取、不用（验签只认 cosign 签名）。
	MediaTypeHelmProvenance = "application/vnd.cncf.helm.chart.provenance.v1.prov"
)

// 取 chart 失败时 BD 的条件原因（实现规格 components §7.7）。
const (
	// ReasonChartFetchFailed：取不到（仓库不可达、认证失败、制品还没有推进来），之后重试可能好转
	// （Applied=False）。
	ReasonChartFetchFailed = "ChartFetchFailed"
	// ReasonChartInvalid：取到的内容不是合规的 chart 制品，或与 digest 对不上，重试不会好转（Verified=False）。
	ReasonChartInvalid = "ChartInvalid"
)

var (
	// ErrChartFetch 包着取 chart 时的传输错误与“不存在”。
	ErrChartFetch = errors.New("component: chart fetch failed (" + ReasonChartFetchFailed + ")")
	// ErrChartInvalid 包着 chart 制品形状不对、内容与描述符不符的错误。
	ErrChartInvalid = errors.New("component: chart artifact is invalid (" + ReasonChartInvalid + ")")
)

var (
	// repositoryRE 与 BD 的 spec.source.oci.repository 的 CRD 写法相同（实现规格 components §4.2）。
	repositoryRE = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
	// chartDigestRE 与 spec.source.oci.digest 的 CRD 写法相同：只认 sha256。
	chartDigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ChartRef 是 BD 的 spec.source.oci 里取 chart 要用的两项。仓库是相对于本集群仓库端点（含前缀）的路径，
// 如 charts/e2e-probe；地址由 agent 按 matr-registry 补上，不在 BD 里（RFC 0002 §6.4）。
type ChartRef struct {
	Repository string
	Digest     string
}

// Validate 按 CRD 的写法再核对一遍：BD 来自 hub，agent 不依赖 hub 一侧的校验。
func (r ChartRef) Validate() error {
	if len(r.Repository) > 255 || !repositoryRE.MatchString(r.Repository) {
		return fmt.Errorf("%w: repository %q is not a relative OCI repository path", ErrChartInvalid, r.Repository)
	}
	if !chartDigestRE.MatchString(r.Digest) {
		return fmt.Errorf("%w: digest %q is not sha256:<64 hex>", ErrChartInvalid, r.Digest)
	}
	return nil
}

// ChartArtifact 是形状已核对的 chart 制品：一个 OCI image manifest，config 是 Helm 的 config，恰好一层
// chart 内容，至多另有一层 provenance。
type ChartArtifact struct {
	Ref ChartRef
	// Manifest 是 chart manifest 的描述符，也是签名的 subject（只对顶层 digest 签名，总体设计 4.7）。
	Manifest ocispec.Descriptor
	Config   ocispec.Descriptor
	// Chart 是 chart 内容层（.tgz）。
	Chart ocispec.Descriptor
	// Provenance 是可选的 provenance 层，不取。
	Provenance *ocispec.Descriptor

	target oci.Target
	local  bool
}

// ResolveChart 在端点 ep 的仓库里按 digest 取 chart manifest 并核对形状，不取内容层。引擎可以先验签
// manifest（签名的 subject）再取内容层，签名不对的 chart 一个字节的内容也不下载。
//
// 错误包着 ErrChartInvalid（写法不对、类型或大小不对、内容与 digest 不符）或 ErrChartFetch（不存在、
// 传输错误）。不存在算 ErrChartFetch：制品可能还没有推进本集群的仓库（例如 gpu 包没有导入），推进来
// 之后重试即可。
func ResolveChart(ctx context.Context, ep oci.Endpoint, ref ChartRef) (*ChartArtifact, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	t, err := ep.Repo(ref.Repository)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrChartFetch, err)
	}
	a := &ChartArtifact{Ref: ref, target: t, local: oci.IsLocal(t)}
	where := ep.RepoRef(ref.Repository) + "@" + ref.Digest
	desc, err := t.Resolve(ctx, ref.Digest)
	if err != nil {
		return nil, classifyFetch("resolve chart manifest "+where, err, a.local)
	}
	// 解析出的描述符来自仓库的应答头（HEAD 的 Content-Type 与 Content-Length），先按它们核对类型与大小，
	// 再按大小取内容；oras-go 取的时候按 digest 与大小核对，应答头说了假话也只会取失败。
	if desc.Digest.String() != ref.Digest {
		return nil, fmt.Errorf("%w: %s resolved to %s", ErrChartInvalid, where, desc.Digest)
	}
	if desc.MediaType != ocispec.MediaTypeImageManifest {
		return nil, fmt.Errorf("%w: %s has media type %q, want %s", ErrChartInvalid, where, desc.MediaType, ocispec.MediaTypeImageManifest)
	}
	if desc.Size <= 0 || desc.Size > MaxChartManifestBytes {
		return nil, fmt.Errorf("%w: %s manifest is %d bytes, limit %d", ErrChartInvalid, where, desc.Size, MaxChartManifestBytes)
	}
	b, err := content.FetchAll(ctx, t, desc)
	if err != nil {
		return nil, classifyFetch("fetch chart manifest "+where, err, a.local)
	}
	a.Manifest = ocispec.Descriptor{MediaType: desc.MediaType, Digest: desc.Digest, Size: desc.Size}
	if a.Config, a.Chart, a.Provenance, err = parseChartManifest(b); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrChartInvalid, where, err)
	}
	return a, nil
}

// FetchArchive 取 chart 内容层（.tgz），oras-go 按 digest 与大小核对。
func (a *ChartArtifact) FetchArchive(ctx context.Context) ([]byte, error) {
	if a.target == nil {
		return nil, errors.New("component: chart artifact was not built by ResolveChart")
	}
	b, err := content.FetchAll(ctx, a.target, a.Chart)
	if err != nil {
		return nil, classifyFetch(fmt.Sprintf("fetch chart layer %s of %s@%s", a.Chart.Digest, a.Ref.Repository, a.Ref.Digest), err, a.local)
	}
	return b, nil
}

// FetchChart 依次做 ResolveChart 与 FetchArchive。
func FetchChart(ctx context.Context, ep oci.Endpoint, ref ChartRef) (*ChartArtifact, []byte, error) {
	a, err := ResolveChart(ctx, ep, ref)
	if err != nil {
		return nil, nil, err
	}
	b, err := a.FetchArchive(ctx)
	if err != nil {
		return nil, nil, err
	}
	return a, b, nil
}

// parseChartManifest 核对 chart manifest 的形状（实现规格 components §7.3 第 3 步），内容来自仓库、不受信：
//   - OCI image manifest，schemaVersion 2；artifactType 为空（Helm 推送时不写）或就是 Helm config 的类型；
//   - config 是 Helm 的 config；
//   - 恰好一层 chart 内容、不超过 MaxChartBytes；至多一层 provenance；别的层一律不认；
//   - 层不带 urls：只从本集群的仓库取，不跟着 manifest 去别处。
func parseChartManifest(b []byte) (config, chart ocispec.Descriptor, prov *ocispec.Descriptor, err error) {
	var m ocispec.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return config, chart, nil, fmt.Errorf("decode manifest: %w", err)
	}
	if m.SchemaVersion != 2 {
		return config, chart, nil, fmt.Errorf("schemaVersion %d, want 2", m.SchemaVersion)
	}
	if m.MediaType != ocispec.MediaTypeImageManifest {
		return config, chart, nil, fmt.Errorf("manifest mediaType %q, want %s", m.MediaType, ocispec.MediaTypeImageManifest)
	}
	if m.ArtifactType != "" && m.ArtifactType != oci.MediaTypeHelmConfig {
		return config, chart, nil, fmt.Errorf("artifactType %q is not a Helm chart", m.ArtifactType)
	}
	if m.Config.MediaType != oci.MediaTypeHelmConfig {
		return config, chart, nil, fmt.Errorf("config mediaType %q, want %s", m.Config.MediaType, oci.MediaTypeHelmConfig)
	}
	if err := checkDescriptor(m.Config); err != nil {
		return config, chart, nil, fmt.Errorf("config: %w", err)
	}
	charts := 0
	for i, l := range m.Layers {
		if err := checkDescriptor(l); err != nil {
			return config, chart, nil, fmt.Errorf("layer %d: %w", i, err)
		}
		switch l.MediaType {
		case oci.MediaTypeHelmChart:
			charts++
			chart = l
		case MediaTypeHelmProvenance:
			if prov != nil {
				return config, chart, nil, errors.New("more than one provenance layer")
			}
			p := l
			prov = &p
		default:
			return config, chart, nil, fmt.Errorf("layer %d has media type %q, which a Helm chart does not carry", i, l.MediaType)
		}
	}
	if charts != 1 {
		return config, chart, nil, fmt.Errorf("%d chart content layers (%s), want exactly 1", charts, oci.MediaTypeHelmChart)
	}
	if chart.Size <= 0 || chart.Size > MaxChartBytes {
		return config, chart, nil, fmt.Errorf("chart layer is %d bytes, limit %d", chart.Size, MaxChartBytes)
	}
	return m.Config, chart, prov, nil
}

// checkDescriptor 核对 manifest 里的一个描述符：sha256、大小不为负、不带 urls。
func checkDescriptor(d ocispec.Descriptor) error {
	if err := d.Digest.Validate(); err != nil {
		return fmt.Errorf("digest %q: %w", d.Digest, err)
	}
	if d.Digest.Algorithm() != digest.SHA256 {
		return fmt.Errorf("digest %s is not sha256", d.Digest)
	}
	if d.Size < 0 {
		return fmt.Errorf("negative size %d", d.Size)
	}
	if len(d.URLs) > 0 {
		return errors.New("descriptor carries urls; content is taken from the cluster registry only")
	}
	return nil
}

// classifyFetch 给取内容的错误分类，与 sigverify 对签名内容的分类相同：内容与描述符的 digest 或大小对不上
// 算 ErrChartInvalid（内容被改过）；本地 layout 里的短读也是（文件被截断，重试不会好转）；其余（不存在、
// 连接、认证、5xx、远端的短读）算 ErrChartFetch，由调用方重试。
func classifyFetch(what string, err error, local bool) error {
	switch {
	case errors.Is(err, content.ErrMismatchedDigest), errors.Is(err, content.ErrTrailingData),
		errors.Is(err, content.ErrInvalidDescriptorSize):
		return fmt.Errorf("%w: %s: %w", ErrChartInvalid, what, err)
	case local && errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%w: %s: %w", ErrChartInvalid, what, err)
	case errors.Is(err, errdef.ErrNotFound):
		return fmt.Errorf("%w: %s: not found in the cluster registry: %w", ErrChartFetch, what, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrChartFetch, what, err)
}
