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

// Package oci 是供应链的 OCI 一层：制品的媒体类型与注解、仓库与本地 OCI layout 的统一访问、
// referrer 的发现（Referrers API、回退标签、layout 前驱三条路合并）、带 referrer 的复制，以及构建
// 确定性制品的小工具。
//
// 端点有两种形态（总体设计 4.10；RFC 0003 §4.6）：
//   - 远端仓库 <host[:port]>/<前缀>，仓库路径是 <前缀>/<repo>；
//   - 本地 OCI layout（离线包里的 oci/ 目录），整个包共用一个 blob 存储，引用名写成 <repo>:<tag>。
//
// 发现与复制的做法取自验证 10（docs/validations/10-oci-signing.md）：发现时 API 与回退标签两条路都读、
// 结果合并；复制时先复制制品，再在目标仓库已存在之后探测一次 Referrers API，告诉 oras-go 是否由客户端
// 维护回退标签，最后递归复制全部 referrer。
package oci

import "regexp"

// 平台自己的制品类型与层类型（实现规格 supplychain §4.1、§4.2，决定 SC-5）。
const (
	ArtifactTypeReleaseManifest = "application/vnd.matrspace.release.manifest.v1"
	MediaTypeReleaseManifest    = "application/vnd.matrspace.release.manifest.v1+json"
	ArtifactTypeHostImages      = "application/vnd.matrspace.host.images.v1"
	ArtifactTypeHostBinaries    = "application/vnd.matrspace.host.binaries.v1"
	ArtifactTypeHostAgent       = "application/vnd.matrspace.host.agent.v1"
	ArtifactTypeOSRepo          = "application/vnd.matrspace.host.osrepo.v1"
	MediaTypeOSRepoLayer        = "application/vnd.matrspace.host.osrepo.v1.tar+gzip"
	MediaTypeHostFileGzip       = "application/vnd.matrspace.host.file.v1+gzip"
	MediaTypeHostArchive        = "application/vnd.matrspace.host.archive.v1.tar+gzip"
	ArtifactTypeTool            = "application/vnd.matrspace.tool.v1"
	ArtifactTypeInstaller       = "application/vnd.matrspace.installer.v1"
	MediaTypeInstallerLayer     = "application/vnd.matrspace.installer.v1.tar+gzip"
	ArtifactTypeDocs            = "application/vnd.matrspace.docs.v1"
	MediaTypeDocsLayer          = "application/vnd.matrspace.docs.v1.tar+gzip"
	ArtifactTypeLicenses        = "application/vnd.matrspace.licenses.v1"
	MediaTypeLicensesLayer      = "application/vnd.matrspace.licenses.v1.tar+gzip"
)

// 第三方约定的类型：sigstore bundle（cosign v3 的签名 referrer）、SPDX、Helm 与 OCI 空描述符。
const (
	ArtifactTypeSigstoreBundle = "application/vnd.dev.sigstore.bundle.v0.3+json"
	ArtifactTypeSPDX           = "application/spdx+json"
	MediaTypeSPDX              = "application/spdx+json"
	MediaTypeHelmConfig        = "application/vnd.cncf.helm.config.v1+json"
	MediaTypeHelmChart         = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
	MediaTypeEmpty             = "application/vnd.oci.empty.v1+json"
	// MediaTypeInToto 是 DSSE 信封里 in-toto 声明的载荷类型。
	MediaTypeInToto = "application/vnd.in-toto+json"
	// InTotoStatementType 是 in-toto 声明 v1 的 _type。
	InTotoStatementType = "https://in-toto.io/Statement/v1"
	// CosignSignPredicateType 是 cosign v3 `sign` 写进 in-toto 声明的谓词类型。只有这个谓词算签名：
	// 同一把钥匙签的 attestation 也以制品为 subject，sigstore-go 照样验过（验证 10 §5.6）。
	CosignSignPredicateType = "https://sigstore.dev/cosign/sign/v1"
)

// 注解与 containerd 标签。
const (
	// AnnotationBundleContent 与 AnnotationBundlePredicateType 是 cosign v3 写在签名 referrer 上的注解。
	AnnotationBundleContent       = "dev.sigstore.bundle.content"
	AnnotationBundlePredicateType = "dev.sigstore.bundle.predicateType"
	AnnotationContainerdName      = "io.containerd.image.name"
	AnnotationFileMode            = "com.matrspace.file.mode"
	AnnotationUncompressedSize    = "com.matrspace.file.uncompressed-size"
	AnnotationSBOMScope           = "com.matrspace.sbom.scope" // image | console-npm | host-files | osrepo
	LabelPinned                   = "io.cri-containerd.pinned=pinned"
)

// 扩展包与目录的类型（RFC 0003 §3.1、§3.2、§5.1），沿用验证 10 原型；阶段一只有 ext mirror 的测试用它们。
const (
	ArtifactTypeExtension     = "application/vnd.matrspace.extension.v1"
	ArtifactTypeMetadata      = "application/vnd.matrspace.extension.metadata.v1"
	MediaTypeMetadataLayer    = "application/vnd.matrspace.extension.metadata.v1+yaml"
	ArtifactTypeUI            = "application/vnd.matrspace.extension.ui.v1"
	MediaTypeUILayer          = "application/vnd.matrspace.extension.ui.v1.tar+gzip"
	ArtifactTypeResources     = "application/vnd.matrspace.extension.resources.v1"
	MediaTypeResourcesLayer   = "application/vnd.matrspace.extension.resources.v1.tar+gzip"
	ArtifactTypeCatalog       = "application/vnd.matrspace.catalog.v1"
	MediaTypeCatalogLayer     = "application/vnd.matrspace.catalog.v1+json"
	ArtifactTypeRevocations   = "application/vnd.matrspace.catalog.revocations.v1"
	MediaTypeRevocationsLayer = "application/vnd.matrspace.catalog.revocations.v1+json"
	AnnotationPart            = "com.matrspace.extension.part"
	AnnotationName            = "com.matrspace.extension.name"
	AnnotationVersion         = "com.matrspace.extension.version"
)

// ExtensionParts 是扩展包五类子制品的注解取值（RFC 0003 §3.2）。
var ExtensionParts = []string{"metadata", "hub-chart", "agent-chart", "ui", "resources"}

// FallbackTagRE 匹配 distribution-spec v1.1.1 的回退标签 sha256-<digest>。复制时不照搬源里的回退标签，
// 按目标仓库的能力重新生成；按标签列表发现版本时也要滤掉它们（验证 10 §5.5）。
var FallbackTagRE = regexp.MustCompile(`^sha256-[0-9a-f]{64}$`)
