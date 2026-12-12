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

package stage_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/stage"
)

func buildRelease(t *testing.T) (*manifesttest.Release, oci.Endpoint) {
	t.Helper()
	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	return r, r.Endpoint(t, r.BasePackage())
}

func artifact(t *testing.T, r *manifesttest.Release, name string) manifest.Artifact {
	t.Helper()
	a, ok := r.Manifest.FindArtifact(name)
	if !ok {
		t.Fatalf("no artifact %s", name)
	}
	return *a
}

func TestExtractFilesHostBinaries(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	name := "host-binaries/" + manifesttest.Kubernetes
	dst := filepath.Join(t.TempDir(), "artifacts", "hb")
	files, err := stage.ExtractFiles(ctx, ep, artifact(t, r, name), dst)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
		data, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if want := r.Files[name+"/"+f.Path]; !bytes.Equal(data, want) {
			t.Fatalf("%s = %q, want %q", f.Path, data, want)
		}
		if f.Digest != digest.FromBytes(data) || f.Size != int64(len(data)) {
			t.Fatalf("%s record %+v", f.Path, f)
		}
		fi, err := os.Stat(filepath.Join(dst, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o755 || f.Mode != 0o755 {
			t.Fatalf("%s mode %v / %v", f.Path, fi.Mode().Perm(), f.Mode)
		}
	}
	// 文件层解成 <标题>；上游归档解到 <标题去掉 .tar.gz>/ 下。
	if got, want := strings.Join(paths, ","), "containerd/bin/containerd,containerd/bin/ctr,kubeadm"; got != want {
		t.Fatalf("files = %s, want %s", got, want)
	}
	// 不覆盖已有内容；空目录可以作为目标。
	if _, err := stage.ExtractFiles(ctx, ep, artifact(t, r, name), dst); !errors.Is(err, stage.ErrDestinationExists) {
		t.Fatalf("second extraction: %v", err)
	}
	empty := t.TempDir()
	if _, err := stage.ExtractFiles(ctx, ep, artifact(t, r, name), empty); err != nil {
		t.Fatalf("empty destination: %v", err)
	}
	// 临时目录不留在父目录里。
	entries, err := os.ReadDir(filepath.Dir(dst))
	if err != nil || len(entries) != 1 {
		t.Fatalf("parent directory = %v, %v", entries, err)
	}
}

func TestExtractFilesKinds(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	cases := []struct {
		name  string
		files []string
	}{
		{"tool/zot", []string{"zot"}},
		{"host-agent/v0.3.0-amd64", []string{"matr-hostagent"}},
		{"installer", []string{"install.sh", "manifests/crds/clusters.yaml"}},
		{"docs", []string{"docs/index.html"}},
		{"licenses", []string{"licenses/LICENSE"}},
		{"chart/matrspace", []string{"matrspace-0.3.0.tgz"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out")
			files, err := stage.ExtractFiles(ctx, ep, artifact(t, r, c.name), dst)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != len(c.files) {
				t.Fatalf("files = %+v", files)
			}
			for i, f := range files {
				if f.Path != c.files[i] {
					t.Fatalf("file %d = %s, want %s", i, f.Path, c.files[i])
				}
				data, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(f.Path)))
				if err != nil {
					t.Fatal(err)
				}
				if want, ok := r.Files[c.name+"/"+f.Path]; !ok || !bytes.Equal(data, want) {
					t.Fatalf("%s content differs", f.Path)
				}
			}
		})
	}
	for _, n := range []string{"image/pause", "host-images/" + manifesttest.Kubernetes} {
		if _, err := stage.ExtractFiles(ctx, ep, artifact(t, r, n), filepath.Join(t.TempDir(), "x")); !errors.Is(err, stage.ErrMalformed) {
			t.Fatalf("%s: %v", n, err)
		}
	}
}

