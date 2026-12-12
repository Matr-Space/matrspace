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
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/oci"
)

// 系统镜像的钉住导入（实现规格 supplychain §14.1；出口第 8 条：hub 宕机时自建集群的系统 Pod 重启、重新调度都不必
// 拉取镜像）。
//
// 做法：把要导入的镜像现场拼成一个最小的 OCI layout tar（只含从这些平台清单可达的 blob），经管道交给
// `ctr images import --local --label io.cri-containerd.pinned=pinned -`。依据 containerd v2.3.8 的源码
// （client/import.go、cmd/ctr/commands/images/import.go）：
//   - 镜像名先取 index.json 条目上的 io.containerd.image.name，有它就不再按 --base-name 或 ref.name 改写；
//   - --label 经 WithImageLabels 落到每个导入的镜像上；已有的同名镜像走 Update(target, labels)，所以重复导入
//     会把标签与指向一并改正（标签整组替换）；
//   - --local 走 client.Import 而不是 Transfer 服务，命名与打标签的语义如上，可以从源码确定；
//   - “-” 表示从标准输入读。
//
// 每个镜像起两个名字，都钉住（决定 L-26）：<仓库>:<标签> 与 <仓库>@<平台清单 digest>。Pod 写 name@digest
// 或 name:tag@digest 时（P3.3 的 --agent-image、Cilium 的 useDigest），CRI 按 <仓库>@<digest> 查本地镜像；
// containerd 2.3.8 对“只按标签导入”的镜像能否按 digest 命中没有验证过（lc §13.3 的 K0 来定），所以两个名字
// 都起，命中与否都不依赖那个未验证的行为。
//
// 导入之后核对两层：containerd 的镜像表（ctr images ls 的过滤器：名字、目标 digest、钉住标签都对上），以及
// CRI 的视图（crictl inspecti 两个名字都解析得到、repoDigests 含 <仓库>@<digest>、pinned 为真）。kubelet
// 正是经 CRI 的 ImageStatus 判断 IfNotPresent 要不要拉，所以后者才是出口第 8 条真正依赖的那一层；CRI 的镜像
// 缓存靠 containerd 的事件异步更新，核对时轮询到 VerifyTimeout 为止。

// 导入的默认值。v0.3.0 的平台只有 linux/amd64（决定 SC-9）；平台默认取本程序的架构，与它所在的主机一致。
const (
	DefaultCtrPath             = "/usr/local/bin/ctr"
	DefaultCrictlPath          = "/usr/local/bin/crictl"
	DefaultContainerdNamespace = "k8s.io"
	DefaultContainerdAddress   = "/run/containerd/containerd.sock"
	DefaultImportVerifyTimeout = 60 * time.Second
)

const (
	// maxManifestBytes 是平台清单的大小上限（containerd 读清单时也设了同量级的上限）。
	maxManifestBytes = 4 << 20
	// maxCommandStdout 是外部命令标准输出的上限：crictl 列出几百个镜像也远在这之下。
	maxCommandStdout = 16 << 20
	// maxCommandStderr 是错误信息里保留的标准错误的末尾。
	maxCommandStderr = 4 << 10
	// commandWaitDelay：进程退出后最多再等这么久收回它的输入输出管道（见 exec.Cmd.WaitDelay）。
	commandWaitDelay = 10 * time.Second
	// defaultImportPollInterval 是核对 CRI 视图时的轮询间隔。
	defaultImportPollInterval = 500 * time.Millisecond
	// criCommandTimeout 是 crictl 连接 CRI 的超时。
	criCommandTimeout = "10s"
)

// errImportStreamAbandoned：ctr 已经退出、不再读管道时，写 layout 的一侧收到这个错误。
var errImportStreamAbandoned = errors.New("ctr stopped reading the image layout stream")

// ImageRef 是要导入的一个镜像（实现规格 supplychain §14.1）。
type ImageRef struct {
	// Canonical 是规范名 <仓库>:<标签>，如 registry.k8s.io/pause:3.10.2（决定 K-100）。必须已经是 CRI 规范化
	// 之后的写法（带域名；docker.io 上的官方镜像带 library/），并且不带 digest：digest 由 Desc 给出。
	Canonical string
	// Desc 是平台清单（OCI 或 Docker schema 2 的 image manifest，不是多架构索引）的描述符，取自验过签的版本
	// 清单。
	Desc ocispec.Descriptor
}

