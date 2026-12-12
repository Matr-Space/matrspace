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
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/mod/semver"
	"oras.land/oras-go/v2/registry"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

const (
	// MediaTypeDockerManifest 是 docker 的 schema 2 manifest：上游镜像的 linux/amd64 平台 manifest 可能是
	// 这种（digest 保持上游原样，决定 K-100），所以镜像制品也接受它。
	MediaTypeDockerManifest = "application/vnd.docker.distribution.manifest.v2+json"
	// MediaTypeDockerImageConfig 是 docker schema 2 manifest 里镜像 config 的媒体类型。
	MediaTypeDockerImageConfig = "application/vnd.docker.container.image.v1+json"
)

// ImageConfigMediaType 返回镜像平台 manifest 的媒体类型对应的 config 媒体类型（OCI 配 OCI，docker 配
// docker），其他类型返回 ""。镜像制品的 artifactType 要么不写，要么写这个值：OCI 的 manifest 不带
// artifactType 时以 config 的媒体类型为准，docker 的 manifest 没有 artifactType 字段，也只能看 config。
// Validate 与 mirror verify 用同一条规则，签过名的清单不会在核对时才被判为形状不对。
func ImageConfigMediaType(manifestMediaType string) string {
	switch manifestMediaType {
	case ocispec.MediaTypeImageManifest:
		return ocispec.MediaTypeImageConfig
	case MediaTypeDockerManifest:
		return MediaTypeDockerImageConfig
	}
	return ""
}