func TestReadFile(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	a := artifact(t, r, "host-agent/v0.3.0-amd64")
	data, f, err := stage.ReadFile(ctx, ep, a, "matr-hostagent", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, r.Files[a.Name+"/matr-hostagent"]) || f.Digest != digest.FromBytes(data) || f.Mode != 0o755 {
		t.Fatalf("read %q %+v", data, f)
	}

	// 主机 agent 夹带一个离线软件源层：与解出时同一条层的规则。
	stray, err := oci.NewLayout(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	strayAgent := pushKind(t, stray, manifest.KindHostAgent, "host/agent", oci.ArtifactTypeHostAgent, []oci.Layer{
		manifesttest.FileLayer(t, "matr-hostagent", 0o755, []byte("agent")),
		archiveLayerOf(t, oci.MediaTypeOSRepoLayer, rawTar(t, []entry{{hdr: tar.Header{Name: "etc/x", Typeflag: tar.TypeReg}, data: []byte("x")}})),
	})

	cases := []struct {
		name     string
		ep       oci.Endpoint
		a        manifest.Artifact
		file     string
		maxBytes int64
		want     error // nil 表示只要求出错（参数错误没有专门的哨兵）
	}{
		{"smaller than the file", ep, a, "matr-hostagent", 4, stage.ErrSizeLimit},
		// 0 与负数不是“不设上限”：整个文件要读进内存，不能退回解到磁盘时的 16 GiB 默认上限。
		{"zero limit", ep, a, "matr-hostagent", 0, nil},
		{"negative limit", ep, a, "matr-hostagent", -1, nil},
		{"no such file layer", ep, a, "other", 1 << 20, stage.ErrMalformed},
		{"layer that does not belong to the kind", stray, strayAgent, "matr-hostagent", 1 << 20, stage.ErrMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, _, err := stage.ReadFile(ctx, c.ep, c.a, c.file, c.maxBytes)
			if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Fatalf("err = %v (read %d bytes), want %v", err, len(data), c.want)
			}
		})
	}
}

