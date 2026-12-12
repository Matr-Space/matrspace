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

package manifest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/mod/semver"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

var (
	// ErrNotFound 表示端点里没有所要的版本清单（标签或 digest）。
	ErrNotFound = errors.New("manifest: release manifest not found")
	// ErrMalformed 表示版本清单这个 OCI 制品的形状不对（媒体类型、artifactType、层）。
	ErrMalformed = errors.New("manifest: malformed release manifest artifact")
	// ErrNoTrustRoots 表示没有可用的根公钥（密钥仪式之前的构建，或调用方传了空列表）：一律拒绝。
	ErrNoTrustRoots = errors.New("manifest: no trust roots")
	// ErrVersionMismatch 表示按版本标签取到的清单写的是另一个版本：标签被改指到了另一份签过名的清单。
	ErrVersionMismatch = errors.New("manifest: release manifest version does not match its tag")
)

// Verified 是一份已按根公钥验签、已校验的版本清单。
type Verified struct {
	Manifest *Manifest
	// Descriptor 是清单制品的 OCI manifest 描述符；它的 digest 就是“版本清单的 digest”（RFC 0004 §5.4）。
	Descriptor ocispec.Descriptor
	// Roots 是验过它的根公钥（至少一把）。其中有开发根（Dev）时调用方要告警；内置 Bundle 的开发行只认
	// 开发根签的清单（计划 §12.1 XK34，由 X3-W4 在这里加检查）。
	Roots []trust.PublicKey
	// Signature 是根签名的验签结果（签名来源、每个 bundle 的结果），用于报告。
	Signature sigverify.Result
}

// LoadVerified 从端点 ep 取版本清单并按根公钥验签、校验（实现规格 supplychain §5.4）。ref 是版本标签
// （如 v0.3.0）或清单的 digest（sha256:…）。按标签取时还要求清单里写的版本就是这个标签。
func LoadVerified(ctx context.Context, ep oci.Endpoint, ref string, roots []trust.PublicKey) (*Manifest, ocispec.Descriptor, error) {
	v, err := Load(ctx, ep, ref, roots)
	if err != nil {
		return nil, ocispec.Descriptor{}, err
	}
	return v.Manifest, v.Descriptor, nil
}

// Load 同 LoadVerified，另外返回验过它的根公钥与验签结果。
//
// 顺序：先解析与取回清单制品的 OCI manifest（digest 与大小由 oras-go 核对）、核对它的形状，再按根公钥
// 验签，最后才取那一层 JSON、严格解码与校验。未验签的 JSON 不解析。
func Load(ctx context.Context, ep oci.Endpoint, ref string, roots []trust.PublicKey) (*Verified, error) {
	if len(roots) == 0 {
		return nil, ErrNoTrustRoots
	}
	repo, err := ep.Repo(Repository)
	if err != nil {
		return nil, err
	}
	byDigest := false
	if d, err := digest.Parse(ref); err == nil {
		if d.Algorithm() != digest.SHA256 {
			return nil, fmt.Errorf("%w: manifest digest %s is not sha256", ErrMalformed, d)
		}
		byDigest = true
	} else if !ValidVersion(ref) {
		return nil, fmt.Errorf("manifest: %q is neither a version nor a sha256 digest", ref)
	}
	desc, err := repo.Resolve(ctx, ref)
	if err != nil {
		if notFound(err) {
			return nil, fmt.Errorf("%w: %s:%s: %w", ErrNotFound, ep.RepoRef(Repository), ref, err)
		}
		return nil, fmt.Errorf("manifest: resolve %s:%s: %w", ep.RepoRef(Repository), ref, err)
	}
	if byDigest && desc.Digest.String() != ref {
		return nil, fmt.Errorf("%w: %s resolved to %s", ErrMalformed, ref, desc.Digest)
	}
	// 解析出的媒体类型来自仓库的应答头（layout 里可能是 octet-stream），不作数：取回内容后看 JSON 自己的
	// mediaType 字段。
	desc = ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: desc.Digest, Size: desc.Size}
	var om ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, repo, desc, &om); err != nil {
		if notFound(err) {
			return nil, fmt.Errorf("%w: %s@%s: %w", ErrNotFound, ep.RepoRef(Repository), desc.Digest, err)
		}
		if mismatch(err) {
			return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
		}
		return nil, fmt.Errorf("manifest: fetch %s@%s: %w", ep.RepoRef(Repository), desc.Digest, err)
	}
	layer, err := checkShape(om)
	if err != nil {
		return nil, err
	}
	desc.ArtifactType = om.ArtifactType

	sig, err := sigverify.VerifySubject(ctx, ep, Repository, desc, trust.Material(roots), sigverify.Options{Time: sigverify.CurrentTime})
	if err != nil {
		return nil, fmt.Errorf("manifest: root signature of %s@%s: %w", ep.RepoRef(Repository), desc.Digest, err)
	}
	var verifiedBy []trust.PublicKey
	for _, b := range sig.Bundles {
		if !b.Verified {
			continue
		}
		for _, r := range roots {
			if r.ID == b.Key && !slices.ContainsFunc(verifiedBy, func(k trust.PublicKey) bool { return k.ID == r.ID }) {
				verifiedBy = append(verifiedBy, r)
			}
		}
	}

	body, err := content.FetchAll(ctx, repo, layer)
	if err != nil {
		if mismatch(err) {
			return nil, fmt.Errorf("%w: manifest layer: %w", ErrMalformed, err)
		}
		return nil, fmt.Errorf("manifest: fetch manifest layer %s: %w", layer.Digest, err)
	}
	m, err := Decode(body)
	if err != nil {
		return nil, err
	}
	if !byDigest && m.Version != ref {
		return nil, fmt.Errorf("%w: tag %s holds the manifest of %s", ErrVersionMismatch, ref, m.Version)
	}
	return &Verified{Manifest: m, Descriptor: desc, Roots: verifiedBy, Signature: sig}, nil
}