// ImportOptions 是 ImportImages 的选项；零值字段取上面的默认值。
type ImportOptions struct {
	// Ctr 是 ctr 的路径。
	Ctr string
	// Crictl 是 crictl 的路径，用于核对 CRI 的视图。
	Crictl string
	// Namespace 是 containerd 的命名空间。CRI 只看 k8s.io，换成别的命名空间时不核对 CRI 视图。
	Namespace string
	// Platform 是 <os>/<arch>[/<variant>]，默认 linux/<本程序的架构>。Desc 带平台时必须与它一致。
	Platform string
	// Address 是 containerd 的 socket。
	Address string
	// Snapshotter 非空时传给 ctr 的 --snapshotter；为空时用 ctr 的默认值（与 CRI 的默认 overlayfs 一致）。
	// 两者不一致也不会出错，只是 CRI 建容器时再解包一次。
	Snapshotter string
	// Pin 为真时给每个名字打上 io.cri-containerd.pinned=pinned：kubelet 的镜像回收跳过钉住的镜像（RFC 0004
	// 附录 A 第 22 条）。为假时不传 --label，已有镜像的标签保持原样（不会因此取消钉住）。
	Pin bool
	// SkipCRICheck 为真时不核对 CRI 视图。只用于 CRI 插件没有启用的环境；系统镜像的导入不要设它。
	SkipCRICheck bool
	// VerifyTimeout 是等 CRI 视图跟上的时间。
	VerifyTimeout time.Duration
	// Exec 运行一条外部命令：stdin 为 nil 时不给标准输入；返回标准输出，失败时错误里带标准错误的末尾。
	// 为空时用 os/exec。测试与 kind e2e（docker exec 进节点）替换它。
	Exec func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error)

	// pollInterval 是核对 CRI 视图的轮询间隔；只有测试改它。
	pollInterval time.Duration
}

func (o ImportOptions) withDefaults() (ImportOptions, ocispec.Platform, error) {
	if o.Ctr == "" {
		o.Ctr = DefaultCtrPath
	}
	if o.Crictl == "" {
		o.Crictl = DefaultCrictlPath
	}
	if o.Namespace == "" {
		o.Namespace = DefaultContainerdNamespace
	}
	if o.Platform == "" {
		o.Platform = "linux/" + runtime.GOARCH
	}
	if o.Address == "" {
		o.Address = DefaultContainerdAddress
	}
	if o.VerifyTimeout <= 0 {
		o.VerifyTimeout = DefaultImportVerifyTimeout
	}
	if o.pollInterval <= 0 {
		o.pollInterval = defaultImportPollInterval
	}
	if o.Exec == nil {
		o.Exec = execImageCommand
	}
	p, err := parseImagePlatform(o.Platform)
	if err != nil {
		return o, ocispec.Platform{}, err
	}
	return o, p, nil
}

// ImportImages 把 imgs 从 src（离线包的 OCI layout，或 stage.StageImages 落到本地的 layout）导入 containerd，
// 每个镜像起标签名与 digest 名两个名字，Pin 为真时都钉住，然后核对 containerd 与 CRI 两层视图。
//
// 只传从这些平台清单可达的 blob（清单、配置、各层），签名、SBOM 等 referrer 不进 containerd。每个 blob 边传边按
// 描述符核对 digest 与大小，对不上就中断管道；index.json 写在最后，ctr 收到的归档缺了它而失败，不会建出任何
// 镜像（镜像记录在 ctr 读完整个 tar 之后才按 index.json 创建）。
//
// 重复调用是幂等的：同名镜像被改指到这次给的清单；Pin 为真时它们的标签整组换成钉住标签（containerd 按
// labels 整体更新，CRI 拉取时加的 io.cri-containerd.image=managed 之类的标签随之去掉，它只是说明性的）。
func ImportImages(ctx context.Context, src content.ReadOnlyStorage, imgs []ImageRef, o ImportOptions) error {
	o, platform, err := o.withDefaults()
	if err != nil {
		return err
	}
	plan, err := planImport(ctx, src, imgs, platform)
	if err != nil {
		return err
	}
	if err := runImport(ctx, src, plan, o); err != nil {
		return err
	}
	return verifyImport(ctx, plan, o)
}