var (
	// releaseVersionRE 是决定 K-69 允许的版本写法：正式版本，或 alpha、beta、rc 加一段数字、可再加一段数字
	// 的预发布。semver.IsValid 另外保证数字没有前导零。
	releaseVersionRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[0-9]+(\.[0-9]+)?)?$`)
	commitRE         = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestRE         = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// artifactNameRE：<种类>[/<段>...]，每段小写字母数字，中间可有 . _ -。
	artifactNameRE = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
	tupleKeyRE     = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
	tupleValueRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_:~-]*$`)
	keyIDRE        = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	dnsLabelRE     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	variantRE      = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)
	versionIDRE    = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	// keyringRE 限制厂商公钥路径的字符：它会被写进 dnf 的 .repo 与 apt 的源列表行里。
	keyringRE = regexp.MustCompile(`^/[A-Za-z0-9._/+-]+$`)
	// osPackageRE 是 <名>=<版本>；版本可带 deb 的纪元与 ~、+。
	osPackageRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]*=[A-Za-z0-9.+_~:-]+$`)
	debSuiteRE  = regexp.MustCompile(`^dists/[a-z0-9][a-z0-9.-]*/InRelease$`)
)

// 各类包允许的架构。v0.3.0 只出 amd64（决定 K-101），arm64 是总体设计 4.10 的目标，校验上不挡。
var arches = []string{"amd64", "arm64"}

// distroFormat 是各发行版的软件源格式。
var distroFormat = map[string]string{"ubuntu": FormatDeb, "debian": FormatDeb, "rocky": FormatRPM, "almalinux": FormatRPM}

// kindRule 是每种制品的形状：仓库路径、制品类型、顶层媒体类型、要不要 SBOM、SBOM 的范围。
type kindRule struct {
	// repo 是仓库路径；以 / 结尾时是前缀，后面要有一段名字。
	repo string
	// artifactTypes 是允许的 artifactType（"" 表示可以不写）。
	artifactTypes []string
	mediaTypes    []string
	sbomRequired  bool
	sbomScopes    []string
}

var kindRules = map[string]kindRule{
	// 镜像的 artifactType 还要与 manifest 的媒体类型配对，见 ImageConfigMediaType。
	KindImage: {repo: "images/", artifactTypes: []string{"", ocispec.MediaTypeImageConfig, MediaTypeDockerImageConfig},
		mediaTypes: []string{ocispec.MediaTypeImageManifest, MediaTypeDockerManifest}, sbomRequired: true, sbomScopes: []string{ScopeImage, ScopeConsoleNPM}},
	KindHostImages: {repo: "host/images", artifactTypes: []string{oci.ArtifactTypeHostImages}, mediaTypes: []string{ocispec.MediaTypeImageIndex}},
	KindHostBinaries: {repo: "host/binaries", artifactTypes: []string{oci.ArtifactTypeHostBinaries}, mediaTypes: []string{ocispec.MediaTypeImageManifest},
		sbomRequired: true, sbomScopes: []string{ScopeHostFiles}},
	KindHostAgent: {repo: "host/agent", artifactTypes: []string{oci.ArtifactTypeHostAgent}, mediaTypes: []string{ocispec.MediaTypeImageManifest},
		sbomRequired: true, sbomScopes: []string{ScopeHostFiles}},
	KindOSRepo: {repo: "host/osrepo", artifactTypes: []string{oci.ArtifactTypeOSRepo}, mediaTypes: []string{ocispec.MediaTypeImageManifest},
		sbomRequired: true, sbomScopes: []string{ScopeOSRepo}},
	KindTool: {repo: "tools/", artifactTypes: []string{oci.ArtifactTypeTool}, mediaTypes: []string{ocispec.MediaTypeImageManifest},
		sbomRequired: true, sbomScopes: []string{ScopeHostFiles}},
	KindChart:     {repo: "charts/", artifactTypes: []string{"", oci.MediaTypeHelmConfig}, mediaTypes: []string{ocispec.MediaTypeImageManifest}},
	KindInstaller: {repo: "installer", artifactTypes: []string{oci.ArtifactTypeInstaller}, mediaTypes: []string{ocispec.MediaTypeImageManifest}},
	KindDocs:      {repo: "docs", artifactTypes: []string{oci.ArtifactTypeDocs}, mediaTypes: []string{ocispec.MediaTypeImageManifest}},
	KindLicenses:  {repo: "licenses", artifactTypes: []string{oci.ArtifactTypeLicenses}, mediaTypes: []string{ocispec.MediaTypeImageManifest}},
	KindExtension: {repo: "extensions/", artifactTypes: []string{oci.ArtifactTypeExtension}, mediaTypes: []string{ocispec.MediaTypeImageIndex}},
}

// ValidationError 列出清单不合规的全部地方。errors.Is(err, ErrInvalid) 为真。
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	const show = 10
	p := e.Problems
	more := ""
	if len(p) > show {
		more = fmt.Sprintf(" (and %d more)", len(p)-show)
		p = p[:show]
	}
	return fmt.Sprintf("%s: %s%s", ErrInvalid, strings.Join(p, "; "), more)
}

func (e *ValidationError) Unwrap() error { return ErrInvalid }

type problems []string

func (p *problems) add(field, format string, a ...any) {
	*p = append(*p, field+": "+fmt.Sprintf(format, a...))
}

// ValidVersion 判断 v 是不是决定 K-69 允许的版本写法（完整的 vX.Y.Z，没有构建元数据，预发布只能是
// alpha、beta、rc 加数字）。
func ValidVersion(v string) bool {
	return semver.IsValid(v) && semver.Canonical(v) == v && releaseVersionRE.MatchString(v)
}

// Validate 检查清单的每一条规则（实现规格 supplychain §5.2），把不合规的地方全部列出。
func (m *Manifest) Validate() error {
	var p problems
	if m.APIVersion != APIVersion {
		p.add("apiVersion", "must be %q, got %q", APIVersion, m.APIVersion)
	}
	if m.Kind != Kind {
		p.add("kind", "must be %q, got %q", Kind, m.Kind)
	}
	if !ValidVersion(m.Version) {
		p.add("version", "%q is not vMAJOR.MINOR.PATCH with an optional -alpha.N, -beta.N or -rc.N (+ .n) prerelease (decision K-69)", m.Version)
	}
	if !commitRE.MatchString(m.Commit) {
		p.add("commit", "%q is not 40 lowercase hex digits", m.Commit)
	}
	if t, err := time.Parse(time.RFC3339, m.Created); err != nil || t.UTC().Format(time.RFC3339) != m.Created {
		p.add("created", "%q is not an RFC 3339 UTC time with whole seconds", m.Created)
	}
	if m.Channel != ChannelCommunity {
		p.add("channel", "must be %q, got %q", ChannelCommunity, m.Channel)
	}
	for k, v := range m.Tuple {
		if !tupleKeyRE.MatchString(k) || !tupleValueRE.MatchString(v) {
			p.add("tuple", "entry %q=%q is malformed", k, v)
		}
	}
	m.validateSigners(&p)
	pkgs := m.validatePackages(&p)
	m.validateArtifacts(&p, pkgs)
	m.validatePolicy(&p)
	if len(p) > 0 {
		return &ValidationError{Problems: p}
	}
	return nil
}

func (m *Manifest) validateSigners(p *problems) {
	if len(m.Signers.Artifacts) == 0 {
		p.add("signers.artifacts", "at least one key is required")
	}
	ids, fps := map[string]bool{}, map[string]bool{}
	hasArtifacts := false
	for i, k := range m.Signers.Artifacts {
		f := fmt.Sprintf("signers.artifacts[%d]", i)
		if !keyIDRE.MatchString(k.ID) {
			p.add(f+".id", "%q is not a key id", k.ID)
		}
		if ids[k.ID] {
			p.add(f+".id", "duplicate key id %q", k.ID)
		}
		ids[k.ID] = true
		if k.Algorithm != AlgorithmECDSAP256SHA256 {
			p.add(f+".algorithm", "must be %q, got %q", AlgorithmECDSAP256SHA256, k.Algorithm)
		}
		pub, err := trust.ParsePublicKeyPEM(k.ID, []byte(k.PEM))
		switch {
		case err != nil:
			p.add(f+".pem", "%v", err)
		case pub.Fingerprint != k.Fingerprint:
			p.add(f+".fingerprint", "%q does not match the key (%s)", k.Fingerprint, pub.Fingerprint)
		}
		if fps[k.Fingerprint] {
			p.add(f+".fingerprint", "the same key is listed twice")
		}
		fps[k.Fingerprint] = true
		if len(k.Uses) == 0 {
			p.add(f+".uses", "at least one use is required")
		}
		seen := map[string]bool{}
		for _, u := range k.Uses {
			if u != UseArtifacts && u != UseExtensions {
				p.add(f+".uses", "unknown use %q", u)
			}
			if seen[u] {
				p.add(f+".uses", "duplicate use %q", u)
			}
			seen[u] = true
		}
		hasArtifacts = hasArtifacts || k.HasUse(UseArtifacts)
		if k.NotBefore != nil && k.NotAfter != nil && !k.NotAfter.After(*k.NotBefore) {
			p.add(f, "notAfter must be after notBefore")
		}
	}
	if len(m.Signers.Artifacts) > 0 && !hasArtifacts {
		p.add("signers.artifacts", "no key is usable for %q", UseArtifacts)
	}
}

// validatePackages 检查包，返回按名字索引的包。
func (m *Manifest) validatePackages(p *problems) map[string]Package {
	out := map[string]Package{}
	bases := 0
	if len(m.Packages) == 0 {
		p.add("packages", "at least the base package is required")
	}
	for i, pk := range m.Packages {
		f := fmt.Sprintf("packages[%d]", i)
		if _, dup := out[pk.Name]; dup {
			p.add(f+".name", "duplicate package %q", pk.Name)
		}
		out[pk.Name] = pk
		switch pk.Category {
		case CategoryBase:
			bases++
			if pk.Variant != "" {
				p.add(f+".variant", "the base package has no variant")
			}
			if !pk.Required {
				p.add(f+".required", "the base package is required")
			}
		case CategoryOSRepo:
			if pk.Variant == "" {
				p.add(f+".variant", "an osrepo package needs a variant (<distro><versionID>)")
			}
		case CategoryGPU, CategoryExtensions:
		default:
			p.add(f+".category", "unknown category %q", pk.Category)
		}
		if pk.Category != CategoryBase && pk.Required {
			p.add(f+".required", "only the base package is required")
		}
		if pk.Variant != "" && !variantRE.MatchString(pk.Variant) {
			p.add(f+".variant", "%q is malformed", pk.Variant)
		}
		if !slices.Contains(arches, pk.Arch) {
			p.add(f+".arch", "unknown architecture %q", pk.Arch)
		}
		if want := PackageName(pk.Category, pk.Variant, m.Version, pk.Arch); pk.Name != want {
			p.add(f+".name", "%q does not follow matrspace-<category>[-<variant>]-<version>-<arch> (want %q)", pk.Name, want)
		}
	}
	if bases != 1 {
		p.add("packages", "exactly one base package is required, found %d", bases)
	}
	return out
}

// PackageName 是包的名字（总体设计 4.10）：matrspace-<类别>[-<变体>]-<版本>-<架构>。
func PackageName(category, variant, version, arch string) string {
	s := "matrspace-" + category
	if variant != "" {
		s += "-" + variant
	}
	return s + "-" + version + "-" + arch
}

func (m *Manifest) validateArtifacts(p *problems, pkgs map[string]Package) {
	if len(m.Artifacts) == 0 {
		p.add("artifacts", "at least one artifact is required")
	}
	byName := map[string]*Artifact{}
	for i := range m.Artifacts {
		a := &m.Artifacts[i]
		if _, dup := byName[a.Name]; dup {
			p.add(fmt.Sprintf("artifacts[%d].name", i), "duplicate artifact %q", a.Name)
		}
		byName[a.Name] = a
	}
	refs := map[string]string{}
	used := map[string]bool{}
	for i := range m.Artifacts {
		a := &m.Artifacts[i]
		f := fmt.Sprintf("artifacts[%d] (%s)", i, a.Name)
		pk, ok := pkgs[a.Package]
		if !ok {
			p.add(f+".package", "unknown package %q", a.Package)
		}
		used[a.Package] = true
		ref := a.Repository + ":" + a.Tag
		if other, dup := refs[ref]; dup {
			p.add(f, "repository and tag %s are also used by %s", ref, other)
		}
		refs[ref] = a.Name
		m.validateArtifact(p, f, a, pk, byName)
	}
	for _, pk := range m.Packages {
		if !used[pk.Name] {
			p.add("packages", "package %q has no artifacts", pk.Name)
		}
	}
}

func (m *Manifest) validateArtifact(p *problems, f string, a *Artifact, pk Package, byName map[string]*Artifact) {
	rule, ok := kindRules[a.Kind]
	if !ok {
		p.add(f+".kind", "unknown kind %q", a.Kind)
		return
	}
	if !artifactNameRE.MatchString(a.Name) || (a.Name != a.Kind && !strings.HasPrefix(a.Name, a.Kind+"/")) {
		p.add(f+".name", "must be %q or start with %q and use lowercase segments", a.Kind, a.Kind+"/")
	}
	ref := registry.Reference{Registry: "localhost", Repository: a.Repository, Reference: a.Tag}
	if err := ref.ValidateRepository(); err != nil || a.Repository == Repository {
		p.add(f+".repository", "%q is not a valid repository path", a.Repository)
	}
	if strings.HasSuffix(rule.repo, "/") {
		if !strings.HasPrefix(a.Repository, rule.repo) || len(a.Repository) == len(rule.repo) {
			p.add(f+".repository", "a %s lives under %q", a.Kind, rule.repo)
		}
	} else if a.Repository != rule.repo {
		p.add(f+".repository", "a %s lives in %q", a.Kind, rule.repo)
	}
	if err := ref.ValidateReferenceAsTag(); err != nil || oci.FallbackTagRE.MatchString(a.Tag) {
		p.add(f+".tag", "%q is not a valid tag", a.Tag)
	}
	if !digestRE.MatchString(string(a.Digest)) {
		p.add(f+".digest", "%q is not sha256:<64 lowercase hex>", a.Digest)
	}
	if !slices.Contains(rule.mediaTypes, a.MediaType) {
		p.add(f+".mediaType", "%q is not allowed for a %s", a.MediaType, a.Kind)
	}
	if !slices.Contains(rule.artifactTypes, a.ArtifactType) {
		p.add(f+".artifactType", "%q is not allowed for a %s", a.ArtifactType, a.Kind)
	}
	if a.Size <= 0 || a.Size > oci.MaxMetadataBytes {
		p.add(f+".size", "%d is outside 1..%d", a.Size, oci.MaxMetadataBytes)
	}
	m.validateTag(p, f, a, pk)

	// 只属于某一种制品的字段。
	if a.Kind == KindImage {
		if want := "linux/" + pk.Arch; a.Platform != want {
			p.add(f+".platform", "must be %q, got %q", want, a.Platform)
		}
		validateRoles(p, f, a.Roles)
		validateImage(p, f, a)
	} else {
		if a.Platform != "" {
			p.add(f+".platform", "only images have a platform")
		}
		if len(a.Roles) > 0 {
			p.add(f+".roles", "only images have roles")
		}
		if a.Image != nil {
			p.add(f+".image", "only images have image info")
		}
	}
	if a.Kind == KindHostImages {
		validateHostImages(p, f, a, byName)
	} else if a.HostImages != nil {
		p.add(f+".hostImages", "only host-images artifacts have it")
	}
	if a.Kind == KindOSRepo {
		validateOSRepo(p, f, a, pk)
	} else if a.OSRepo != nil {
		p.add(f+".osrepo", "only osrepo artifacts have it")
	}
	validateSBOMs(p, f, a, rule)
}

// validateTag 检查标签与版本、包的对应关系（实现规格 supplychain §4.1 的标签写法）。镜像、主机二进制、
// 工具与 chart 的标签取上游或组件自己的版本，只做通用的写法检查。
func (m *Manifest) validateTag(p *problems, f string, a *Artifact, pk Package) {
	var want string
	switch a.Kind {
	case KindHostImages:
		if a.HostImages != nil {
			want = m.Version + "-" + a.HostImages.Kubernetes + "-" + pk.Arch
		}
	case KindHostAgent, KindInstaller, KindLicenses:
		want = m.Version + "-" + pk.Arch
	case KindOSRepo:
		want = pk.Variant + "-" + m.Version + "-" + pk.Arch
	case KindDocs:
		want = m.Version
	case KindHostBinaries, KindTool:
		if !strings.HasSuffix(a.Tag, "-"+pk.Arch) {
			p.add(f+".tag", "%q does not end with the architecture -%s", a.Tag, pk.Arch)
		}
	}
	if want != "" && a.Tag != want {
		p.add(f+".tag", "must be %q, got %q", want, a.Tag)
	}
}

func validateRoles(p *problems, f string, roles []string) {
	seen := map[string]bool{}
	for _, r := range roles {
		if seen[r] {
			p.add(f+".roles", "duplicate role %q", r)
		}
		seen[r] = true
		if r == RoleHubSystem || r == RoleMemberSystem {
			continue
		}
		if name, ok := strings.CutPrefix(r, RoleHubExtensionPrefix); ok && dnsLabelRE.MatchString(name) {
			continue
		}
		p.add(f+".roles", "unknown role %q", r)
	}
}

func validateImage(p *problems, f string, a *Artifact) {
	if want := ImageConfigMediaType(a.MediaType); a.ArtifactType != "" && want != "" && a.ArtifactType != want {
		p.add(f+".artifactType", "%q does not go with a %s; an image either omits artifactType or uses its config media type %q", a.ArtifactType, a.MediaType, want)
	}
	if a.Image == nil {
		p.add(f+".image", "an image needs image.canonical")
		return
	}
	ref, err := registry.ParseReference(a.Image.Canonical)
	switch {
	case err != nil:
		p.add(f+".image.canonical", "%q: %v", a.Image.Canonical, err)
		return
	case ref.ValidateReferenceAsTag() != nil:
		p.add(f+".image.canonical", "%q must name a tag, not a digest", a.Image.Canonical)
	case strings.Contains(ref.Registry, ":"):
		p.add(f+".image.canonical", "%q: the registry host must not carry a port", a.Image.Canonical)
	}
	if ref.Reference != a.Tag {
		p.add(f+".image.canonical", "tag %q differs from the artifact tag %q", ref.Reference, a.Tag)
	}
	if want := "images/" + ref.Registry + "/" + ref.Repository; a.Repository != want {
		p.add(f+".repository", "must be %q for %s", want, a.Image.Canonical)
	}
	if a.Image.UpstreamIndexDigest != "" && !digestRE.MatchString(string(a.Image.UpstreamIndexDigest)) {
		p.add(f+".image.upstreamIndexDigest", "%q is not sha256:<64 lowercase hex>", a.Image.UpstreamIndexDigest)
	}
}

func validateHostImages(p *problems, f string, a *Artifact, byName map[string]*Artifact) {
	h := a.HostImages
	if h == nil {
		p.add(f+".hostImages", "a host-images artifact needs hostImages")
		return
	}
	if !semver.IsValid(h.Kubernetes) || semver.Canonical(h.Kubernetes) != h.Kubernetes {
		p.add(f+".hostImages.kubernetes", "%q is not vMAJOR.MINOR.PATCH", h.Kubernetes)
	}
	if len(h.Images) == 0 {
		p.add(f+".hostImages.images", "at least one image is required")
	}
	seen := map[string]bool{}
	for _, n := range h.Images {
		if seen[n] {
			p.add(f+".hostImages.images", "duplicate image %q", n)
		}
		seen[n] = true
		img, ok := byName[n]
		switch {
		case !ok:
			p.add(f+".hostImages.images", "unknown artifact %q", n)
		case img.Kind != KindImage || !img.HasRole(RoleMemberSystem):
			p.add(f+".hostImages.images", "%q is not an image with role %s", n, RoleMemberSystem)
		}
	}
}

func validateOSRepo(p *problems, f string, a *Artifact, pk Package) {
	r := a.OSRepo
	if r == nil {
		p.add(f+".osrepo", "an osrepo artifact needs osrepo")
		return
	}
	if pk.Category != CategoryOSRepo {
		p.add(f+".package", "an osrepo artifact belongs to an osrepo package")
	}
	format, known := distroFormat[r.Distro]
	if !known {
		p.add(f+".osrepo.distro", "unknown distro %q", r.Distro)
	} else if r.Format != format {
		p.add(f+".osrepo.format", "%s repositories are %q, got %q", r.Distro, format, r.Format)
	}
	if !versionIDRE.MatchString(r.VersionID) {
		p.add(f+".osrepo.versionID", "%q is malformed", r.VersionID)
	}
	if pk.Variant != r.Distro+r.VersionID {
		p.add(f+".osrepo", "package variant %q does not match %s%s", pk.Variant, r.Distro, r.VersionID)
	}
	if want := KindOSRepo + "/" + r.Distro + r.VersionID; a.Name != want {
		p.add(f+".name", "must be %q", want)
	}
	if !keyringRE.MatchString(r.VendorKeyring) || path.Clean(r.VendorKeyring) != r.VendorKeyring {
		p.add(f+".osrepo.vendorKeyring", "%q is not a clean absolute path", r.VendorKeyring)
	}
	if len(r.Metadata) == 0 {
		p.add(f+".osrepo.metadata", "at least one metadata file is required")
	}
	seen := map[string]bool{}
	hasRepomd := false
	for _, md := range r.Metadata {
		if !LocalPath(md.Path) {
			p.add(f+".osrepo.metadata", "path %q is not a clean relative path", md.Path)
		}
		if seen[md.Path] {
			p.add(f+".osrepo.metadata", "duplicate path %q", md.Path)
		}
		seen[md.Path] = true
		if !digestRE.MatchString(string(md.Digest)) {
			p.add(f+".osrepo.metadata", "digest of %q is malformed", md.Path)
		}
		switch r.Format {
		case FormatRPM:
			hasRepomd = hasRepomd || md.Path == "repodata/repomd.xml"
		case FormatDeb:
			if !debSuiteRE.MatchString(md.Path) {
				p.add(f+".osrepo.metadata", "%q is not dists/<suite>/InRelease", md.Path)
			}
		}
	}
	if r.Format == FormatRPM && !hasRepomd {
		p.add(f+".osrepo.metadata", "an rpm repository needs repodata/repomd.xml")
	}
	pseen := map[string]bool{}
	for _, s := range r.Packages {
		if !osPackageRE.MatchString(s) {
			p.add(f+".osrepo.packages", "%q is not <name>=<version>", s)
		}
		if pseen[s] {
			p.add(f+".osrepo.packages", "duplicate entry %q", s)
		}
		pseen[s] = true
	}
}

func validateSBOMs(p *problems, f string, a *Artifact, rule kindRule) {
	if rule.sbomRequired && len(a.SBOMs) == 0 {
		p.add(f+".sboms", "a %s needs an SBOM", a.Kind)
	}
	scopes, digests := map[string]bool{}, map[digest.Digest]bool{}
	for _, s := range a.SBOMs {
		if !digestRE.MatchString(string(s.Digest)) {
			p.add(f+".sboms", "digest %q is malformed", s.Digest)
		}
		if digests[s.Digest] {
			p.add(f+".sboms", "duplicate SBOM %s", s.Digest)
		}
		digests[s.Digest] = true
		if s.Format != SBOMFormatSPDX23 {
			p.add(f+".sboms", "format must be %q, got %q", SBOMFormatSPDX23, s.Format)
		}
		allowed := rule.sbomScopes
		if len(allowed) == 0 {
			allowed = []string{ScopeImage, ScopeConsoleNPM, ScopeHostFiles, ScopeOSRepo}
		}
		if !slices.Contains(allowed, s.Scope) {
			p.add(f+".sboms", "scope %q is not allowed for a %s", s.Scope, a.Kind)
		}
		// 每个范围至多一份：mirror verify --sbom-out 按 <制品名>/<范围>.spdx.json 写出。
		if scopes[s.Scope] {
			p.add(f+".sboms", "two SBOMs with scope %q", s.Scope)
		}
		scopes[s.Scope] = true
	}
}

func (m *Manifest) validatePolicy(p *problems) {
	for _, l := range []struct {
		field string
		names []string
	}{
		{"policy.firstPartyExtensionNames", m.Policy.FirstPartyExtensionNames},
		{"policy.protectedNamespaces", m.Policy.ProtectedNamespaces},
	} {
		field := l.field
		seen := map[string]bool{}
		for _, n := range l.names {
			if !dnsLabelRE.MatchString(n) {
				p.add(field, "%q is not a DNS label", n)
			}
			if seen[n] {
				p.add(field, "duplicate entry %q", n)
			}
			seen[n] = true
		}
	}
	for i, raw := range m.Policy.SystemExtensions {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			p.add(fmt.Sprintf("policy.systemExtensions[%d]", i), "must be a JSON object")
		}
	}
}

// LocalPath 判断 s 是不是层内干净的相对路径：/ 分隔、不以 / 开头、没有 . 与 .. 段、不含 NUL 与反斜杠。
func LocalPath(s string) bool {
	if s == "" || strings.HasPrefix(s, "/") || strings.ContainsAny(s, "\x00\\") || path.Clean(s) != s {
		return false
	}
	for seg := range strings.SplitSeq(s, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
