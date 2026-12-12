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

package hostops

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/memory"

	"matrspace.com/matrspace/internal/supplychain/oci"
)

const (
	testCtr    = "/opt/test/ctr"
	testCrictl = "/opt/test/crictl"
	testSock   = "/run/test/containerd.sock"
)

// fakeContainerd 模拟 ctr 与 crictl 在这几个子命令上的行为，依据 containerd v2.3.8 的源码：import 按
// io.containerd.image.name 起名，--label 整组替换标签；images ls 的过滤器之间是“或”、过滤器里的条件是“与”；
// CRI 按镜像配置归并同一个镜像的全部名字，repoDigests 是其中带 digest 的名字，任一名字钉住即 pinned。
type fakeContainerd struct {
	t *testing.T

	mu     sync.Mutex
	calls  [][]string
	images map[string]fakeImage
	// blobs 是 import 收到过的内容（按 digest）。
	blobs map[digest.Digest][]byte
	// lastImport 是最近一次 import 读到的 tar 条目名（按顺序）与 index.json。
	lastImport []string
	lastIndex  ocispec.Index

	// importHook 非空时代替正常的 import 行为。
	importHook func(stdin io.Reader) ([]byte, error)
	// lsHook 非空时代替正常的 images ls 行为。
	lsHook func(args []string) ([]byte, error)
	// criLag 是每个名字在 CRI 里“看得见”之前要失败的 inspecti 次数（模拟事件异步更新缓存）。
	criLag    int
	criSeen   map[string]int
	criPinOff bool
}

type fakeImage struct {
	target ocispec.Descriptor
	labels map[string]string
}

func newFakeContainerd(t *testing.T) *fakeContainerd {
	return &fakeContainerd{t: t, images: map[string]fakeImage{}, blobs: map[digest.Digest][]byte{}, criSeen: map[string]int{}}
}

func (f *fakeContainerd) options() ImportOptions {
	return ImportOptions{
		Ctr:           testCtr,
		Crictl:        testCrictl,
		Address:       testSock,
		Platform:      "linux/amd64",
		Pin:           true,
		VerifyTimeout: 2 * time.Second,
		Exec:          f.exec,
		pollInterval:  time.Millisecond,
	}
}

func (f *fakeContainerd) exec(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string{name}, args...))
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch name {
	case testCtr:
		if len(args) < 6 || args[0] != "--address" || args[1] != testSock || args[2] != "--namespace" || args[4] != "images" {
			return nil, fmt.Errorf("unexpected ctr argv %q", args)
		}
		switch args[5] {
		case "import":
			if f.importHook != nil {
				return f.importHook(stdin)
			}
			return f.doImport(stdin, args[6:])
		case "ls":
			if f.lsHook != nil {
				return f.lsHook(args[6:])
			}
			return f.doList(args[6:])
		}
	case testCrictl:
		return f.doInspect(args)
	}
	return nil, fmt.Errorf("unexpected command %s %q", name, args)
}