// importName 是导入后 containerd 里的一个镜像名及其目标。
type importName struct {
	// name 是 <仓库>:<标签> 或 <仓库>@<digest>。
	name string
	repo string
	// tag 是标签名的标签，digest 名为空。
	tag    string
	target ocispec.Descriptor
}

// importPlan 是一次导入要写进 tar 的东西。
type importPlan struct {
	// names 是要建的镜像名，按输入顺序，每个镜像先标签名后 digest 名。
	names []importName
	// index 是 index.json 的内容。
	index []byte
	// manifests 是已经取来并核对过的清单内容，按 digest。
	manifests map[digest.Digest][]byte
	// blobs 是要写进 tar 的 blob（含清单），按首次出现的顺序，去重。
	blobs []ocispec.Descriptor
}

// imageManifest 只取导入需要的字段；OCI 与 Docker schema 2 的清单都是这个形状。
type imageManifest struct {
	SchemaVersion int                  `json:"schemaVersion"`
	MediaType     string               `json:"mediaType,omitempty"`
	Config        ocispec.Descriptor   `json:"config"`
	Layers        []ocispec.Descriptor `json:"layers"`
}

const mediaTypeDockerManifest = "application/vnd.docker.distribution.manifest.v2+json"

func planImport(ctx context.Context, src content.ReadOnlyStorage, imgs []ImageRef, platform ocispec.Platform) (*importPlan, error) {
	if len(imgs) == 0 {
		return nil, errors.New("no images to import")
	}
	plan := &importPlan{manifests: map[digest.Digest][]byte{}}
	byName := map[string]digest.Digest{}
	targets := map[digest.Digest]ocispec.Descriptor{}
	blobSizes := map[digest.Digest]int64{}
	addBlob := func(d ocispec.Descriptor) error {
		if size, ok := blobSizes[d.Digest]; ok {
			if size != d.Size {
				return fmt.Errorf("blob %s is referenced with two different sizes (%d and %d)", d.Digest, size, d.Size)
			}
			return nil
		}
		blobSizes[d.Digest] = d.Size
		plan.blobs = append(plan.blobs, ocispec.Descriptor{MediaType: d.MediaType, Digest: d.Digest, Size: d.Size})
		return nil
	}
	addName := func(n importName) error {
		if prev, ok := byName[n.name]; ok {
			if prev != n.target.Digest {
				return fmt.Errorf("image name %s is given for two different manifests (%s and %s)", n.name, prev, n.target.Digest)
			}
			return nil
		}
		byName[n.name] = n.target.Digest
		plan.names = append(plan.names, n)
		return nil
	}

	for _, img := range imgs {
		name, err := checkCanonical(img.Canonical)
		if err != nil {
			return nil, err
		}
		target, err := checkManifestDescriptor(img, platform)
		if err != nil {
			return nil, err
		}
		if err := addName(importName{name: img.Canonical, repo: name.Repository, tag: name.Tag, target: target}); err != nil {
			return nil, err
		}
		if err := addName(importName{name: name.Repository + "@" + target.Digest.String(), repo: name.Repository, target: target}); err != nil {
			return nil, err
		}
		if prev, done := targets[target.Digest]; done {
			if prev.MediaType != target.MediaType || prev.Size != target.Size {
				return nil, fmt.Errorf("image %s: manifest %s is described twice with different media types or sizes", img.Canonical, target.Digest)
			}
			continue
		}
		targets[target.Digest] = target

		raw, err := content.FetchAll(ctx, src, target)
		if err != nil {
			return nil, fmt.Errorf("image %s: read manifest %s: %w", img.Canonical, target.Digest, err)
		}
		m, err := parseImageManifest(raw, target.MediaType)
		if err != nil {
			return nil, fmt.Errorf("image %s: manifest %s: %w", img.Canonical, target.Digest, err)
		}
		plan.manifests[target.Digest] = raw
		if err := addBlob(target); err != nil {
			return nil, err
		}
		for _, d := range append([]ocispec.Descriptor{m.Config}, m.Layers...) {
			ok, err := src.Exists(ctx, d)
			if err != nil {
				return nil, fmt.Errorf("image %s: check blob %s: %w", img.Canonical, d.Digest, err)
			}
			if !ok {
				return nil, fmt.Errorf("image %s: blob %s (%s) is missing from the source layout", img.Canonical, d.Digest, d.MediaType)
			}
			if err := addBlob(d); err != nil {
				return nil, err
			}
		}
	}

	idx := ocispec.Index{
		Versioned: specs.Versioned{SchemaVersion: 2},
		MediaType: ocispec.MediaTypeImageIndex,
		Manifests: make([]ocispec.Descriptor, 0, len(plan.names)),
	}
	for _, n := range plan.names {
		d := n.target
		d.Annotations = map[string]string{oci.AnnotationContainerdName: n.name}
		if n.tag != "" {
			d.Annotations[ocispec.AnnotationRefName] = n.tag
		}
		idx.Manifests = append(idx.Manifests, d)
	}
	raw, err := json.Marshal(idx)
	if err != nil {
		return nil, fmt.Errorf("encode index.json: %w", err)
	}
	plan.index = raw
	return plan, nil
}

