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
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
)

// Pusher 是 oras.Target 里构建包需要的那一部分。
type Pusher interface {
	content.Pusher
	content.Resolver
	content.Tagger
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// pushBlob 推送一个 blob（已存在则跳过），返回描述符。
func pushBlob(ctx context.Context, t content.Pusher, mediaType string, data []byte) (ocispec.Descriptor, error) {
	desc := content.NewDescriptorFromBytes(mediaType, data)
	if ex, ok := t.(content.ReadOnlyStorage); ok {
		if has, err := ex.Exists(ctx, desc); err == nil && has {
			return desc, nil
		}
	}
	if err := t.Push(ctx, desc, bytes.NewReader(data)); err != nil {
		return desc, fmt.Errorf("push %s: %w", mediaType, err)
	}
	return desc, nil
}

// emptyConfig 推送 OCI 空描述符的内容 `{}`。
func emptyConfig(ctx context.Context, t content.Pusher) (ocispec.Descriptor, error) {
	return pushBlob(ctx, t, MediaTypeEmpty, []byte("{}"))
}

// pushManifest 推送一个 image manifest，返回它的描述符（带 artifactType）。
func pushManifest(ctx context.Context, t content.Pusher, m ocispec.Manifest) (ocispec.Descriptor, error) {
	m.Versioned.SchemaVersion = 2
	m.MediaType = ocispec.MediaTypeImageManifest
	data, err := json.Marshal(m)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	desc, err := pushBlob(ctx, t, ocispec.MediaTypeImageManifest, data)
	if err != nil {
		return desc, err
	}
	desc.ArtifactType = m.ArtifactType
	if desc.ArtifactType == "" {
		desc.ArtifactType = m.Config.MediaType
	}
	return desc, nil
}

// singleLayerArtifact 推送一个“空 config + 一层”的制品 manifest（OCI 1.1 推荐的制品写法）。
func singleLayerArtifact(ctx context.Context, t content.Pusher, artifactType, layerType string, layer []byte, ann map[string]string) (ocispec.Descriptor, error) {
	cfg, err := emptyConfig(ctx, t)
	if err != nil {
		return cfg, err
	}
	l, err := pushBlob(ctx, t, layerType, layer)
	if err != nil {
		return l, err
	}
	return pushManifest(ctx, t, ocispec.Manifest{
		ArtifactType: artifactType,
		Config:       cfg,
		Layers:       []ocispec.Descriptor{l},
		Annotations:  ann,
	})
}

// tarGz 把若干文件打成确定性的 tar.gz（固定时间戳与顺序，同样的输入得到同样的 digest）。
func tarGz(files map[string]string) ([]byte, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.ModTime = epoch
	tw := tar.NewWriter(gz)
	for _, n := range names {
		body := []byte(files[n])
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(body)), ModTime: epoch, Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(body); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// chart 推送一个标准的 Helm chart manifest（config 与层的媒体类型沿用 Helm，附录 A 第 8 条）。
func chart(ctx context.Context, t content.Pusher, chartName, version, side string) (ocispec.Descriptor, error) {
	chartYAML := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\nappVersion: %q\ndescription: spike chart (%s side)\ntype: application\n", chartName, version, version, side)
	files := map[string]string{
		chartName + "/Chart.yaml":               chartYAML,
		chartName + "/values.yaml":              "message: hello\n",
		chartName + "/templates/configmap.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-" + side + "\ndata:\n  message: {{ .Values.message | quote }}\n",
	}
	tgz, err := tarGz(files)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	cfgJSON, _ := json.Marshal(map[string]any{
		"apiVersion": "v2", "name": chartName, "version": version, "appVersion": version,
		"description": "spike chart (" + side + " side)", "type": "application",
	})
	cfg, err := pushBlob(ctx, t, MediaTypeHelmConfig, cfgJSON)
	if err != nil {
		return cfg, err
	}
	layer, err := pushBlob(ctx, t, MediaTypeHelmChart, tgz)
	if err != nil {
		return layer, err
	}
	return pushManifest(ctx, t, ocispec.Manifest{
		Config: cfg,
		Layers: []ocispec.Descriptor{layer},
		Annotations: map[string]string{
			ocispec.AnnotationTitle:   chartName,
			ocispec.AnnotationVersion: version,
		},
	})
}

// BuildOptions 描述一个扩展版本。
type BuildOptions struct {
	Name    string
	Version string
	// AgentChartName 让 agent chart 的名字与仓库路径不同，用来观察 Helm 是否核对 chart 名。
	AgentChartName string
	// Images 写进元数据的镜像清单（只是内容，原型不核对）。
	Images []string
}

// BuildExtension 把一个扩展版本推进 t：五个子项、顶层 index，并给 index 打上版本标签。
func BuildExtension(ctx context.Context, t Pusher, o BuildOptions) (ocispec.Descriptor, error) {
	if o.AgentChartName == "" {
		o.AgentChartName = o.Name + "-agent"
	}
	meta := fmt.Sprintf(`apiVersion: extension.matrspace.com/v1alpha1
kind: ExtensionManifest
name: %s
version: %s
displayName: {en: Widgets, zh: 小部件}
description: {en: spike package for validation 10, zh: 验证 10 的样例包}
license: Apache-2.0
host:
  pluginAPI: ">=0.1.0 <0.2.0"
  agentContract: ">=1 <2"
components:
  hub: {namespace: matr-ext-%s}
  cluster: {namespace: matr-ext-%s}
images:
`, o.Name, o.Version, o.Name, o.Name)
	for _, img := range o.Images {
		meta += fmt.Sprintf("- {ref: %q, side: hub}\n", img)
	}
	type part struct {
		name string
		mk   func() (ocispec.Descriptor, error)
	}
	parts := []part{
		{"metadata", func() (ocispec.Descriptor, error) {
			return singleLayerArtifact(ctx, t, ArtifactTypeMetadata, MediaTypeMetadataLayer, []byte(meta), nil)
		}},
		{"hub-chart", func() (ocispec.Descriptor, error) { return chart(ctx, t, o.Name, o.Version, "hub") }},
		{"agent-chart", func() (ocispec.Descriptor, error) { return chart(ctx, t, o.AgentChartName, o.Version, "agent") }},
		{"ui", func() (ocispec.Descriptor, error) {
			tgz, err := tarGz(map[string]string{
				"plugin.json":     fmt.Sprintf(`{"name":%q,"version":%q,"remoteEntry":"remoteEntry.js"}`, o.Name, o.Version),
				"remoteEntry.js":  "export default {};\n",
				"assets/app.css":  ".w{color:red}\n",
				"locales/zh.json": `{"title":"小部件"}`,
			})
			if err != nil {
				return ocispec.Descriptor{}, err
			}
			return singleLayerArtifact(ctx, t, ArtifactTypeUI, MediaTypeUILayer, tgz, nil)
		}},
		{"resources", func() (ocispec.Descriptor, error) {
			tgz, err := tarGz(map[string]string{
				"crds/widgets.yaml":     "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: widgets.widgets.example.com\n",
				"toolsets/widgets.yaml": "apiVersion: extension.matrspace.com/v1alpha1\nkind: ToolSet\nmetadata:\n  name: widgets\n",
				"i18n/zh.json":          `{"widgets":"小部件"}`,
			})
			if err != nil {
				return ocispec.Descriptor{}, err
			}
			return singleLayerArtifact(ctx, t, ArtifactTypeResources, MediaTypeResourcesLayer, tgz, nil)
		}},
	}
	var manifests []ocispec.Descriptor
	for _, p := range parts {
		d, err := p.mk()
		if err != nil {
			return d, fmt.Errorf("%s: %w", p.name, err)
		}
		d.Annotations = map[string]string{AnnotationPart: p.name}
		manifests = append(manifests, d)
	}
	idx := ocispec.Index{
		Versioned:    specsVersioned(),
		MediaType:    ocispec.MediaTypeImageIndex,
		ArtifactType: ArtifactTypeExtension,
		Manifests:    manifests,
		Annotations: map[string]string{
			AnnotationName:    o.Name,
			AnnotationVersion: o.Version,
		},
	}
	data, err := json.Marshal(idx)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	desc, err := pushBlob(ctx, t, ocispec.MediaTypeImageIndex, data)
	if err != nil {
		return desc, err
	}
	desc.ArtifactType = ArtifactTypeExtension
	if err := t.Tag(ctx, desc, o.Version); err != nil {
		return desc, fmt.Errorf("tag %s: %w", o.Version, err)
	}
	return desc, nil
}

// CatalogEntry 与 CatalogIndex 是目录索引的内容（RFC 0003 §5.1）。
type CatalogEntry struct {
	Name       string            `json:"name"`
	Repository string            `json:"repository"`
	Versions   map[string]string `json:"versions"`
}

type Revocation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
	Reason  string `json:"reason"`
	Action  string `json:"action"`
}

type CatalogIndex struct {
	Generation  int64          `json:"generation"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Extensions  []CatalogEntry `json:"extensions"`
	Revoked     []Revocation   `json:"revoked"`
}

type RevocationList struct {
	Generation  int64        `json:"generation"`
	GeneratedAt time.Time    `json:"generatedAt"`
	Revoked     []Revocation `json:"revoked"`
}

// BuildCatalog 推送目录索引（标签 index）与撤销制品（标签 revocations）。
func BuildCatalog(ctx context.Context, t Pusher, idx CatalogIndex, rev RevocationList) (ocispec.Descriptor, ocispec.Descriptor, error) {
	b1, _ := json.Marshal(idx)
	d1, err := singleLayerArtifact(ctx, t, ArtifactTypeCatalog, MediaTypeCatalogLayer, b1, nil)
	if err != nil {
		return d1, ocispec.Descriptor{}, err
	}
	if err := t.Tag(ctx, d1, "index"); err != nil {
		return d1, ocispec.Descriptor{}, err
	}
	b2, _ := json.Marshal(rev)
	d2, err := singleLayerArtifact(ctx, t, ArtifactTypeRevocations, MediaTypeRevocationsLayer, b2, nil)
	if err != nil {
		return d1, d2, err
	}
	if err := t.Tag(ctx, d2, "revocations"); err != nil {
		return d1, d2, err
	}
	return d1, d2, nil
}