// pushKind 推一个种类为 kind 的文件类制品，层由测试给出，返回清单里会写的 Artifact。
func pushKind(t *testing.T, ep oci.Endpoint, kind, repository, artifactType string, layers []oci.Layer) manifest.Artifact {
	t.Helper()
	repo, err := ep.Repo(repository)
	if err != nil {
		t.Fatal(err)
	}
	desc, err := oci.PushArtifact(context.Background(), repo, artifactType, layers, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return manifest.Artifact{Name: kind + "/test", Kind: kind, Repository: repository,
		Digest: desc.Digest, MediaType: desc.MediaType, Size: desc.Size, ArtifactType: artifactType}
}

// pushFiles 推一个 host-binaries 形状的制品，层由测试给出，返回清单里会写的 Artifact。
func pushFiles(t *testing.T, ep oci.Endpoint, layers []oci.Layer) manifest.Artifact {
	t.Helper()
	return pushKind(t, ep, manifest.KindHostBinaries, "host/binaries", oci.ArtifactTypeHostBinaries, layers)
}

type entry struct {
	hdr  tar.Header
	data []byte
}

func rawTar(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := e.hdr
		if h.Typeflag == tar.TypeReg && h.Size == 0 {
			h.Size = int64(len(e.data))
		}
		if h.Mode == 0 && h.Typeflag != tar.TypeXGlobalHeader {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatalf("write header %q: %v", h.Name, err)
		}
		if len(e.data) > 0 {
			if _, err := tw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// archiveLayerOf 把原始 tar 包成一个媒体类型为 mediaType 的内容归档层（注解写真实大小）。
func archiveLayerOf(t *testing.T, mediaType string, tarBytes []byte) oci.Layer {
	t.Helper()
	return oci.Layer{MediaType: mediaType, Data: gz(t, tarBytes), Annotations: map[string]string{
		oci.AnnotationUncompressedSize: strconv.Itoa(len(tarBytes))}}
}

// 层的媒体类型要与制品的种类配套（CheckLayers）：否则主机二进制可以夹带按条目路径解到目录根上的层，
// 安装程序可以带一个单个文件层。
func TestExtractLayerKinds(t *testing.T) {
	ctx := context.Background()
	tarBytes := rawTar(t, []entry{{hdr: tar.Header{Name: "etc/cron.d/job", Typeflag: tar.TypeReg}, data: []byte("* * * * * root x\n")}})
	file := func(t *testing.T) oci.Layer { return manifesttest.FileLayer(t, "kubeadm", 0o755, []byte("x")) }
	content := func(mediaType string) func(t *testing.T) oci.Layer {
		return func(t *testing.T) oci.Layer { return archiveLayerOf(t, mediaType, tarBytes) }
	}
	chart := func(t *testing.T) oci.Layer {
		return oci.Layer{MediaType: oci.MediaTypeHelmChart, Data: gz(t, tarBytes)}
	}
	cases := []struct {
		name, kind, repo, artifactType string
		layers                         []func(t *testing.T) oci.Layer
		ok                             bool
	}{
		{"host binaries with an osrepo layer", manifest.KindHostBinaries, "host/binaries", oci.ArtifactTypeHostBinaries,
			[]func(t *testing.T) oci.Layer{file, content(oci.MediaTypeOSRepoLayer)}, false},
		{"host binaries with an installer layer", manifest.KindHostBinaries, "host/binaries", oci.ArtifactTypeHostBinaries,
			[]func(t *testing.T) oci.Layer{content(oci.MediaTypeInstallerLayer)}, false},
		{"host binaries with a docs layer", manifest.KindHostBinaries, "host/binaries", oci.ArtifactTypeHostBinaries,
			[]func(t *testing.T) oci.Layer{file, content(oci.MediaTypeDocsLayer)}, false},
		{"tool with a chart layer", manifest.KindTool, "tools/zot", oci.ArtifactTypeTool,
			[]func(t *testing.T) oci.Layer{chart}, false},
		{"installer with a file layer", manifest.KindInstaller, "installer", oci.ArtifactTypeInstaller,
			[]func(t *testing.T) oci.Layer{content(oci.MediaTypeInstallerLayer), file}, false},
		{"licenses with an installer layer", manifest.KindLicenses, "licenses", oci.ArtifactTypeLicenses,
			[]func(t *testing.T) oci.Layer{content(oci.MediaTypeInstallerLayer)}, false},
		{"docs with a licenses layer", manifest.KindDocs, "docs", oci.ArtifactTypeDocs,
			[]func(t *testing.T) oci.Layer{content(oci.MediaTypeLicensesLayer)}, false},
		// 许可证可以有两层（licenses/ 与 sources/，实现规格 supplychain §4.1）。
		{"licenses with two licenses layers", manifest.KindLicenses, "licenses", oci.ArtifactTypeLicenses,
			[]func(t *testing.T) oci.Layer{content(oci.MediaTypeLicensesLayer), func(t *testing.T) oci.Layer {
				return archiveLayerOf(t, oci.MediaTypeLicensesLayer, rawTar(t, []entry{{hdr: tar.Header{Name: "sources/runc.tar.gz", Typeflag: tar.TypeReg}, data: []byte("src")}}))
			}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ep, err := oci.NewLayout(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			var layers []oci.Layer
			for _, l := range c.layers {
				layers = append(layers, l(t))
			}
			a := pushKind(t, ep, c.kind, c.repo, c.artifactType, layers)
			dst := filepath.Join(t.TempDir(), "out")
			_, err = stage.ExtractFiles(ctx, ep, a, dst)
			if c.ok {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, stage.ErrMalformed) {
				t.Fatalf("err = %v, want %v", err, stage.ErrMalformed)
			}
			if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("destination exists after a failure: %v", err)
			}
		})
	}
	for _, kind := range []string{manifest.KindImage, manifest.KindHostImages, manifest.KindExtension, "release-manifest"} {
		if stage.HoldsFiles(kind) {
			t.Errorf("HoldsFiles(%s)", kind)
		}
		if err := stage.CheckLayers(manifest.Artifact{Name: kind, Kind: kind}, nil); !errors.Is(err, stage.ErrMalformed) {
			t.Errorf("CheckLayers(%s) = %v", kind, err)
		}
	}
}

// archiveLayer 把原始 tar 包成一个上游归档层；size < 0 时注解写真实大小。
func archiveLayer(t *testing.T, tarBytes []byte, size int64) oci.Layer {
	t.Helper()
	if size < 0 {
		size = int64(len(tarBytes))
	}
	return oci.Layer{MediaType: oci.MediaTypeHostArchive, Data: gz(t, tarBytes), Annotations: map[string]string{
		ocispec.AnnotationTitle: "bundle.tar.gz", oci.AnnotationUncompressedSize: strconv.FormatInt(size, 10)}}
}

func TestExtractArchiveSanitization(t *testing.T) {
	ctx := context.Background()
	reg := func(name string) entry {
		return entry{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg}, data: []byte("x")}
	}
	cases := []struct {
		name    string
		entries []entry
		want    error
	}{
		{"absolute path", []entry{reg("/etc/passwd")}, stage.ErrUnsafeEntry},
		{"dot-dot", []entry{reg("../escape")}, stage.ErrUnsafeEntry},
		{"dot-dot inside", []entry{reg("a/../../escape")}, stage.ErrUnsafeEntry},
		{"symlink", []entry{{hdr: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc"}}}, stage.ErrUnsafeEntry},
		{"symlink inside the tree", []entry{{hdr: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "bin"}}}, stage.ErrUnsafeEntry},
		{"hard link", []entry{reg("a"), {hdr: tar.Header{Name: "b", Typeflag: tar.TypeLink, Linkname: "a"}}}, stage.ErrUnsafeEntry},
		{"char device", []entry{{hdr: tar.Header{Name: "null", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}}}, stage.ErrUnsafeEntry},
		{"fifo", []entry{{hdr: tar.Header{Name: "pipe", Typeflag: tar.TypeFifo}}}, stage.ErrUnsafeEntry},
		{"duplicate file", []entry{reg("a"), reg("a")}, stage.ErrUnsafeEntry},
		{"file over directory", []entry{{hdr: tar.Header{Name: "d/", Typeflag: tar.TypeDir, Mode: 0o755}}, reg("d")}, stage.ErrUnsafeEntry},
		{"directory over file", []entry{reg("d"), reg("d/x")}, stage.ErrUnsafeEntry},
		{"backslash", []entry{reg(`..\escape`)}, stage.ErrUnsafeEntry},
		// 控制字符：路径会被写进源配置、清单与日志。
		{"newline", []entry{reg("a\nb")}, stage.ErrUnsafeEntry},
		{"terminal escape", []entry{reg("a\x1b[31mb")}, stage.ErrUnsafeEntry},
		{"DEL", []entry{reg("a\x7f")}, stage.ErrUnsafeEntry},
		{"C1 control", []entry{reg("a\u0085b")}, stage.ErrUnsafeEntry},
		{"control character in a directory", []entry{{hdr: tar.Header{Name: "d\t/", Typeflag: tar.TypeDir, Mode: 0o755}}}, stage.ErrUnsafeEntry},
	}
	type rawCase struct {
		name string
		tar  []byte
		want error
	}
	raws := []rawCase{
		// GNU 的 PAX 稀疏文件：很少的数据可以声明很大的文件。archive/tar 的 Writer 不写 GNU.sparse.*，
		// 所以手工拼 PAX 扩展头。
		{"sparse file", sparseTar(t), stage.ErrUnsafeEntry},
	}
	for _, c := range cases {
		raws = append(raws, rawCase{c.name, rawTar(t, c.entries), c.want})
	}
	for _, c := range raws {
		t.Run(c.name, func(t *testing.T) {
			ep, err := oci.NewLayout(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			a := pushFiles(t, ep, []oci.Layer{archiveLayer(t, c.tar, -1)})
			parent := t.TempDir()
			dst := filepath.Join(parent, "out")
			_, err = stage.ExtractFiles(ctx, ep, a, dst)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			// 失败时目标与临时目录都不留下，也没有写到父目录。
			if entries, _ := os.ReadDir(parent); len(entries) != 0 {
				t.Fatalf("left behind: %v", entries)
			}
		})
	}
}

func TestExtractArchiveSizes(t *testing.T) {
	ctx := context.Background()
	big := bytes.Repeat([]byte("A"), 1<<20)
	tarBytes := rawTar(t, []entry{{hdr: tar.Header{Name: "big", Typeflag: tar.TypeReg}, data: big}})
	cases := []struct {
		name  string
		layer func(t *testing.T) oci.Layer
		opts  stage.Options
		want  error
	}{
		{"decompresses to more than annotated (bomb)", func(t *testing.T) oci.Layer { return archiveLayer(t, tarBytes, 1024) }, stage.Options{}, stage.ErrSizeLimit},
		{"decompresses to less than annotated (truncated)", func(t *testing.T) oci.Layer { return archiveLayer(t, tarBytes, int64(len(tarBytes))+512) }, stage.Options{}, stage.ErrSizeLimit},
		{"over the caller's limit", func(t *testing.T) oci.Layer { return archiveLayer(t, tarBytes, -1) }, stage.Options{MaxTotalBytes: 1 << 19}, stage.ErrSizeLimit},
		{"too many entries", func(t *testing.T) oci.Layer {
			var es []entry
			for i := range 10 {
				es = append(es, entry{hdr: tar.Header{Name: "f" + strconv.Itoa(i), Typeflag: tar.TypeReg}, data: []byte("x")})
			}
			return archiveLayer(t, rawTar(t, es), -1)
		}, stage.Options{MaxEntries: 5}, stage.ErrSizeLimit},
		{"no size annotation", func(t *testing.T) oci.Layer {
			l := archiveLayer(t, tarBytes, -1)
			delete(l.Annotations, oci.AnnotationUncompressedSize)
			return l
		}, stage.Options{}, stage.ErrMalformed},
		{"unknown layer type", func(t *testing.T) oci.Layer {
			l := archiveLayer(t, tarBytes, -1)
			l.MediaType = "application/vnd.example.unknown"
			return l
		}, stage.Options{}, stage.ErrMalformed},
		{"archive title without extension", func(t *testing.T) oci.Layer {
			l := archiveLayer(t, tarBytes, -1)
			l.Annotations[ocispec.AnnotationTitle] = "../bundle"
			return l
		}, stage.Options{}, stage.ErrMalformed},
		{"file layer title with a slash", func(t *testing.T) oci.Layer {
			return manifesttest.FileLayer(t, "bin/kubeadm", 0o755, []byte("x"))
		}, stage.Options{}, stage.ErrMalformed},
		{"file SHA-256 annotation differs", func(t *testing.T) oci.Layer {
			l := manifesttest.FileLayer(t, "kubeadm", 0o755, []byte("x"))
			l.Annotations[stage.AnnotationFileSHA256] = strings.Repeat("0", 64)
			return l
		}, stage.Options{}, stage.ErrContentMismatch},
		{"file layer bigger than annotated", func(t *testing.T) oci.Layer {
			l := manifesttest.FileLayer(t, "kubeadm", 0o755, big)
			l.Annotations[oci.AnnotationUncompressedSize] = "10"
			delete(l.Annotations, stage.AnnotationFileSHA256)
			return l
		}, stage.Options{}, stage.ErrSizeLimit},
		{"bad file mode", func(t *testing.T) oci.Layer {
			l := manifesttest.FileLayer(t, "kubeadm", 0o755, []byte("x"))
			l.Annotations[oci.AnnotationFileMode] = "4755x"
			return l
		}, stage.Options{}, stage.ErrMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ep, err := oci.NewLayout(t.TempDir(), true)
			if err != nil {
				t.Fatal(err)
			}
			a := pushFiles(t, ep, []oci.Layer{c.layer(t)})
			dst := filepath.Join(t.TempDir(), "out")
			if _, err := stage.Extract(ctx, ep, a, dst, c.opts); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("destination exists after a failure: %v", err)
			}
		})
	}
}

func TestExtractModes(t *testing.T) {
	ctx := context.Background()
	ep, err := oci.NewLayout(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	tarBytes := rawTar(t, []entry{
		{hdr: tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o777}},
		{hdr: tar.Header{Name: "./bin/", Typeflag: tar.TypeDir, Mode: 0o700}},
		{hdr: tar.Header{Name: "./bin/setuid", Typeflag: tar.TypeReg, Mode: 0o4777}, data: []byte("s")},
		{hdr: tar.Header{Name: "./etc/conf", Typeflag: tar.TypeReg, Mode: 0o666}, data: []byte("c")},
		{hdr: tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "git"}}},
	})
	a := pushFiles(t, ep, []oci.Layer{archiveLayer(t, tarBytes, -1)})
	dst := filepath.Join(t.TempDir(), "out")
	files, err := stage.ExtractFiles(ctx, ep, a, dst)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]fs.FileMode{"bundle/bin/setuid": 0o755, "bundle/etc/conf": 0o644}
	if len(files) != len(want) {
		t.Fatalf("files = %+v", files)
	}
	for _, f := range files {
		fi, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Fatal(err)
		}
		// setuid、组与其他用户可写的位都去掉。
		if fi.Mode() != want[f.Path] || f.Mode != want[f.Path] {
			t.Fatalf("%s mode %v, want %v", f.Path, fi.Mode(), want[f.Path])
		}
	}
	if fi, err := os.Stat(filepath.Join(dst, "bundle", "bin")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("directory mode %v, %v", fi.Mode(), err)
	}
}