// checkCanonical 要求规范名正是 CRI 规范化之后的 <仓库>:<标签>。
func checkCanonical(s string) (ImageName, error) {
	n, err := NormalizeImageRef(s)
	if err != nil {
		return ImageName{}, err
	}
	if n.Digest != "" {
		return ImageName{}, fmt.Errorf("canonical image name %s must not carry a digest (the digest comes from the manifest descriptor)", s)
	}
	if n.String() != s {
		return ImageName{}, fmt.Errorf("canonical image name %s is not in normalized form (CRI looks it up as %s)", s, n.String())
	}
	return n, nil
}

// checkManifestDescriptor 核对描述符是一个大小合理、平台对得上的平台清单，返回只留导入需要的字段的副本。
func checkManifestDescriptor(img ImageRef, platform ocispec.Platform) (ocispec.Descriptor, error) {
	d := img.Desc
	if err := d.Digest.Validate(); err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("image %s: invalid manifest digest %q: %w", img.Canonical, d.Digest, err)
	}
	switch d.MediaType {
	case ocispec.MediaTypeImageManifest, mediaTypeDockerManifest:
	default:
		return ocispec.Descriptor{}, fmt.Errorf("image %s: descriptor media type %q is not a platform image manifest", img.Canonical, d.MediaType)
	}
	if d.Size <= 0 || d.Size > maxManifestBytes {
		return ocispec.Descriptor{}, fmt.Errorf("image %s: manifest size %d out of range (1..%d)", img.Canonical, d.Size, maxManifestBytes)
	}
	out := ocispec.Descriptor{MediaType: d.MediaType, Digest: d.Digest, Size: d.Size}
	if d.Platform != nil {
		if !sameImagePlatform(*d.Platform, platform) {
			return ocispec.Descriptor{}, fmt.Errorf("image %s: manifest platform %s does not match import platform %s",
				img.Canonical, formatImagePlatform(*d.Platform), formatImagePlatform(platform))
		}
		p := *d.Platform
		out.Platform = &p
	}
	return out, nil
}

// parseImageManifest 解析平台清单，核对导入用到的字段。
func parseImageManifest(raw []byte, descMediaType string) (*imageManifest, error) {
	var m imageManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if m.SchemaVersion != 2 {
		return nil, fmt.Errorf("schemaVersion %d is not 2", m.SchemaVersion)
	}
	if m.MediaType != "" && m.MediaType != descMediaType {
		return nil, fmt.Errorf("mediaType %q differs from the descriptor's %q", m.MediaType, descMediaType)
	}
	if err := checkBlobDescriptor("config", m.Config); err != nil {
		return nil, err
	}
	for i, l := range m.Layers {
		if err := checkBlobDescriptor(fmt.Sprintf("layer %d", i), l); err != nil {
			return nil, err
		}
	}
	return &m, nil
}

func checkBlobDescriptor(what string, d ocispec.Descriptor) error {
	if err := d.Digest.Validate(); err != nil {
		return fmt.Errorf("%s: invalid digest %q: %w", what, d.Digest, err)
	}
	if d.Size < 0 {
		return fmt.Errorf("%s %s: negative size %d", what, d.Digest, d.Size)
	}
	return nil
}

