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
	"slices"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// 版本清单的类型标识。
const (
	APIVersion = "release.matrspace.com/v1alpha1"
	Kind       = "ReleaseManifest"
)

// Repository 是版本清单在仓库里的路径（相对端点的前缀），标签是版本号（实现规格 supplychain §4.1）。
const Repository = "release/manifest"

// MaxLayerBytes 是清单这一层 JSON 的上限（实现规格 supplychain §5.2）。
const MaxLayerBytes = 4 << 20

// 制品的种类（Artifact.Kind）。版本清单自己不在 artifacts 里。
const (
	KindImage        = "image"
	KindHostImages   = "host-images"
	KindHostBinaries = "host-binaries"
	KindHostAgent    = "host-agent"
	KindOSRepo       = "osrepo"
	KindTool         = "tool"
	KindChart        = "chart"
	KindInstaller    = "installer"
	KindDocs         = "docs"
	KindLicenses     = "licenses"
	KindExtension    = "extension"
)

// 包的类别（Package.Category，总体设计 4.10 的包命名 matrspace-<类别>[-<变体>]-<版本>-<架构>）。
// model 是保留的类别，v0.3.0 不出。
const (
	CategoryBase       = "base"
	CategoryOSRepo     = "osrepo"
	CategoryGPU        = "gpu"
	CategoryExtensions = "extensions"
)

// 镜像的角色（Artifact.Roles，实现规格 supplychain §4.3）。
const (
	// RoleHubSystem 的镜像在安装 hub 时以规范名导入 containerd 并钉住。
	RoleHubSystem = "hub-system"
	// RoleMemberSystem 的镜像进系统镜像包 host/images，由主机 agent 导入成员节点并钉住。
	RoleMemberSystem = "member-system"
	// RoleHubExtensionPrefix 加扩展名是 hub 上系统扩展的镜像，按 digest 从内置仓库拉取。
	RoleHubExtensionPrefix = "hub-extension:"
)

// 发版公钥的用途（PublicKey.Uses）。
const (
	UseArtifacts  = "artifacts"
	UseExtensions = "extensions"
)

// AlgorithmECDSAP256SHA256 是发版公钥唯一的算法（决定 K-93）。
const AlgorithmECDSAP256SHA256 = "ecdsa-p256-sha256"

// ChannelCommunity 是社区通道（总体设计 1.8）；subscription 是保留值，v0.3.0 不认。
const ChannelCommunity = "community"

// SBOMFormatSPDX23 是 SBOM 的格式（决定 K-98）。
const SBOMFormatSPDX23 = "spdx-json@2.3"

// SBOM 的范围（SBOMRef.Scope 与 referrer 上的 com.matrspace.sbom.scope 注解）。
const (
	ScopeImage      = "image"
	ScopeConsoleNPM = "console-npm"
	ScopeHostFiles  = "host-files"
	ScopeOSRepo     = "osrepo"
)

// 离线软件源的格式（OSRepoInfo.Format）。
const (
	FormatDeb = "deb"
	FormatRPM = "rpm"
)

// Manifest 是一个版本的版本清单（实现规格 supplychain §5.1）。
type Manifest struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	// Version 是带 v 的语义化版本，写法见包注释（决定 K-69）。
	Version string `json:"version"`
	// Commit 是 40 位小写十六进制的提交；带 -dirty 的构建不签名。
	Commit string `json:"commit"`
	// Created 是 RFC 3339 的 UTC 时间（= SOURCE_DATE_EPOCH），整秒。
	Created string `json:"created"`
	// Channel 是发布通道，v0.3.0 只有 community。
	Channel string `json:"channel"`
	// Tuple 是版本元组（总体设计 10.4）：kubernetes、containerd、runc、cniPlugins、crictl、etcd、coredns、
	// pause、cilium、helm、zot、go，以及别的规格加组件时加的键。
	Tuple    map[string]string `json:"tuple"`
	Signers  Signers           `json:"signers"`
	Packages []Package         `json:"packages"`
	// Artifacts 是这个版本的全部制品（版本清单自己除外）。
	Artifacts []Artifact `json:"artifacts"`
	Policy    Policy     `json:"policy"`
}