func TestExtractTamperedLayer(t *testing.T) {
	ctx := context.Background()
	r, ep := buildRelease(t)
	a := artifact(t, r, "host-binaries/"+manifesttest.Kubernetes)
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		t.Fatal(err)
	}
	var om ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, repo, a.Descriptor(), &om); err != nil {
		t.Fatal(err)
	}
	for i, l := range om.Layers {
		blob := filepath.Join(ep.Layout, "blobs", "sha256", l.Digest.Encoded())
		orig, err := os.ReadFile(blob)
		if err != nil {
			t.Fatal(err)
		}
		for _, mutate := range []func([]byte) []byte{
			func(b []byte) []byte { c := bytes.Clone(b); c[len(c)-10] ^= 0xff; return c }, // gzip 尾部
			func(b []byte) []byte { c := bytes.Clone(b); c[len(c)/2] ^= 0x01; return c },  // 中间
			func(b []byte) []byte { return b[:len(b)-1] },                                 // 截断
		} {
			writeBlob(t, blob, mutate(orig))
			dst := filepath.Join(t.TempDir(), "out")
			if _, err := stage.ExtractFiles(ctx, ep, a, dst); !errors.Is(err, stage.ErrContentMismatch) {
				t.Fatalf("layer %d: err = %v", i, err)
			}
			if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("destination exists after a failure: %v", err)
			}
		}
		writeBlob(t, blob, orig)
	}
}