// runImport 把 layout tar 经管道交给 ctr images import。
func runImport(ctx context.Context, src content.Fetcher, plan *importPlan, o ImportOptions) error {
	args := []string{"--address", o.Address, "--namespace", o.Namespace, "images", "import", "--local", "--platform", o.Platform}
	if o.Snapshotter != "" {
		args = append(args, "--snapshotter", o.Snapshotter)
	}
	if o.Pin {
		args = append(args, "--label", oci.LabelPinned)
	}
	args = append(args, "-")

	pr, pw := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := writeImportLayout(ctx, pw, src, plan)
		_ = pw.CloseWithError(err) // err 为 nil 时读的一侧得到 EOF
		written <- err
	}()
	out, runErr := o.Exec(ctx, pr, o.Ctr, args...)
	// ctr 提前退出时没人再读管道：关掉读的一侧，让写的一侧不再阻塞。
	_ = pr.CloseWithError(errImportStreamAbandoned)
	writeErr := <-written

	switch {
	case writeErr != nil && !errors.Is(writeErr, errImportStreamAbandoned):
		// 写 layout 失败（blob 读不到、digest 对不上）是根因；ctr 随后读到截断的 tar，它的报错只作补充。
		if runErr != nil {
			return fmt.Errorf("stream image layout to %s: %w (ctr: %w)", o.Ctr, writeErr, runErr)
		}
		return fmt.Errorf("stream image layout to %s: %w", o.Ctr, writeErr)
	case runErr != nil:
		return fmt.Errorf("ctr images import: %w%s", runErr, imageCmdOutputSuffix(out))
	case writeErr != nil:
		return fmt.Errorf("ctr images import exited successfully before reading the whole image layout%s", imageCmdOutputSuffix(out))
	}
	return nil
}

// writeImportLayout 写一个最小的 OCI layout tar：oci-layout、各 blob，最后是 index.json。条目的时间、属主固定，
// 同样的输入得到同样的字节。
//
// index.json 必须最后写。写的一侧出错时管道被关掉，os/exec 只是关掉子进程的标准输入，ctr 看到的是干净的 EOF；
// Go 的 archive/tar 把落在条目边界上的 EOF 当作归档正常结束（containerd 的 ImportIndex 用的就是它）。index.json
// 在前的话，ctr 会拿已经收到的部分建镜像：镜像记录建好了、层却不全，解包失败时名字（还钉住了）已经留在
// containerd 里。index.json 在最后，截断在任何位置都只会得到“缺少 index.json”或读到半个条目，一个镜像也不建。
func writeImportLayout(ctx context.Context, w io.Writer, src content.Fetcher, plan *importPlan) error {
	tw := tar.NewWriter(w)
	layout, err := json.Marshal(ocispec.ImageLayout{Version: ocispec.ImageLayoutVersion})
	if err != nil {
		return err
	}
	if err := writeTarFile(tw, ocispec.ImageLayoutFile, int64(len(layout)), bytes.NewReader(layout)); err != nil {
		return err
	}
	for _, d := range plan.blobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := "blobs/" + d.Digest.Algorithm().String() + "/" + d.Digest.Encoded()
		if raw, ok := plan.manifests[d.Digest]; ok {
			if err := writeTarFile(tw, name, int64(len(raw)), bytes.NewReader(raw)); err != nil {
				return err
			}
			continue
		}
		if err := writeBlob(ctx, tw, src, name, d); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeTarFile(tw, ocispec.ImageIndexFile, int64(len(plan.index)), bytes.NewReader(plan.index)); err != nil {
		return err
	}
	return tw.Close()
}

func writeBlob(ctx context.Context, tw *tar.Writer, src content.Fetcher, name string, d ocispec.Descriptor) error {
	rc, err := src.Fetch(ctx, d)
	if err != nil {
		return fmt.Errorf("read blob %s: %w", d.Digest, err)
	}
	defer func() { _ = rc.Close() }()
	vr := content.NewVerifyReader(rc, d)
	if err := writeTarFile(tw, name, d.Size, vr); err != nil {
		return fmt.Errorf("blob %s: %w", d.Digest, err)
	}
	if err := vr.Verify(); err != nil {
		return fmt.Errorf("blob %s does not match its descriptor: %w", d.Digest, err)
	}
	return nil
}

func writeTarFile(tw *tar.Writer, name string, size int64, r io.Reader) error {
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Mode:     0o644,
		Size:     size,
		ModTime:  time.Unix(0, 0),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	n, err := io.Copy(tw, r)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: wrote %d of %d bytes: %w", name, n, size, io.ErrUnexpectedEOF)
	}
	return nil
}

