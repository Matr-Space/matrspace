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
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
)

// 构建确定性制品的小工具（移植自验证 10 原型的 build.go）：同样的输入得到同样的 digest，发布工具据此做
// 可重复构建的核对（实现规格 supplychain §9.5 第 8 步）。

// CreatedTime 返回写进 org.opencontainers.image.created 的时间：设置了 SOURCE_DATE_EPOCH（Unix 秒）时
// 用它，否则用当前时间（UTC，截到秒）。
func CreatedTime() (time.Time, error) {
	v := os.Getenv("SOURCE_DATE_EPOCH")
	if v == "" {
		return time.Now().UTC().Truncate(time.Second), nil
	}
	sec, err := strconv.ParseInt(v, 10, 64)
	if err != nil || sec < 0 {
		return time.Time{}, fmt.Errorf("oci: invalid SOURCE_DATE_EPOCH %q", v)
	}
	return time.Unix(sec, 0).UTC(), nil
}

// existsChecker 是 content.Pusher 里同时能判断内容是否已在的那些（oras.Target、layout、远端仓库都是）。
type existsChecker interface {
	Exists(ctx context.Context, target ocispec.Descriptor) (bool, error)
}

// PushBlob 推送一段内容（已存在则跳过），返回它的描述符。
func PushBlob(ctx context.Context, t content.Pusher, mediaType string, data []byte) (ocispec.Descriptor, error) {
	desc := content.NewDescriptorFromBytes(mediaType, data)
	if ex, ok := t.(existsChecker); ok {
		if has, err := ex.Exists(ctx, desc); err == nil && has {
			return desc, nil
		}
	}
	if err := t.Push(ctx, desc, bytes.NewReader(data)); err != nil {
		return desc, fmt.Errorf("oci: push %s %s: %w", mediaType, desc.Digest, err)
	}
	return desc, nil
}

// PushEmptyConfig 推送 OCI 空描述符的内容 {}（OCI 1.1 制品的 config）。
func PushEmptyConfig(ctx context.Context, t content.Pusher) (ocispec.Descriptor, error) {
	return PushBlob(ctx, t, MediaTypeEmpty, []byte("{}"))
}

// PushManifest 推送一个 image manifest（补上 schemaVersion 与 mediaType），返回带 artifactType 的描述符：
// 没有 artifactType 时取 config 的媒体类型，与 Referrers API 的约定相同。
func PushManifest(ctx context.Context, t content.Pusher, m ocispec.Manifest) (ocispec.Descriptor, error) {
	m.Versioned = specs.Versioned{SchemaVersion: 2}
	m.MediaType = ocispec.MediaTypeImageManifest
	data, err := json.Marshal(m)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	desc, err := PushBlob(ctx, t, ocispec.MediaTypeImageManifest, data)
	if err != nil {
		return desc, err
	}
	desc.ArtifactType = m.ArtifactType
	if desc.ArtifactType == "" {
		desc.ArtifactType = m.Config.MediaType
	}
	return desc, nil
}

// PushIndex 推送一个 image index，返回带 artifactType 的描述符。
func PushIndex(ctx context.Context, t content.Pusher, idx ocispec.Index) (ocispec.Descriptor, error) {
	idx.Versioned = specs.Versioned{SchemaVersion: 2}
	idx.MediaType = ocispec.MediaTypeImageIndex
	data, err := json.Marshal(idx)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	desc, err := PushBlob(ctx, t, ocispec.MediaTypeImageIndex, data)
	if err != nil {
		return desc, err
	}
	desc.ArtifactType = idx.ArtifactType
	return desc, nil
}

// Layer 是制品的一层。
type Layer struct {
	MediaType   string
	Data        []byte
	Annotations map[string]string
}

// PushArtifact 推送一个“空 config 加若干层”的制品 manifest（OCI 1.1 推荐的制品写法）。subject 非空时
// 它是 subject 的 referrer。
func PushArtifact(ctx context.Context, t content.Pusher, artifactType string, layers []Layer, annotations map[string]string, subject *ocispec.Descriptor) (ocispec.Descriptor, error) {
	if artifactType == "" {
		return ocispec.Descriptor{}, errors.New("oci: artifact type is required")
	}
	cfg, err := PushEmptyConfig(ctx, t)
	if err != nil {
		return cfg, err
	}
	m := ocispec.Manifest{ArtifactType: artifactType, Config: cfg, Annotations: annotations}
	for _, l := range layers {
		d, err := PushBlob(ctx, t, l.MediaType, l.Data)
		if err != nil {
			return d, err
		}
		d.Annotations = l.Annotations
		m.Layers = append(m.Layers, d)
	}
	if len(m.Layers) == 0 {
		// OCI 1.1：没有层的制品要放一个空描述符作为唯一的层。
		m.Layers = []ocispec.Descriptor{cfg}
	}
	if subject != nil {
		s := ocispec.Descriptor{MediaType: subject.MediaType, Digest: subject.Digest, Size: subject.Size}
		m.Subject = &s
	}
	return PushManifest(ctx, t, m)
}

// File 是要打进 tar 的一个普通文件。
type File struct {
	// Name 是 tar 里的路径（相对路径，/ 分隔）。
	Name string
	// Mode 是权限位；0 取 0644。
	Mode int64
	Data []byte
}

// TarGz 把文件打成确定性的 tar.gz：按名字排序，时间戳都是 mtime，属主 0:0，gzip 头不带文件名与时间。
func TarGz(files []File, mtime time.Time) ([]byte, error) {
	fs := append([]File(nil), files...)
	sort.Slice(fs, func(i, j int) bool { return fs[i].Name < fs[j].Name })
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i, f := range fs {
		if f.Name == "" || strings.HasPrefix(f.Name, "/") || strings.Contains("/"+f.Name+"/", "/../") {
			return nil, fmt.Errorf("oci: invalid file name %q in tar", f.Name)
		}
		if i > 0 && fs[i-1].Name == f.Name {
			return nil, fmt.Errorf("oci: duplicate file %q in tar", f.Name)
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{Name: f.Name, Mode: mode, Size: int64(len(f.Data)), ModTime: mtime.UTC(), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.Data); err != nil {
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