func writeBlob(t *testing.T, path string, b []byte) {
	t.Helper()
	// oras-go 把 blob 写成只读。
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// sparseTar 拼一个带 PAX 扩展头 GNU.sparse.* 的归档：先按普通文件写出扩展头的内容，再把那一块头的类型改成
// 'x' 并重算校验和。
func sparseTar(t *testing.T) []byte {
	t.Helper()
	rec := "GNU.sparse.major=1"
	rec = strconv.Itoa(len(rec)+4) + " " + rec + "\n" // 长度含自身的两位数字与空格、换行
	b := rawTar(t, []entry{
		{hdr: tar.Header{Name: "PaxHeaders/sparse", Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}, data: []byte(rec)},
		{hdr: tar.Header{Name: "sparse", Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}, data: []byte("x")},
	})
	hdr := b[:512]
	hdr[156] = tar.TypeXHeader
	copy(hdr[148:156], "        ")
	sum := 0
	for _, c := range hdr {
		sum += int(c)
	}
	copy(hdr[148:156], fmt.Sprintf("%06o\x00 ", sum))
	// 读回确认扩展头生效。
	tr := tar.NewReader(bytes.NewReader(b))
	h, err := tr.Next()
	if err != nil || h.PAXRecords["GNU.sparse.major"] != "1" {
		t.Fatalf("crafted sparse header: %+v, %v", h, err)
	}
	return b
}