// Signers 是签制品用的发版公钥。
type Signers struct {
	Artifacts []PublicKey `json:"artifacts"`
}

// PublicKey 是一把发版公钥（实现规格 supplychain §3.1 的“发版制品密钥”）。
type PublicKey struct {
	// ID 是钥匙标识，如 matrspace-release-2026。
	ID string `json:"id"`
	// Algorithm 只能是 ecdsa-p256-sha256。
	Algorithm string `json:"algorithm"`
	// PEM 是 SubjectPublicKeyInfo 的 PEM（PUBLIC KEY）。
	PEM string `json:"pem"`
	// Fingerprint 是 sha256:<SPKI DER 的 SHA-256>，与 PEM 一致。
	Fingerprint string `json:"fingerprint"`
	// Uses 是用途：artifacts（发布制品）、extensions（阶段二的 TrustRoot matrspace）。
	Uses []string `json:"uses"`
	// NotBefore、NotAfter 只用于阶段二扩展的 TrustRoot（RFC 0003 §4.5）；发布验签不看有效期
	// （总体设计 4.10“供应链不可撤回”，实现规格 supplychain §1 C18）。
	NotBefore *time.Time `json:"notBefore,omitempty"`
	NotAfter  *time.Time `json:"notAfter,omitempty"`
}

// HasUse 表示这把钥匙有用途 use。
func (k PublicKey) HasUse(use string) bool { return slices.Contains(k.Uses, use) }

// Package 是一个离线包（总体设计 4.10 的四类包）。
type Package struct {
	// Name 是 matrspace-<类别>[-<变体>]-<版本>-<架构>，如 matrspace-base-v0.3.0-amd64。
	Name     string `json:"name"`
	Category string `json:"category"`
	// Variant 是变体，osrepo 必填（如 rocky9.7），gpu 可选，base 没有。
	Variant string `json:"variant,omitempty"`
	Arch    string `json:"arch"`
	// Required 只有 base 为真。
	Required bool `json:"required"`
}

// Artifact 是版本里的一个制品。
type Artifact struct {
	// Name 唯一，形如 <种类>/<名>：image/kube-apiserver、host-binaries/v1.36.8、chart/matrspace、osrepo/rocky9.7；
	// installer、docs、licenses 可以只写种类。
	Name string `json:"name"`
	// Kind 见 Kind* 常量。
	Kind string `json:"kind"`
	// Package 是所属包的名字。
	Package string `json:"package"`
	// Repository 是相对端点前缀的仓库路径。
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	// Digest、MediaType、Size 是制品顶层 manifest（或 index）的描述符；取用方只按它寻址。
	Digest       digest.Digest `json:"digest"`
	MediaType    string        `json:"mediaType"`
	ArtifactType string        `json:"artifactType,omitempty"`
	Size         int64         `json:"size"`
	// Platform 是镜像的平台，如 linux/amd64（只用于 image）。
	Platform string `json:"platform,omitempty"`
	// Roles 是镜像的角色（只用于 image）。
	Roles      []string        `json:"roles,omitempty"`
	Image      *ImageInfo      `json:"image,omitempty"`
	HostImages *HostImagesInfo `json:"hostImages,omitempty"`
	OSRepo     *OSRepoInfo     `json:"osrepo,omitempty"`
	SBOMs      []SBOMRef       `json:"sboms,omitempty"`
}

// Descriptor 返回制品顶层对象的描述符。
func (a Artifact) Descriptor() ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: a.MediaType, Digest: a.Digest, Size: a.Size, ArtifactType: a.ArtifactType}
}

// HasRole 表示制品有角色 role。
func (a Artifact) HasRole(role string) bool { return slices.Contains(a.Roles, role) }

// ImageInfo 是镜像制品的补充信息。
type ImageInfo struct {
	// Canonical 是规范名（带仓库主机与标签），如 registry.k8s.io/kube-apiserver:v1.36.8；系统镜像以它导入
	// containerd（决定 K-100）。
	Canonical string `json:"canonical"`
	// UpstreamIndexDigest 是上游多架构 index 的 digest（images.lock 第 2 列），只作出处记录。
	UpstreamIndexDigest digest.Digest `json:"upstreamIndexDigest,omitempty"`
}