// verifyImport 核对 containerd 的镜像表与 CRI 的视图。
func verifyImport(ctx context.Context, plan *importPlan, o ImportOptions) error {
	if err := verifyContainerdImages(ctx, plan, o); err != nil {
		return err
	}
	if o.SkipCRICheck || o.Namespace != DefaultContainerdNamespace {
		return nil
	}
	return verifyCRIImages(ctx, plan, o)
}

// verifyContainerdImages 用 ctr images ls 的过滤器一次查完：每个名字一条过滤器（名字、目标 digest，Pin 时加
// 钉住标签，条件之间是“与”），多条过滤器之间是“或”，输出的名字必须覆盖全部。
func verifyContainerdImages(ctx context.Context, plan *importPlan, o ImportOptions) error {
	key, value, _ := strings.Cut(oci.LabelPinned, "=")
	args := []string{"--address", o.Address, "--namespace", o.Namespace, "images", "ls", "--quiet"}
	for _, n := range plan.names {
		f := "name==" + quoteFilterValue(n.name) + ",target.digest==" + quoteFilterValue(n.target.Digest.String())
		if o.Pin {
			f += ",labels." + quoteFilterValue(key) + "==" + quoteFilterValue(value)
		}
		args = append(args, f)
	}
	out, err := o.Exec(ctx, nil, o.Ctr, args...)
	if err != nil {
		return fmt.Errorf("list imported images: %w", err)
	}
	listed := map[string]bool{}
	for line := range strings.Lines(string(out)) {
		if l := strings.TrimSpace(line); l != "" {
			listed[l] = true
		}
	}
	var missing []string
	for _, n := range plan.names {
		if !listed[n.name] {
			missing = append(missing, n.name)
		}
	}
	if len(missing) > 0 {
		what := "missing or pointing at another manifest"
		if o.Pin {
			what = "missing, pointing at another manifest, or not pinned"
		}
		return fmt.Errorf("after import, containerd namespace %s has images %s: %s", o.Namespace, what, strings.Join(missing, ", "))
	}
	return nil
}