// doImport 读完整个 tar（与 ctr 一样，读到 tar 结尾才建镜像），核对 layout，然后按 index.json 起名。
func (f *fakeContainerd) doImport(stdin io.Reader, args []string) ([]byte, error) {
	var labels map[string]string
	for i := 0; i < len(args); i++ {
		if args[i] == "--label" {
			k, v, _ := strings.Cut(args[i+1], "=")
			labels = map[string]string{k: v}
			i++
		}
	}
	if args[len(args)-1] != "-" {
		return nil, fmt.Errorf("import does not read stdin: %q", args)
	}
	tr := tar.NewReader(stdin)
	var names []string
	blobs := map[digest.Digest][]byte{}
	var layout, index []byte
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return []byte("ctr: unexpected EOF"), fmt.Errorf("exit status 1: %w", err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return []byte("ctr: unexpected EOF"), fmt.Errorf("exit status 1: %w", err)
		}
		names = append(names, hdr.Name)
		switch {
		case hdr.Name == ocispec.ImageLayoutFile:
			layout = data
		case hdr.Name == ocispec.ImageIndexFile:
			index = data
		case strings.HasPrefix(hdr.Name, "blobs/sha256/"):
			d := digest.NewDigestFromEncoded(digest.SHA256, strings.TrimPrefix(hdr.Name, "blobs/sha256/"))
			if d.Validate() != nil || digest.FromBytes(data) != d {
				return nil, fmt.Errorf("blob %s content does not match its name", hdr.Name)
			}
			blobs[d] = data
		default:
			return nil, fmt.Errorf("unexpected tar entry %s", hdr.Name)
		}
		if hdr.ModTime.Unix() != 0 || hdr.Mode != 0o644 || hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("tar entry %s is not a fixed regular file header", hdr.Name)
		}
	}
	if string(layout) != `{"imageLayoutVersion":"1.0.0"}` {
		return nil, fmt.Errorf("bad oci-layout %q", layout)
	}
	var idx ocispec.Index
	if err := json.Unmarshal(index, &idx); err != nil {
		return nil, fmt.Errorf("bad index.json: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastImport = names
	f.lastIndex = idx
	maps.Copy(f.blobs, blobs)
	for _, m := range idx.Manifests {
		name := m.Annotations[oci.AnnotationContainerdName]
		if name == "" {
			return nil, fmt.Errorf("index entry %s has no image name", m.Digest)
		}
		if _, ok := blobs[m.Digest]; !ok {
			return nil, fmt.Errorf("index entry %s: manifest not in the archive", m.Digest)
		}
		img := fakeImage{target: ocispec.Descriptor{MediaType: m.MediaType, Digest: m.Digest, Size: m.Size}}
		if prev, ok := f.images[name]; ok && labels == nil {
			img.labels = prev.labels // 没有 --label 时 Update 只改 target
		} else {
			img.labels = maps.Clone(labels)
		}
		f.images[name] = img
	}
	return []byte("unpacking ... done\n"), nil
}

// doList 实现 ctr images ls --quiet 加过滤器的子集：name、target.digest、labels."<键>" 的 ==。
func (f *fakeContainerd) doList(args []string) ([]byte, error) {
	if len(args) == 0 || args[0] != "--quiet" {
		return nil, fmt.Errorf("ls without --quiet: %q", args)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, name := range slices.Sorted(maps.Keys(f.images)) {
		img := f.images[name]
		for _, filter := range args[1:] {
			if matchFilter(f.t, filter, name, img) {
				out = append(out, name)
				break
			}
		}
	}
	return []byte(strings.Join(out, "\n") + "\n"), nil
}

func matchFilter(t *testing.T, filter, name string, img fakeImage) bool {
	for cond := range strings.SplitSeq(filter, `",`) {
		field, value, ok := strings.Cut(cond, `=="`)
		if !ok {
			t.Fatalf("filter %q: condition %q is not field==\"value\"", filter, cond)
		}
		value = strings.TrimSuffix(value, `"`)
		var got string
		switch {
		case field == "name":
			got = name
		case field == "target.digest":
			got = img.target.Digest.String()
		case strings.HasPrefix(field, `labels."`):
			got = img.labels[strings.TrimSuffix(strings.TrimPrefix(field, `labels."`), `"`)]
		default:
			t.Fatalf("filter %q: unknown field %q", filter, field)
		}
		if got != value {
			return false
		}
	}
	return true
}

// doInspect 实现 crictl inspecti --quiet --output json <名字>。
func (f *fakeContainerd) doInspect(args []string) ([]byte, error) {
	want := []string{"--runtime-endpoint", "unix://" + testSock, "--image-endpoint", "unix://" + testSock,
		"--timeout", "10s", "inspecti", "--quiet", "--output", "json"}
	if len(args) != len(want)+1 || !slices.Equal(args[:len(want)], want) {
		return nil, fmt.Errorf("unexpected crictl argv %q", args)
	}
	ref := args[len(want)]
	f.mu.Lock()
	defer f.mu.Unlock()
	f.criSeen[ref]++
	img, ok := f.images[ref]
	if !ok || f.criSeen[ref] <= f.criLag {
		return nil, fmt.Errorf("exit status 1: no such image %q present", ref)
	}
	var tags, digests []string
	pinned := false
	for name, other := range f.images {
		if other.target.Digest != img.target.Digest {
			continue
		}
		if strings.Contains(name, "@") {
			digests = append(digests, name)
		} else {
			tags = append(tags, name)
		}
		if other.labels["io.cri-containerd.pinned"] == "pinned" {
			pinned = true
		}
	}
	slices.Sort(tags)
	slices.Sort(digests)
	return json.Marshal(map[string]any{"status": map[string]any{
		"id": "sha256:" + strings.Repeat("c", 64), "repoTags": tags, "repoDigests": digests,
		"pinned": pinned && !f.criPinOff, "size": "123",
	}})
}

func (f *fakeContainerd) callsOf(name string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if c[0] == name {
			out = append(out, c)
		}
	}
	return out
}

// testImage 是测试 layout 里的一个镜像。
type testImage struct {
	ref    ImageRef
	config ocispec.Descriptor
	layers []ocispec.Descriptor
}

// pushTestImage 在 store 里推一个 linux/amd64 镜像：配置加给定的层。
func pushTestImage(t *testing.T, store content.Pusher, canonical string, layers ...[]byte) testImage {
	t.Helper()
	ctx := context.Background()
	cfg, err := oci.PushBlob(ctx, store, ocispec.MediaTypeImageConfig,
		fmt.Appendf(nil, `{"architecture":"amd64","os":"linux","rootfs":{"type":"layers"},"config":{"Labels":{"name":%q}}}`, canonical))
	if err != nil {
		t.Fatal(err)
	}
	img := testImage{config: cfg}
	for _, l := range layers {
		d, err := oci.PushBlob(ctx, store, ocispec.MediaTypeImageLayerGzip, l)
		if err != nil {
			t.Fatal(err)
		}
		img.layers = append(img.layers, d)
	}
	m, err := oci.PushManifest(ctx, store, ocispec.Manifest{Config: cfg, Layers: img.layers})
	if err != nil {
		t.Fatal(err)
	}
	img.ref = ImageRef{Canonical: canonical, Desc: m}
	return img
}

// newTestSource 是两个共用基础层的镜像，外加不应被导入的内容：一个签名 referrer 与一段无关的 blob。
func newTestSource(t *testing.T) (*memory.Store, testImage, testImage) {
	t.Helper()
	store := memory.New()
	base := []byte("base layer shared by both images")
	pause := pushTestImage(t, store, "registry.k8s.io/pause:3.10.2", base)
	agent := pushTestImage(t, store, "registry.matrspace.invalid/matrspace/matr-agent:v0.3.0", base, []byte("agent layer"))
	subject := agent.ref.Desc
	if _, err := oci.PushArtifact(context.Background(), store, oci.ArtifactTypeSigstoreBundle,
		[]oci.Layer{{MediaType: "application/vnd.dev.sigstore.bundle.v0.3+json", Data: []byte(`{"bundle":true}`)}}, nil, &subject); err != nil {
		t.Fatal(err)
	}
	if _, err := oci.PushBlob(context.Background(), store, "application/octet-stream", []byte("unrelated blob")); err != nil {
		t.Fatal(err)
	}
	return store, pause, agent
}

func digestName(img testImage) string {
	i := strings.LastIndex(img.ref.Canonical, ":")
	return img.ref.Canonical[:i] + "@" + img.ref.Desc.Digest.String()
}

// TestImportImagesPinned：只传可达的 blob、共用层只传一次；每个镜像两个名字都钉住；ctr 与 crictl 的参数；
// 两层核对都做了（supplychain §14.1，决定 L-26）。
func TestImportImagesPinned(t *testing.T) {
	store, pause, agent := newTestSource(t)
	f := newFakeContainerd(t)

	if err := ImportImages(context.Background(), store, []ImageRef{pause.ref, agent.ref}, f.options()); err != nil {
		t.Fatalf("ImportImages: %v", err)
	}

	imports := f.callsOf(testCtr)
	wantImport := []string{testCtr, "--address", testSock, "--namespace", "k8s.io", "images", "import", "--local",
		"--platform", "linux/amd64", "--label", "io.cri-containerd.pinned=pinned", "-"}
	if !slices.Equal(imports[0], wantImport) {
		t.Errorf("import argv = %q, want %q", imports[0], wantImport)
	}

	// oci-layout 在前、index.json 在最后（截断的流不会建出镜像），中间只有可达的 blob，共用层只出现一次。
	wantEntries := []string{ocispec.ImageLayoutFile}
	for _, d := range []ocispec.Descriptor{pause.ref.Desc, pause.config, pause.layers[0], agent.ref.Desc, agent.config, agent.layers[1]} {
		wantEntries = append(wantEntries, "blobs/sha256/"+d.Digest.Encoded())
	}
	wantEntries = append(wantEntries, ocispec.ImageIndexFile)
	if !slices.Equal(f.lastImport, wantEntries) {
		t.Errorf("tar entries = %q, want %q", f.lastImport, wantEntries)
	}

	wantNames := []string{pause.ref.Canonical, digestName(pause), agent.ref.Canonical, digestName(agent)}
	var gotNames []string
	for _, m := range f.lastIndex.Manifests {
		gotNames = append(gotNames, m.Annotations[oci.AnnotationContainerdName])
		name := m.Annotations[oci.AnnotationContainerdName]
		wantRefName := "" // digest 名不带 ref.name
		if !strings.Contains(name, "@") {
			wantRefName = name[strings.LastIndex(name, ":")+1:]
		}
		if m.Annotations[ocispec.AnnotationRefName] != wantRefName {
			t.Errorf("index entry %s: ref.name = %q, want %q", name, m.Annotations[ocispec.AnnotationRefName], wantRefName)
		}
		if m.MediaType != ocispec.MediaTypeImageManifest || m.ArtifactType != "" {
			t.Errorf("index entry %s: mediaType %q artifactType %q", m.Digest, m.MediaType, m.ArtifactType)
		}
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Errorf("index names = %q, want %q", gotNames, wantNames)
	}
	if f.lastIndex.MediaType != ocispec.MediaTypeImageIndex || f.lastIndex.SchemaVersion != 2 {
		t.Errorf("index.json header = %q/%d", f.lastIndex.MediaType, f.lastIndex.SchemaVersion)
	}

	for _, n := range wantNames {
		img := f.images[n]
		if img.labels["io.cri-containerd.pinned"] != "pinned" {
			t.Errorf("image %s labels = %v, want pinned", n, img.labels)
		}
	}

	ls := imports[1]
	if !slices.Equal(ls[:8], []string{testCtr, "--address", testSock, "--namespace", "k8s.io", "images", "ls", "--quiet"}) || len(ls) != 8+len(wantNames) {
		t.Errorf("ls argv = %q", ls)
	}
	if want := `name=="registry.k8s.io/pause:3.10.2",target.digest=="` + pause.ref.Desc.Digest.String() +
		`",labels."io.cri-containerd.pinned"=="pinned"`; ls[8] != want {
		t.Errorf("ls filter = %s, want %s", ls[8], want)
	}

	var inspected []string
	for _, c := range f.callsOf(testCrictl) {
		inspected = append(inspected, c[len(c)-1])
	}
	if !slices.Equal(inspected, wantNames) {
		t.Errorf("crictl inspecti names = %q, want %q", inspected, wantNames)
	}
}

// TestImportImagesNotPinned：Pin 为假时不传 --label，核对不要求钉住，已有镜像的标签不动。
func TestImportImagesNotPinned(t *testing.T) {
	store, pause, _ := newTestSource(t)
	f := newFakeContainerd(t)
	f.images[pause.ref.Canonical] = fakeImage{target: pause.ref.Desc, labels: map[string]string{"keep": "me"}}

	o := f.options()
	o.Pin = false
	if err := ImportImages(context.Background(), store, []ImageRef{pause.ref}, o); err != nil {
		t.Fatalf("ImportImages: %v", err)
	}
	calls := f.callsOf(testCtr)
	if slices.Contains(calls[0], "--label") {
		t.Errorf("import argv has --label without Pin: %q", calls[0])
	}
	if strings.Contains(strings.Join(calls[1], " "), "labels.") {
		t.Errorf("ls filter checks labels without Pin: %q", calls[1])
	}
	if got := f.images[pause.ref.Canonical].labels; got["keep"] != "me" {
		t.Errorf("labels of an existing image changed without --label: %v", got)
	}
}

// TestImportImagesIdempotent：第二次导入同一组镜像同样成功，镜像仍指向同一清单且钉住；已有镜像指向别的清单时
// 被改正。
func TestImportImagesIdempotent(t *testing.T) {
	store, pause, agent := newTestSource(t)
	f := newFakeContainerd(t)
	f.images[pause.ref.Canonical] = fakeImage{target: agent.ref.Desc, labels: map[string]string{"io.cri-containerd.image": "managed"}}
	for range 2 {
		if err := ImportImages(context.Background(), store, []ImageRef{pause.ref, agent.ref}, f.options()); err != nil {
			t.Fatalf("ImportImages: %v", err)
		}
	}
	got := f.images[pause.ref.Canonical]
	if got.target.Digest != pause.ref.Desc.Digest || !maps.Equal(got.labels, map[string]string{"io.cri-containerd.pinned": "pinned"}) {
		t.Errorf("after re-import %s = %+v", pause.ref.Canonical, got)
	}
}

// TestImportImagesRejects：输入不合法时在运行 ctr 之前就报错。
func TestImportImagesRejects(t *testing.T) {
	store, pause, agent := newTestSource(t)
	index, err := oci.PushIndex(context.Background(), store, ocispec.Index{Manifests: []ocispec.Descriptor{pause.ref.Desc}})
	if err != nil {
		t.Fatal(err)
	}
	// missingLayer 的清单与配置放进 store，层不放。
	other := memory.New()
	missingLayer := pushTestImage(t, other, "registry.k8s.io/missing:1", []byte("not in the source store"))
	for _, d := range []ocispec.Descriptor{missingLayer.ref.Desc, missingLayer.config} {
		raw, err := content.FetchAll(context.Background(), other, d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := oci.PushBlob(context.Background(), store, d.MediaType, raw); err != nil {
			t.Fatal(err)
		}
	}
	v1Manifest, err := oci.PushBlob(context.Background(), store, ocispec.MediaTypeImageManifest,
		[]byte(`{"schemaVersion":1,"config":{"digest":"`+pause.config.Digest.String()+`","size":1},"layers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	wrongType, err := oci.PushBlob(context.Background(), store, ocispec.MediaTypeImageManifest,
		[]byte(`{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","config":{"digest":"`+
			pause.config.Digest.String()+`","size":1},"layers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	arm := pause.ref
	arm.Desc.Platform = &ocispec.Platform{OS: "linux", Architecture: "arm64"}

	with := func(canonical string, d ocispec.Descriptor) ImageRef { return ImageRef{Canonical: canonical, Desc: d} }
	sized := func(d ocispec.Descriptor, size int64) ocispec.Descriptor { d.Size = size; return d }
	typed := func(d ocispec.Descriptor, mt string) ocispec.Descriptor { d.MediaType = mt; return d }

	cases := []struct {
		name string
		imgs []ImageRef
		want string
	}{
		{"empty", nil, "no images"},
		{"short name", []ImageRef{with("pause:3.10.2", pause.ref.Desc)}, "not in normalized form"},
		{"docker.io without library", []ImageRef{with("docker.io/busybox:1.37", pause.ref.Desc)}, "not in normalized form"},
		{"no tag", []ImageRef{with("registry.k8s.io/pause", pause.ref.Desc)}, "not in normalized form"},
		{"canonical with digest", []ImageRef{with(digestName(pause), pause.ref.Desc)}, "must not carry a digest"},
		{"uppercase path", []ImageRef{with("registry.k8s.io/Pause:1", pause.ref.Desc)}, "invalid repository path component"},
		{"index", []ImageRef{with("registry.k8s.io/pause:3.10.2", index)}, "not a platform image manifest"},
		{"zero size", []ImageRef{with("registry.k8s.io/pause:3.10.2", sized(pause.ref.Desc, 0))}, "out of range"},
		{"huge manifest", []ImageRef{with("registry.k8s.io/pause:3.10.2", sized(pause.ref.Desc, 5<<20))}, "out of range"},
		{"bad digest", []ImageRef{with("registry.k8s.io/pause:3.10.2", ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: "sha256:xyz", Size: 10})}, "invalid manifest digest"},
		{"platform mismatch", []ImageRef{arm}, "does not match import platform linux/amd64"},
		{"same name two manifests", []ImageRef{pause.ref, with(pause.ref.Canonical, agent.ref.Desc)}, "two different manifests"},
		{"same manifest two media types", []ImageRef{pause.ref, with("registry.k8s.io/pause:other", typed(pause.ref.Desc, "application/vnd.docker.distribution.manifest.v2+json"))}, "different media types or sizes"},
		{"manifest not in source", []ImageRef{with("registry.k8s.io/pause:3.10.2", sized(agent.ref.Desc, agent.ref.Desc.Size-1))}, "read manifest"},
		{"layer not in source", []ImageRef{missingLayer.ref}, "is missing from the source layout"},
		{"schema 1", []ImageRef{with("registry.k8s.io/v1:1", v1Manifest)}, "schemaVersion 1"},
		{"media type differs from descriptor", []ImageRef{with("registry.k8s.io/wrong:1", wrongType)}, "differs from the descriptor"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeContainerd(t)
			err := ImportImages(context.Background(), store, tc.imgs, f.options())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if len(f.calls) != 0 {
				t.Errorf("commands ran despite invalid input: %q", f.calls)
			}
		})
	}

	t.Run("bad platform option", func(t *testing.T) {
		f := newFakeContainerd(t)
		o := f.options()
		o.Platform = "linux"
		if err := ImportImages(context.Background(), store, []ImageRef{pause.ref}, o); err == nil || !strings.Contains(err.Error(), "invalid platform") {
			t.Fatalf("err = %v", err)
		}
	})
}

// tamperingStorage 读某个 blob 时返回改过的内容（长度不变），模拟离线包里被改过的层。
type tamperingStorage struct {
	content.ReadOnlyStorage
	target digest.Digest
}

func (s tamperingStorage) Fetch(ctx context.Context, d ocispec.Descriptor) (io.ReadCloser, error) {
	rc, err := s.ReadOnlyStorage.Fetch(ctx, d)
	if err != nil || d.Digest != s.target {
		return rc, err
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	data[0] ^= 0xff
	return io.NopCloser(bytes.NewReader(data)), nil
}

// TestImportImagesTamperedBlob：层的内容与 digest 对不上时，错误指向这个 blob，ctr 读到截断的 tar 而不建任何镜像。
func TestImportImagesTamperedBlob(t *testing.T) {
	store, pause, agent := newTestSource(t)
	f := newFakeContainerd(t)
	src := tamperingStorage{ReadOnlyStorage: store, target: agent.layers[1].Digest}

	err := ImportImages(context.Background(), src, []ImageRef{pause.ref, agent.ref}, f.options())
	if err == nil || !strings.Contains(err.Error(), agent.layers[1].Digest.String()) || !errors.Is(err, content.ErrMismatchedDigest) {
		t.Fatalf("err = %v, want a digest mismatch on %s", err, agent.layers[1].Digest)
	}
	if len(f.images) != 0 {
		t.Errorf("images were created from a broken stream: %v", slices.Collect(maps.Keys(f.images)))
	}
	if len(f.callsOf(testCrictl)) != 0 {
		t.Error("verification ran after a failed import")
	}
}

// TestImportImagesCtrFailures：ctr 失败、提前退出（读或不读标准输入）都不会卡住，错误里带 ctr 的输出。
func TestImportImagesCtrFailures(t *testing.T) {
	store, pause, agent := newTestSource(t)
	cases := []struct {
		name string
		hook func(stdin io.Reader) ([]byte, error)
		want string
	}{
		{"fails after reading", func(stdin io.Reader) ([]byte, error) {
			_, _ = io.Copy(io.Discard, stdin)
			return []byte("ctr: failed to unpack: no space left on device"), errors.New("exit status 1")
		}, "no space left on device"},
		{"exits without reading", func(io.Reader) ([]byte, error) {
			return []byte("ctr: connection refused"), errors.New("exit status 1")
		}, "connection refused"},
		{"succeeds without reading everything", func(stdin io.Reader) ([]byte, error) {
			_, _ = io.CopyN(io.Discard, stdin, 100)
			return nil, nil
		}, "before reading the whole image layout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeContainerd(t)
			f.importHook = tc.hook
			done := make(chan error, 1)
			go func() {
				done <- ImportImages(context.Background(), store, []ImageRef{pause.ref, agent.ref}, f.options())
			}()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("ImportImages hangs when ctr stops reading its input")
			}
		})
	}
}

// TestImportImagesVerification：containerd 表里少了名字、CRI 迟迟不报钉住时失败；CRI 晚几次才看得见时轮询到通过。
func TestImportImagesVerification(t *testing.T) {
	store, pause, agent := newTestSource(t)
	imgs := []ImageRef{pause.ref, agent.ref}

	t.Run("containerd misses a name", func(t *testing.T) {
		f := newFakeContainerd(t)
		f.lsHook = func([]string) ([]byte, error) { return []byte(pause.ref.Canonical + "\n"), nil }
		err := ImportImages(context.Background(), store, imgs, f.options())
		if err == nil || !strings.Contains(err.Error(), digestName(pause)) || !strings.Contains(err.Error(), "not pinned") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("CRI catches up", func(t *testing.T) {
		f := newFakeContainerd(t)
		f.criLag = 3
		if err := ImportImages(context.Background(), store, imgs, f.options()); err != nil {
			t.Fatalf("ImportImages: %v", err)
		}
		if got := len(f.callsOf(testCrictl)); got != 4*(f.criLag+1) {
			t.Errorf("crictl ran %d times, want %d", got, 4*(f.criLag+1))
		}
	})
	t.Run("CRI never pinned", func(t *testing.T) {
		f := newFakeContainerd(t)
		f.criPinOff = true
		o := f.options()
		o.VerifyTimeout = 30 * time.Millisecond
		err := ImportImages(context.Background(), store, imgs, o)
		if err == nil || !strings.Contains(err.Error(), "not pinned") || !strings.Contains(err.Error(), agent.ref.Canonical) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("CRI never sees the digest name", func(t *testing.T) {
		f := newFakeContainerd(t)
		f.criLag = 1 << 30
		o := f.options()
		o.VerifyTimeout = 30 * time.Millisecond
		err := ImportImages(context.Background(), store, imgs, o)
		if err == nil || !strings.Contains(err.Error(), "no such image") || !strings.Contains(err.Error(), digestName(agent)) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("other namespace skips CRI", func(t *testing.T) {
		f := newFakeContainerd(t)
		o := f.options()
		o.Namespace = "matrspace-test"
		if err := ImportImages(context.Background(), store, imgs, o); err != nil {
			t.Fatalf("ImportImages: %v", err)
		}
		if n := len(f.callsOf(testCrictl)); n != 0 {
			t.Errorf("crictl ran %d times for a non-CRI namespace", n)
		}
	})
	t.Run("canceled while polling", func(t *testing.T) {
		f := newFakeContainerd(t)
		f.criLag = 1 << 30
		ctx, cancel := context.WithCancel(context.Background())
		o := f.options()
		o.VerifyTimeout = time.Minute
		o.Exec = func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
			if name == testCrictl {
				cancel()
			}
			return f.exec(ctx, stdin, name, args...)
		}
		if err := ImportImages(ctx, store, imgs, o); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
}

// TestImportImagesDefaults：零值选项取默认的 ctr、crictl、命名空间、socket 与本机架构。
func TestImportImagesDefaults(t *testing.T) {
	o, p, err := ImportOptions{}.withDefaults()
	if err != nil {
		t.Fatal(err)
	}
	if o.Ctr != DefaultCtrPath || o.Crictl != DefaultCrictlPath || o.Namespace != "k8s.io" || o.Address != DefaultContainerdAddress ||
		o.VerifyTimeout != DefaultImportVerifyTimeout || o.Exec == nil {
		t.Errorf("defaults = %+v", o)
	}
	if p.OS != "linux" || p.Architecture != runtime.GOARCH {
		t.Errorf("default platform = %+v", p)
	}
}

// TestExecImageCommand：默认的 Exec 把标准输入交给子进程，返回标准输出，失败时错误里带标准错误。
func TestExecImageCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	out, err := execImageCommand(context.Background(), strings.NewReader("hello"), "/bin/sh", "-c", "cat; echo oops >&2; exit 3")
	if string(out) != "hello" || err == nil || !strings.Contains(err.Error(), "oops") || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	out, err = execImageCommand(context.Background(), nil, "/bin/sh", "-c", "echo ok")
	if err != nil || string(out) != "ok\n" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
}

func TestCmdBuffers(t *testing.T) {
	var so imageCmdStdout
	so.max = 4
	_, _ = so.Write([]byte("abc"))
	_, _ = so.Write([]byte("def"))
	if string(so.Bytes()) != "abcd" || !so.overflow {
		t.Errorf("stdout buffer = %q overflow %v", so.Bytes(), so.overflow)
	}
	se := imageCmdStderr{max: 4}
	_, _ = se.Write([]byte("abc"))
	_, _ = se.Write([]byte("def"))
	if se.String() != "cdef" {
		t.Errorf("stderr tail = %q", se.String())
	}
}

// TestNormalizeImageRef：规范化与 containerd 的 ParseDockerRef 一致（用例取自 distribution/reference 的规则）。
func TestNormalizeImageRef(t *testing.T) {
	const d = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	ok := []struct{ in, want, cri string }{
		{"busybox", "docker.io/library/busybox:latest", "docker.io/library/busybox:latest"},
		{"busybox:1.37", "docker.io/library/busybox:1.37", "docker.io/library/busybox:1.37"},
		{"user/app", "docker.io/user/app:latest", "docker.io/user/app:latest"},
		{"docker.io/busybox", "docker.io/library/busybox:latest", "docker.io/library/busybox:latest"},
		{"index.docker.io/library/busybox:1", "docker.io/library/busybox:1", "docker.io/library/busybox:1"},
		{"localhost/app", "localhost/app:latest", "localhost/app:latest"},
		{"localhost:5000/app:v1", "localhost:5000/app:v1", "localhost:5000/app:v1"},
		{"registry.k8s.io/pause:3.10.2", "registry.k8s.io/pause:3.10.2", "registry.k8s.io/pause:3.10.2"},
		{"registry.k8s.io/coredns/coredns:v1.14.2", "registry.k8s.io/coredns/coredns:v1.14.2", "registry.k8s.io/coredns/coredns:v1.14.2"},
		{"quay.io/cilium/cilium:v1.20.5@" + d, "quay.io/cilium/cilium:v1.20.5@" + d, "quay.io/cilium/cilium@" + d},
		{"registry.matrspace.invalid/matrspace/matr-agent@" + d, "registry.matrspace.invalid/matrspace/matr-agent@" + d, "registry.matrspace.invalid/matrspace/matr-agent@" + d},
		{"10.0.0.1:5000/matrspace/images/registry.k8s.io/pause@" + d, "10.0.0.1:5000/matrspace/images/registry.k8s.io/pause@" + d, "10.0.0.1:5000/matrspace/images/registry.k8s.io/pause@" + d},
		{"[fd00::1]:5000/app:v1", "[fd00::1]:5000/app:v1", "[fd00::1]:5000/app:v1"},
		{"Example.com/app", "Example.com/app:latest", "Example.com/app:latest"},
		{"a__b/c-----d/e.f_g:T_ag-1.2", "docker.io/a__b/c-----d/e.f_g:T_ag-1.2", "docker.io/a__b/c-----d/e.f_g:T_ag-1.2"},
	}
	for _, tc := range ok {
		n, err := NormalizeImageRef(tc.in)
		if err != nil {
			t.Errorf("NormalizeImageRef(%q): %v", tc.in, err)
			continue
		}
		if n.String() != tc.want || n.CRIRef() != tc.cri {
			t.Errorf("NormalizeImageRef(%q) = %q (CRI %q), want %q (CRI %q)", tc.in, n.String(), n.CRIRef(), tc.want, tc.cri)
		}
	}
	bad := []string{
		"", " busybox", "busy box", "busybox\n", "busybox:", "busybox:-1", "busybox@sha256:abc", "busybox@" + d + "x",
		"Busybox", "docker.io/Library/busybox", "a//b", "-a/b", "a/b-", "registry.k8s.io/",
		"example.com:port/app", "busybox:" + strings.Repeat("t", 129), "example.com/" + strings.Repeat("a", 250),
		"busybox:tag:extra", "-host.com/app", "host-.com/app",
	}
	for _, in := range bad {
		if n, err := NormalizeImageRef(in); err == nil {
			t.Errorf("NormalizeImageRef(%q) = %q, want an error", in, n.String())
		}
	}
}

// FuzzNormalizeImageRef：Pod 里的镜像写法来自用户。规范化不 panic；结果再规范化一次不变（幂等），不含空白，
// 带 digest 时 CRIRef 不带标签。
func FuzzNormalizeImageRef(f *testing.F) {
	for _, s := range []string{"busybox", "registry.k8s.io/pause:3.10.2", "quay.io/cilium/cilium:v1@sha256:" + strings.Repeat("a", 64),
		"localhost:5000/a/b", "[::1]:1/x", "index.docker.io/x", "a:b:c", "@", ":", "/"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := NormalizeImageRef(s)
		if err != nil {
			return
		}
		again, err := NormalizeImageRef(n.String())
		if err != nil || again != n {
			t.Fatalf("not idempotent: %q -> %q -> %+v (%v)", s, n.String(), again, err)
		}
		if strings.ContainsFunc(n.String(), func(r rune) bool { return r <= ' ' }) {
			t.Fatalf("normalized %q contains whitespace", n.String())
		}
		if n.Digest != "" && n.CRIRef() != n.Repository+"@"+n.Digest.String() {
			t.Fatalf("CRIRef %q of a digested reference is not <repository>@<digest>", n.CRIRef())
		}
		if n.Digest == "" && (n.Tag == "" || n.CRIRef() != n.Repository+":"+n.Tag) {
			t.Fatalf("CRIRef %q of a tagged reference is not <repository>:<tag>", n.CRIRef())
		}
	})
}