// HostImagesInfo 是系统镜像包的补充信息。
type HostImagesInfo struct {
	// Kubernetes 是这包镜像对应的 Kubernetes 版本，如 v1.36.8。
	Kubernetes string `json:"kubernetes"`
	// Images 是包里各镜像的制品名，每个都是带 member-system 角色的 image 制品；index 的子项与它们一一对应。
	Images []string `json:"images"`
}

// OSRepoInfo 是离线软件源的补充信息（决定 K-102）。
type OSRepoInfo struct {
	// Distro 是 ubuntu、debian、rocky 或 almalinux。
	Distro string `json:"distro"`
	// VersionID 是 /etc/os-release 的 VERSION_ID，如 24.04、13、9.7。
	VersionID string `json:"versionID"`
	// Format 是 deb 或 rpm。
	Format string `json:"format"`
	// Metadata 是软件源元数据文件（rpm：repodata/repomd.xml；deb：dists/<suite>/InRelease）的 digest。
	// 元数据由厂商签名链覆盖各个包，它的 digest 进签名的清单，把厂商的签名链锚到这个版本上。
	Metadata []FileDigest `json:"metadata"`
	// VendorKeyring 是主机上校验包签名用的厂商公钥路径，如 /etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9。
	VendorKeyring string `json:"vendorKeyring"`
	// Packages 是 <名>=<版本> 的列表，供预检 O-03 匹配与人读。
	Packages []string `json:"packages"`
}

// FileDigest 是层里一个文件的 digest。
type FileDigest struct {
	// Path 是层内的相对路径（/ 分隔）。
	Path   string        `json:"path"`
	Digest digest.Digest `json:"digest"`
}

// SBOMRef 是制品的一份 SBOM（以制品为 subject 的 referrer，决定 K-98）。
type SBOMRef struct {
	// Digest 是 SBOM referrer manifest 的 digest。
	Digest digest.Digest `json:"digest"`
	// Format 只能是 spdx-json@2.3。
	Format string `json:"format"`
	// Scope 是 image、console-npm、host-files 或 osrepo。
	Scope string `json:"scope"`
}

// Policy 是 RFC 要求随签名的版本清单下发的列表（总体设计 4.10；RFC 0003 §3.8、§12.1；RFC 0001 §14；
// RFC 0004 §17.7）。
type Policy struct {
	// FirstPartyExtensionNames 是第一方扩展的名字，v0.3.0 是 cluster-lifecycle 等。
	FirstPartyExtensionNames []string `json:"firstPartyExtensionNames"`
	// ProtectedNamespaces 是扩展不可点名的受保护命名空间（RFC 0001 §14 表）。
	ProtectedNamespaces []string `json:"protectedNamespaces"`
	// SystemExtensions 的结构归 RFC 0003 §12.1、RFC 0004 §17.7，阶段二的扩展控制器才解读；v0.3.0 为空，
	// 这里只要求每项是 JSON 对象。
	SystemExtensions []json.RawMessage `json:"systemExtensions"`
}

// FindArtifact 按名字找制品。
func (m *Manifest) FindArtifact(name string) (*Artifact, bool) {
	for i := range m.Artifacts {
		if m.Artifacts[i].Name == name {
			return &m.Artifacts[i], true
		}
	}
	return nil, false
}

// FindPackage 按名字找包。
func (m *Manifest) FindPackage(name string) (*Package, bool) {
	for i := range m.Packages {
		if m.Packages[i].Name == name {
			return &m.Packages[i], true
		}
	}
	return nil, false
}

// ArtifactsOf 返回属于包 pkg 的制品，保持清单里的顺序。
func (m *Manifest) ArtifactsOf(pkg string) []Artifact {
	var out []Artifact
	for _, a := range m.Artifacts {
		if a.Package == pkg {
			out = append(out, a)
		}
	}
	return out
}

// ArtifactSigners 返回用途含 artifacts 的发版公钥。
func (m *Manifest) ArtifactSigners() []PublicKey {
	var out []PublicKey
	for _, k := range m.Signers.Artifacts {
		if k.HasUse(UseArtifacts) {
			out = append(out, k)
		}
	}
	return out
}