// checkShape 核对清单制品的形状，返回那一层的描述符。
func checkShape(om ocispec.Manifest) (ocispec.Descriptor, error) {
	switch {
	case om.MediaType != ocispec.MediaTypeImageManifest:
		return ocispec.Descriptor{}, fmt.Errorf("%w: media type %q is not %s", ErrMalformed, om.MediaType, ocispec.MediaTypeImageManifest)
	case om.ArtifactType != oci.ArtifactTypeReleaseManifest:
		return ocispec.Descriptor{}, fmt.Errorf("%w: artifactType %q is not %s", ErrMalformed, om.ArtifactType, oci.ArtifactTypeReleaseManifest)
	case om.Subject != nil:
		return ocispec.Descriptor{}, fmt.Errorf("%w: a release manifest has no subject", ErrMalformed)
	case len(om.Layers) != 1:
		return ocispec.Descriptor{}, fmt.Errorf("%w: %d layers, want 1", ErrMalformed, len(om.Layers))
	}
	l := om.Layers[0]
	switch {
	case l.MediaType != oci.MediaTypeReleaseManifest:
		return ocispec.Descriptor{}, fmt.Errorf("%w: layer media type %q is not %s", ErrMalformed, l.MediaType, oci.MediaTypeReleaseManifest)
	case l.Digest.Algorithm() != digest.SHA256 || l.Digest.Validate() != nil:
		return ocispec.Descriptor{}, fmt.Errorf("%w: layer digest %q is not sha256", ErrMalformed, l.Digest)
	case l.Size <= 0 || l.Size > MaxLayerBytes:
		return ocispec.Descriptor{}, fmt.Errorf("%w: layer is %d bytes, outside 1..%d", ErrMalformed, l.Size, MaxLayerBytes)
	}
	return ocispec.Descriptor{MediaType: l.MediaType, Digest: l.Digest, Size: l.Size}, nil
}

// Versions 列出端点里版本清单的版本标签，按语义化版本排序；回退标签与不是版本号的标签不算。仓库不存在
// 时返回空列表。
func Versions(ctx context.Context, ep oci.Endpoint) ([]string, error) {
	repo, err := ep.Repo(Repository)
	if err != nil {
		return nil, err
	}
	tags, err := oci.Tags(ctx, repo)
	if err != nil {
		if notFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("manifest: list %s: %w", ep.RepoRef(Repository), err)
	}
	var out []string
	for _, t := range tags {
		if ValidVersion(t) {
			out = append(out, t)
		}
	}
	semver.Sort(out)
	return out, nil
}

// SignerMaterial 把清单里用途含 artifacts 的发版公钥转成验签材料。发布验签不看有效期：已镜像的版本永远
// 可以校验（总体设计 4.10；实现规格 supplychain §1 C18、§3.5），notBefore、notAfter 只给阶段二的扩展
// TrustRoot 用。
func (m *Manifest) SignerMaterial() (sigverify.Material, error) {
	var mat sigverify.Material
	for _, k := range m.ArtifactSigners() {
		pub, err := trust.ParsePublicKeyPEM(k.ID, []byte(k.PEM))
		if err != nil {
			return sigverify.Material{}, fmt.Errorf("%w: signer %s: %w", ErrInvalid, k.ID, err)
		}
		mat.Keys = append(mat.Keys, sigverify.Key{ID: k.ID, PublicKey: pub.Key})
	}
	if len(mat.Keys) == 0 {
		return sigverify.Material{}, fmt.Errorf("%w: no artifact signer", ErrInvalid)
	}
	return mat, nil
}

// notFound 判断错误是不是“不存在”：oras-go 的 ErrNotFound，或仓库回的 404（NAME_UNKNOWN、MANIFEST_UNKNOWN）。
func notFound(err error) bool {
	if errors.Is(err, errdef.ErrNotFound) {
		return true
	}
	var er *errcode.ErrorResponse
	return errors.As(err, &er) && er.StatusCode == http.StatusNotFound
}

// mismatch 判断错误是不是内容与描述符对不上（被改过）。
func mismatch(err error) bool {
	return errors.Is(err, content.ErrMismatchedDigest) || errors.Is(err, content.ErrTrailingData) ||
		errors.Is(err, content.ErrInvalidDescriptorSize)
}
