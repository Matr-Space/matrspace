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

package oci_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
)

func TestTarGzIsDeterministic(t *testing.T) {
	mtime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a, err := oci.TarGz([]oci.File{{Name: "b/x", Data: []byte("x"), Mode: 0o755}, {Name: "a", Data: []byte("a")}}, mtime)
	if err != nil {
		t.Fatal(err)
	}
	b, err := oci.TarGz([]oci.File{{Name: "a", Data: []byte("a")}, {Name: "b/x", Data: []byte("x"), Mode: 0o755}}, mtime)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("same files in a different order gave different archives")
	}
	zr, err := gzip.NewReader(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Name != "" || !zr.ModTime.IsZero() {
		t.Fatalf("gzip header carries name %q / mtime %v", zr.Name, zr.ModTime)
	}
	tr := tar.NewReader(zr)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !h.ModTime.Equal(mtime) || h.Uid != 0 || h.Gid != 0 || h.Typeflag != tar.TypeReg {
			t.Fatalf("%s: header %+v", h.Name, h)
		}
		names = append(names, h.Name)
		if h.Name == "b/x" && h.Mode != 0o755 {
			t.Fatalf("mode of b/x = %o", h.Mode)
		}
		if h.Name == "a" && h.Mode != 0o644 {
			t.Fatalf("default mode of a = %o", h.Mode)
		}
	}
	if strings.Join(names, ",") != "a,b/x" {
		t.Fatalf("entries = %v", names)
	}

	for _, bad := range [][]oci.File{
		{{Name: "/abs"}},
		{{Name: "../up"}},
		{{Name: "a/../../up"}},
		{{Name: ""}},
		{{Name: "dup"}, {Name: "dup"}},
	} {
		if _, err := oci.TarGz(bad, mtime); err == nil {
			t.Errorf("TarGz(%v) accepted", bad)
		}
	}
}

func TestCreatedTime(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1767225600")
	got, err := oci.CreatedTime()
	if err != nil || !got.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("CreatedTime = %v %v", got, err)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "yesterday")
	if _, err := oci.CreatedTime(); err == nil {
		t.Fatal("invalid SOURCE_DATE_EPOCH accepted")
	}
	t.Setenv("SOURCE_DATE_EPOCH", "")
	if got, err := oci.CreatedTime(); err != nil || time.Since(got) > time.Minute {
		t.Fatalf("CreatedTime without SOURCE_DATE_EPOCH = %v %v", got, err)
	}
}

// 同样的输入在 layout 与仓库里得到同样的 digest（验证 10 §4 第 1 条，可重复构建的前提）。
func TestBuildIsDeterministicAcrossTargets(t *testing.T) {
	ctx := context.Background()
	lay, err := ocitest.NewLayout(t).Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := ocitest.NewRegistry(t, true).Endpoint(t, "x").Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	a, err := ocitest.BuildExtension(ctx, lay, ocitest.ExtensionOptions{Name: "widgets", Version: "0.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := ocitest.BuildExtension(ctx, reg, ocitest.ExtensionOptions{Name: "widgets", Version: "0.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Digest != b.Digest || a.ArtifactType != oci.ArtifactTypeExtension {
		t.Fatalf("layout %s / registry %s (%s)", a.Digest, b.Digest, a.ArtifactType)
	}
}

func TestPushArtifactShape(t *testing.T) {
	ctx := context.Background()
	r, err := ocitest.NewLayout(t).Repo("x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oci.PushArtifact(ctx, r, "", nil, nil, nil); err == nil {
		t.Fatal("artifact without a type accepted")
	}
	subject, err := oci.PushArtifact(ctx, r, oci.ArtifactTypeDocs, []oci.Layer{{MediaType: oci.MediaTypeDocsLayer, Data: []byte("docs")}}, map[string]string{"k": "v"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := oci.PushArtifact(ctx, r, "application/vnd.example.empty", nil, nil, &subject)
	if err != nil {
		t.Fatal(err)
	}
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, r, ref, &m); err != nil {
		t.Fatal(err)
	}
	// 没有层的制品放一个空描述符（OCI 1.1），subject 只带媒体类型、digest 与大小。
	if len(m.Layers) != 1 || m.Layers[0].MediaType != oci.MediaTypeEmpty || m.Config.MediaType != oci.MediaTypeEmpty {
		t.Fatalf("manifest = %+v", m)
	}
	if m.Subject == nil || m.Subject.Digest != subject.Digest || m.Subject.ArtifactType != "" || m.SchemaVersion != 2 || m.MediaType != ocispec.MediaTypeImageManifest {
		t.Fatalf("subject/schema = %+v", m)
	}
}
