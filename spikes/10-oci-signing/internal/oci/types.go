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

// Package oci 是验证 10 的原型：扩展包的 OCI 形状（RFC 0003 §3.1、§3.2、§5.1）与仓库访问。
package oci

// 媒体类型与注解，取自 RFC 0003 §3.1、§3.2、§4.1、§5.1。
const (
	ArtifactTypeExtension   = "application/vnd.matrspace.extension.v1"
	ArtifactTypeMetadata    = "application/vnd.matrspace.extension.metadata.v1"
	MediaTypeMetadataLayer  = "application/vnd.matrspace.extension.metadata.v1+yaml"
	ArtifactTypeUI          = "application/vnd.matrspace.extension.ui.v1"
	MediaTypeUILayer        = "application/vnd.matrspace.extension.ui.v1.tar+gzip"
	ArtifactTypeResources   = "application/vnd.matrspace.extension.resources.v1"
	MediaTypeResourcesLayer = "application/vnd.matrspace.extension.resources.v1.tar+gzip"

	MediaTypeHelmConfig = "application/vnd.cncf.helm.config.v1+json"
	MediaTypeHelmChart  = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"

	ArtifactTypeCatalog          = "application/vnd.matrspace.catalog.v1"
	MediaTypeCatalogLayer        = "application/vnd.matrspace.catalog.v1+json"
	ArtifactTypeRevocations      = "application/vnd.matrspace.catalog.revocations.v1"
	MediaTypeRevocationsLayer    = "application/vnd.matrspace.catalog.revocations.v1+json"
	ArtifactTypeSigstoreBundle03 = "application/vnd.dev.sigstore.bundle.v0.3+json"

	MediaTypeEmpty = "application/vnd.oci.empty.v1+json"

	AnnotationPart    = "com.matrspace.extension.part"
	AnnotationName    = "com.matrspace.extension.name"
	AnnotationVersion = "com.matrspace.extension.version"
)

// Parts 是五类子制品的注解取值（RFC 0003 §3.2）。
var Parts = []string{"metadata", "hub-chart", "agent-chart", "ui", "resources"}