// quoteFilterValue 把值写成 containerd 过滤器语法里的双引号字符串。镜像名与 digest 都已校验过，只含
// 字母数字与 ./:@_-[]，不需要转义；这里仍按语法转义反斜杠与引号，免得以后传进别的值时出错。
func quoteFilterValue(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// criImageStatus 是 crictl inspecti -o json 输出里用到的部分。
type criImageStatus struct {
	Status *struct {
		RepoTags    []string `json:"repoTags"`
		RepoDigests []string `json:"repoDigests"`
		Pinned      bool     `json:"pinned"`
	} `json:"status"`
}

// verifyCRIImages 对每个名字跑 crictl inspecti：解析得到、repoDigests 含 <仓库>@<digest>、Pin 时 pinned 为真。
// CRI 的镜像缓存由 containerd 的事件异步更新，没对上的名字轮询重查，直到 VerifyTimeout。
func verifyCRIImages(ctx context.Context, plan *importPlan, o ImportOptions) error {
	endpoint := "unix://" + o.Address
	pending := slices.Clone(plan.names)
	reasons := map[string]string{}
	deadline := time.Now().Add(o.VerifyTimeout)
	for {
		var still []importName
		for _, n := range pending {
			reason := checkCRIImage(ctx, o, endpoint, n)
			if reason == "" {
				delete(reasons, n.name)
				continue
			}
			reasons[n.name] = reason
			still = append(still, n)
		}
		if len(still) == 0 {
			return nil
		}
		pending = still
		if !time.Now().Before(deadline) {
			msgs := make([]string, 0, len(pending))
			for _, n := range pending {
				msgs = append(msgs, n.name+": "+reasons[n.name])
			}
			return fmt.Errorf("after import, the CRI image service does not report these images as expected within %s: %s",
				o.VerifyTimeout, strings.Join(msgs, "; "))
		}
		t := time.NewTimer(o.pollInterval)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// checkCRIImage 返回空串表示通过，否则是没通过的原因。
func checkCRIImage(ctx context.Context, o ImportOptions, endpoint string, n importName) string {
	out, err := o.Exec(ctx, nil, o.Crictl, "--runtime-endpoint", endpoint, "--image-endpoint", endpoint,
		"--timeout", criCommandTimeout, "inspecti", "--quiet", "--output", "json", n.name)
	if err != nil {
		return "crictl inspecti failed: " + err.Error()
	}
	var st criImageStatus
	if err := json.Unmarshal(out, &st); err != nil {
		return "cannot parse crictl inspecti output: " + err.Error()
	}
	if st.Status == nil {
		return "crictl inspecti returned no image status"
	}
	want := n.repo + "@" + n.target.Digest.String()
	if !slices.Contains(st.Status.RepoDigests, want) {
		return fmt.Sprintf("repoDigests %v do not include %s", st.Status.RepoDigests, want)
	}
	if o.Pin && !st.Status.Pinned {
		return "not pinned"
	}
	return ""
}

// imagePlatformRE 是 <os>/<arch>[/<variant>]。
var imagePlatformRE = regexp.MustCompile(`^([a-z0-9_]+)/([a-z0-9_]+)(?:/([a-z0-9_]+))?$`)

func parseImagePlatform(s string) (ocispec.Platform, error) {
	m := imagePlatformRE.FindStringSubmatch(s)
	if m == nil {
		return ocispec.Platform{}, fmt.Errorf("invalid platform %q (want <os>/<arch>[/<variant>])", s)
	}
	return ocispec.Platform{OS: m[1], Architecture: m[2], Variant: m[3]}, nil
}

// samePlatform 比较操作系统、架构与变体；描述符没写变体时不比较变体（amd64 本来就没有变体）。
func sameImagePlatform(got, want ocispec.Platform) bool {
	if got.OS != want.OS || got.Architecture != want.Architecture {
		return false
	}
	return got.Variant == "" || want.Variant == "" || got.Variant == want.Variant
}

func formatImagePlatform(p ocispec.Platform) string {
	s := p.OS + "/" + p.Architecture
	if p.Variant != "" {
		s += "/" + p.Variant
	}
	return s
}

func imageCmdOutputSuffix(out []byte) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return ""
	}
	if len(s) > maxCommandStderr {
		s = "…" + s[len(s)-maxCommandStderr:]
	}
	return ": " + s
}

// execImageCommand 是 ImportOptions.Exec 的默认实现：用 os/exec 运行，标准输出保留到 maxCommandStdout，标准错误只留
// 末尾放进错误信息。
func execImageCommand(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	stdout := &imageCmdStdout{max: maxCommandStdout}
	stderr := &imageCmdStderr{max: maxCommandStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// 输入来自管道（不是文件）时，os/exec 用一个 goroutine 把它抄给子进程；子进程退出后最多再等这么久。
	cmd.WaitDelay = commandWaitDelay
	err := cmd.Run()
	if stdout.overflow {
		return nil, fmt.Errorf("%s: standard output exceeds %d bytes", name, maxCommandStdout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return stdout.Bytes(), fmt.Errorf("%s: %w", name, err)
	}
	return stdout.Bytes(), nil
}

// imageCmdStdout 保留写入的前 max 个字节，超出时记下溢出并丢弃其余部分（不让子进程因写失败而提前退出）。
type imageCmdStdout struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (b *imageCmdStdout) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); len(p) > room {
		b.overflow = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *imageCmdStdout) Bytes() []byte { return b.buf.Bytes() }

// imageCmdStderr 只保留写入内容的最后 max 个字节。
type imageCmdStderr struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *imageCmdStderr) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *imageCmdStderr) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// 镜像引用的语法取自 distribution/reference（containerd 的 reference/docker 是它的副本）。kubelet 把 Pod 里写的
// 镜像交给 CRI，containerd 的 CRI 先按 ParseDockerRef 规范化再查本地镜像；导入时起的名字必须正是规范化之后的
// 写法，否则 IfNotPresent 判断“不在本地”而去拉取（出口第 8 条）。这里只做规范化与校验，不引入那个模块。
var (
	// domainRE 是仓库域名：主机名（可多段）或方括号里的 IPv6 地址，可带端口。
	domainRE = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)*|\[[a-fA-F0-9:]+\])(?::[0-9]+)?$`)
	// pathComponentRE 是仓库路径的一段：小写字母数字，中间可有 .、_、__ 或连串的 -。
	pathComponentRE = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|[-]+)[a-z0-9]+)*$`)
	// imageTagRE 是标签。
	imageTagRE = regexp.MustCompile(`^[\w][\w.-]{0,127}$`)
)

const (
	// dockerDomain 是 CRI 规范化时补上的默认仓库；index.docker.io 也改写成它。
	dockerDomain       = "docker.io"
	legacyDockerDomain = "index.docker.io"
	// officialRepoPrefix 是 docker.io 上只有一段路径的镜像补上的前缀。
	officialRepoPrefix = "library/"
	// defaultImageTag 是既没有标签也没有 digest 时补上的标签。
	defaultImageTag = "latest"
	// maxRepositoryLength 是带域名的仓库名的长度上限（distribution/reference 的 NameTotalLengthMax）。
	maxRepositoryLength = 255
)

// ImageName 是按 CRI 的规则规范化之后的镜像引用。
type ImageName struct {
	// Repository 是带域名的仓库，如 registry.k8s.io/pause、docker.io/library/busybox。
	Repository string
	// Tag 是标签；只写了 digest 的引用为空。
	Tag string
	// Digest 是 digest；只写了标签的引用为空。
	Digest digest.Digest
}

// String 返回规范写法：<仓库>[:<标签>][@<digest>]。
func (n ImageName) String() string {
	s := n.Repository
	if n.Tag != "" {
		s += ":" + n.Tag
	}
	if n.Digest != "" {
		s += "@" + n.Digest.String()
	}
	return s
}

// CRIRef 返回 CRI 实际拿去查本地镜像的引用：带 digest 时只用 <仓库>@<digest>（标签被丢掉，与 containerd 的
// ParseDockerRef 一致），否则 <仓库>:<标签>。所以 Pod 写 name:tag@sha256:… 时，命中的是按 digest 起的名字。
func (n ImageName) CRIRef() string {
	if n.Digest != "" {
		return n.Repository + "@" + n.Digest.String()
	}
	return n.Repository + ":" + n.Tag
}

// NormalizeImageRef 按 CRI 的规则规范化一个镜像引用：没有域名的补 docker.io，docker.io 上只有一段路径的补
// library/，既没有标签也没有 digest 的补 latest；index.docker.io 改写成 docker.io。语法不合法时返回错误。
func NormalizeImageRef(s string) (ImageName, error) {
	if s == "" {
		return ImageName{}, errors.New("empty image reference")
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return ImageName{}, fmt.Errorf("image reference %q contains whitespace or control characters", s)
	}

	rest := s
	var n ImageName
	if i := strings.IndexByte(rest, '@'); i >= 0 {
		d, err := digest.Parse(rest[i+1:])
		if err != nil {
			return ImageName{}, fmt.Errorf("image reference %q: invalid digest: %w", s, err)
		}
		n.Digest = d
		rest = rest[:i]
	}
	if i := strings.LastIndexByte(rest, ':'); i > strings.LastIndexByte(rest, '/') {
		n.Tag = rest[i+1:]
		if !imageTagRE.MatchString(n.Tag) {
			return ImageName{}, fmt.Errorf("image reference %q: invalid tag %q", s, n.Tag)
		}
		rest = rest[:i]
	}

	domain, path := splitImageDomain(rest)
	if !domainRE.MatchString(domain) {
		return ImageName{}, fmt.Errorf("image reference %q: invalid registry host %q", s, domain)
	}
	for c := range strings.SplitSeq(path, "/") {
		if !pathComponentRE.MatchString(c) {
			return ImageName{}, fmt.Errorf("image reference %q: invalid repository path component %q "+
				"(lowercase letters, digits and . _ - separators only)", s, c)
		}
	}
	n.Repository = domain + "/" + path
	if len(n.Repository) > maxRepositoryLength {
		return ImageName{}, fmt.Errorf("image reference %q: repository name longer than %d characters", s, maxRepositoryLength)
	}
	if n.Tag == "" && n.Digest == "" {
		n.Tag = defaultImageTag
	}
	return n, nil
}

// splitImageDomain 拆出域名与路径，规则同 distribution/reference 的 splitDockerDomain：第一段含 . 或 :、
// 是 localhost、或含大写字母时才算域名，否则整串都是 docker.io 上的路径。
func splitImageDomain(name string) (domain, path string) {
	i := strings.IndexByte(name, '/')
	if i < 0 || (!strings.ContainsAny(name[:i], ".:") && name[:i] != "localhost" && strings.ToLower(name[:i]) == name[:i]) {
		domain, path = dockerDomain, name
	} else {
		domain, path = name[:i], name[i+1:]
	}
	if domain == legacyDockerDomain {
		domain = dockerDomain
	}
	if domain == dockerDomain && !strings.Contains(path, "/") {
		path = officialRepoPrefix + path
	}
	return domain, path
}
