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

// Package stage 把版本清单里的制品落到本机（实现规格 supplychain §10）：
//   - ExtractFiles：文件类制品（主机二进制、主机 agent、工具、安装程序、文档、许可证、chart）的各层解到目录；
//   - StageImages：把系统镜像包的整张图复制进本机的 OCI layout，供 hostops.ImportImages 以规范名导入并钉住；
//   - ExtractOSRepo：解开离线软件源并生成 dnf、apt 的源配置；
//   - VerifyGraph、ScanArchive：按 digest 深度核对一张图、在层的数据流里取指定文件的 digest（mirror verify 也用）。
//
// 制品一律按已验签版本清单里的 digest 寻址（RFC 0004 §5.5、§7.3）：清单由根公钥签名，制品的顶层 manifest
// 按 digest 取回，它引用的每一层也按 digest 核对，所以这里不再逐个制品验签，安全性来自 digest 链。层的内容
// 在落盘之前核对：边读边算 digest，读完才把临时目录换到目标位置，核对不过时目标位置什么都没有。
//
// 解开压缩层时防的是“签过名但内容有害”的层（发布工具的缺陷、或签名钥匙之外的环节出错）：
//   - 层的媒体类型与层数要与制品的种类配套（CheckLayers）；
//   - tar 只接受普通文件与目录；绝对路径、含 .. 或控制字符的路径、链接、设备、FIFO、稀疏文件一律拒绝；
//   - 每层要带 com.matrspace.file.uncompressed-size（解压后的字节数，签名覆盖），解压出的数据必须恰好
//     是这么多，写出的文件总量也不超过它；所有层合计不超过 Options.MaxTotalBytes；
//   - 文件权限只保留 0755 以内的位（不要 setuid、setgid、组与其他用户可写）。
package stage

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// AnnotationFileSHA256 是文件层上解压后文件内容的 SHA-256（十六进制，计划 §12.2.4 对 P2.11 的修订）。
// 有这项注解时解出的文件必须与它一致；主机 agent 的 SSH 引导用它与主机上的 sha256sum 比对。
const AnnotationFileSHA256 = "com.matrspace.file.sha256"

// 默认上限。
const (
	// DefaultMaxTotalBytes 是一次解出的数据合计的上限（离线软件源与主机二进制都在几百 MiB 量级）。
	DefaultMaxTotalBytes = 16 << 30
	// DefaultMaxEntries 是一个制品里 tar 条目数的上限。
	DefaultMaxEntries = 200000
	// maxLayers 是一个文件类制品的层数上限。
	maxLayers = 64
	// maxNameLen 是 tar 条目路径的长度上限。
	maxNameLen = 4096
)

var (
	// ErrMalformed 表示制品的形状不对：种类不能解成文件、媒体类型或 artifactType 与清单不符、层的类型或
	// 注解不对。
	ErrMalformed = errors.New("stage: malformed artifact")
	// ErrUnsafeEntry 表示 tar 里有不允许的条目（绝对路径、..、链接、设备、稀疏文件、重复的文件）。
	ErrUnsafeEntry = errors.New("stage: unsafe archive entry")
	// ErrSizeLimit 表示解出的数据超过（或不等于）签名覆盖的大小，或超过调用方的上限。
	ErrSizeLimit = errors.New("stage: size limit exceeded")
	// ErrContentMismatch 表示内容与 digest 或文件 SHA-256 注解对不上（被改过或被截断）。
	ErrContentMismatch = errors.New("stage: content does not match its digest")
	// ErrDestinationExists 表示目标目录已存在且不是空目录。
	ErrDestinationExists = errors.New("stage: destination exists and is not empty")
)

// Options 是解出制品的上限。
type Options struct {
	// MaxTotalBytes 是解出的数据合计的上限；0 取 DefaultMaxTotalBytes。
	MaxTotalBytes int64
	// MaxEntries 是 tar 条目数的上限；0 取 DefaultMaxEntries。
	MaxEntries int
}

func (o Options) withDefaults() Options {
	if o.MaxTotalBytes <= 0 {
		o.MaxTotalBytes = DefaultMaxTotalBytes
	}
	if o.MaxEntries <= 0 {
		o.MaxEntries = DefaultMaxEntries
	}
	return o
}

// File 是解出的一个普通文件。
type File struct {
	// Path 是相对目标目录的路径（/ 分隔）。
	Path string `json:"path"`
	// Mode 是权限位。
	Mode fs.FileMode `json:"mode"`
	Size int64       `json:"size"`
	// Digest 是文件内容的 sha256（主机 agent 的安装清单逐个登记，RFC 0004 §5.8）。
	Digest digest.Digest `json:"digest"`
	// Layer 是它所在层的 digest。
	Layer digest.Digest `json:"layer"`
}

// ExtractFiles 把文件类制品 a 的各层解到 dstDir（不存在或为空目录）。各层按媒体类型处理：
//   - 文件层（host.file.v1+gzip）：解压成 <标题>，权限取 com.matrspace.file.mode；
//   - 上游归档层（host.archive.v1.tar+gzip，如 containerd.tar.gz）：解到 <标题去掉 .tar.gz 或 .tgz>/ 下，
//     归档保持上游原样（digest 与上游的校验和一致），所以各自占一个子目录；
//   - 内容归档层（安装程序、文档、许可证、离线软件源）：按条目自己的路径解到 dstDir；
//   - Helm chart 层：原样写成 <chart 名>-<版本>.tgz（helm 直接安装它）。
//
// 先解到 dstDir 旁边的临时目录，全部层核对通过才改名成 dstDir；失败时 dstDir 保持原样。返回解出的普通
// 文件，按路径排序。
func ExtractFiles(ctx context.Context, ep oci.Endpoint, a manifest.Artifact, dstDir string) ([]File, error) {
	return Extract(ctx, ep, a, dstDir, Options{})
}

// Extract 同 ExtractFiles，带上限选项。
func Extract(ctx context.Context, ep oci.Endpoint, a manifest.Artifact, dstDir string, o Options) ([]File, error) {
	return extract(ctx, ep, a, dstDir, o, nil)
}

// extract 是 ExtractFiles 的实现。check 非空时在改名之前对临时目录里的结果做额外核对。
func extract(ctx context.Context, ep oci.Endpoint, a manifest.Artifact, dstDir string, o Options, check func([]File) error) ([]File, error) {
	if !HoldsFiles(a.Kind) {
		return nil, fmt.Errorf("%w: a %s artifact holds no files (images are staged with StageImages)", ErrMalformed, a.Kind)
	}
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		return nil, err
	}
	om, err := fetchArtifactManifest(ctx, repo, a)
	if err != nil {
		return nil, err
	}
	if err := CheckLayers(a, om.Layers); err != nil {
		return nil, err
	}
	tmp, commit, err := prepareDestination(dstDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	x := &extractor{root: tmp, o: o.withDefaults(), f: repo}
	for _, l := range om.Layers {
		if err := x.layer(ctx, om, l); err != nil {
			return nil, fmt.Errorf("stage: %s layer %s: %w", a.Name, l.Digest, err)
		}
	}
	sort.Slice(x.files, func(i, j int) bool { return x.files[i].Path < x.files[j].Path })
	if check != nil {
		if err := check(x.files); err != nil {
			return nil, err
		}
	}
	if err := commit(); err != nil {
		return nil, err
	}
	return x.files, nil
}

// layerRule 是一种文件类制品允许的层。
type layerRule struct {
	mediaTypes []string
	// max 是层数上限；0 表示只受 maxLayers 限制。
	max int
}

// kindLayers 是各种文件类制品允许的层（实现规格 supplychain §4.1）。层的媒体类型决定它怎么解（单个文件、
// 解到子目录的上游归档、按条目路径解到目录根上的内容归档、原样写出的 chart），所以必须与制品的种类配套：
// 否则一个主机二进制制品可以夹带一个离线软件源层或安装程序层、按条目路径解到目录的根上，一个离线软件源也
// 可以多带几层文件，与 mirror verify 只认一层的核对结果对不上。离线软件源与 chart 只能有一层：元数据的
// 核对、chart 的文件名都以“只有这一层”为前提。
var kindLayers = map[string]layerRule{
	manifest.KindHostBinaries: {mediaTypes: []string{oci.MediaTypeHostFileGzip, oci.MediaTypeHostArchive}},
	manifest.KindHostAgent:    {mediaTypes: []string{oci.MediaTypeHostFileGzip, oci.MediaTypeHostArchive}},
	manifest.KindTool:         {mediaTypes: []string{oci.MediaTypeHostFileGzip, oci.MediaTypeHostArchive}},
	manifest.KindInstaller:    {mediaTypes: []string{oci.MediaTypeInstallerLayer}},
	manifest.KindDocs:         {mediaTypes: []string{oci.MediaTypeDocsLayer}},
	manifest.KindLicenses:     {mediaTypes: []string{oci.MediaTypeLicensesLayer}},
	manifest.KindOSRepo:       {mediaTypes: []string{oci.MediaTypeOSRepoLayer}, max: 1},
	manifest.KindChart:        {mediaTypes: []string{oci.MediaTypeHelmChart}, max: 1},
}

// HoldsFiles 判断种类为 kind 的制品是不是文件类制品（用 ExtractFiles 解出；镜像、系统镜像包、扩展不是）。
func HoldsFiles(kind string) bool {
	_, ok := kindLayers[kind]
	return ok
}

// CheckLayers 核对文件类制品 a 的层与它的种类配套：每层的媒体类型是这种制品允许的，层数在上限之内。
// stage 解出之前、mirror verify 核对时都用它，核对通过的制品在主机上同样能解出。
func CheckLayers(a manifest.Artifact, layers []ocispec.Descriptor) error {
	rule, ok := kindLayers[a.Kind]
	if !ok {
		return fmt.Errorf("%w: a %s artifact holds no files", ErrMalformed, a.Kind)
	}
	limit := rule.max
	if limit == 0 {
		limit = maxLayers
	}
	if len(layers) == 0 || len(layers) > limit {
		return fmt.Errorf("%w: %s has %d layers, a %s has 1 to %d", ErrMalformed, a.Name, len(layers), a.Kind, limit)
	}
	for _, l := range layers {
		if !slices.Contains(rule.mediaTypes, l.MediaType) {
			return fmt.Errorf("%w: %s has a %q layer; a %s only has %s layers", ErrMalformed, a.Name, l.MediaType, a.Kind, strings.Join(rule.mediaTypes, ", "))
		}
	}
	return nil
}

// fetchArtifactManifest 按清单里的描述符取回制品的顶层 manifest（oras-go 核对 digest 与大小），核对媒体类型
// 与 artifactType。
func fetchArtifactManifest(ctx context.Context, f content.Fetcher, a manifest.Artifact) (ocispec.Manifest, error) {
	var om ocispec.Manifest
	if a.MediaType != ocispec.MediaTypeImageManifest {
		return om, fmt.Errorf("%w: %s is a %s, not an image manifest", ErrMalformed, a.Name, a.MediaType)
	}
	if _, err := oci.FetchJSON(ctx, f, a.Descriptor(), &om); err != nil {
		return om, fetchErr(a.Name, err, oci.IsLocal(f))
	}
	if om.MediaType != ocispec.MediaTypeImageManifest {
		return om, fmt.Errorf("%w: %s declares media type %q", ErrMalformed, a.Name, om.MediaType)
	}
	at := om.ArtifactType
	if at == "" {
		at = om.Config.MediaType
	}
	if a.ArtifactType != "" && at != a.ArtifactType {
		return om, fmt.Errorf("%w: %s has artifactType %q, the manifest lists %q", ErrMalformed, a.Name, at, a.ArtifactType)
	}
	return om, nil
}

// fetchErr 给取内容的错误分类：内容与描述符对不上算 ErrContentMismatch，本地 layout 里读到的比描述符短
// 也算（文件被截断，重试不会好）；其余原样返回。
func fetchErr(what string, err error, local bool) error {
	if errors.Is(err, content.ErrMismatchedDigest) || errors.Is(err, content.ErrTrailingData) ||
		errors.Is(err, content.ErrInvalidDescriptorSize) || (local && errors.Is(err, io.ErrUnexpectedEOF)) {
		return fmt.Errorf("%w: %s: %w", ErrContentMismatch, what, err)
	}
	return fmt.Errorf("stage: fetch %s: %w", what, err)
}

// prepareDestination 在 dstDir 旁边建临时目录，返回它与把它换到 dstDir 的函数。dstDir 可以不存在，或是
// 空目录（rename 可以替换空目录），别的情况拒绝：不覆盖已有内容。
func prepareDestination(dstDir string) (string, func() error, error) {
	if dstDir == "" {
		return "", nil, errors.New("stage: empty destination")
	}
	dstDir = filepath.Clean(dstDir)
	fi, err := os.Lstat(dstDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", nil, fmt.Errorf("stage: destination: %w", err)
	case !fi.IsDir():
		return "", nil, fmt.Errorf("%w: %s is not a directory", ErrDestinationExists, dstDir)
	default:
		entries, err := os.ReadDir(dstDir)
		if err != nil {
			return "", nil, fmt.Errorf("stage: destination: %w", err)
		}
		if len(entries) > 0 {
			return "", nil, fmt.Errorf("%w: %s", ErrDestinationExists, dstDir)
		}
	}
	parent := filepath.Dir(dstDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", nil, fmt.Errorf("stage: destination: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(dstDir)+".tmp-")
	if err != nil {
		return "", nil, fmt.Errorf("stage: destination: %w", err)
	}
	commit := func() error {
		if err := os.Chmod(tmp, 0o755); err != nil {
			return fmt.Errorf("stage: destination: %w", err)
		}
		// 目标是空目录时先删掉它：Linux 的 rename 能替换空目录，macOS 不能。os.Remove 只删空目录，
		// 其间有人往里写了东西时失败，不会丢内容。
		if err := os.Remove(dstDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s: %w", ErrDestinationExists, dstDir, err)
		}
		if err := os.Rename(tmp, dstDir); err != nil {
			return fmt.Errorf("stage: move into place: %w", err)
		}
		syncDir(parent)
		return nil
	}
	return tmp, commit, nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

type extractor struct {
	root  string
	o     Options
	f     content.Fetcher
	total int64
	files []File
	n     int
	// noSync 跳过逐个文件的 fsync（只给模糊测试用：macOS 的 fsync 很慢）。
	noSync bool
}

var (
	titleRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	chartNameRE  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	chartVerRE   = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)
	sha256HexRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	archiveTitle = regexp.MustCompile(`^(.+)\.(tar\.gz|tgz)$`)
)

func (x *extractor) layer(ctx context.Context, om ocispec.Manifest, l ocispec.Descriptor) error {
	if l.Digest.Algorithm() != digest.SHA256 || l.Digest.Validate() != nil || l.Size < 0 {
		return fmt.Errorf("%w: layer descriptor %s", ErrMalformed, l.Digest)
	}
	title := l.Annotations[ocispec.AnnotationTitle]
	switch l.MediaType {
	case oci.MediaTypeHostFileGzip:
		if !titleRE.MatchString(title) {
			return fmt.Errorf("%w: file layer title %q", ErrMalformed, title)
		}
		return x.fileLayer(ctx, l, title)
	case oci.MediaTypeHostArchive:
		sub := archiveTitle.FindStringSubmatch(title)
		if sub == nil || !titleRE.MatchString(sub[1]) {
			return fmt.Errorf("%w: archive layer title %q (want <name>.tar.gz or <name>.tgz)", ErrMalformed, title)
		}
		return x.archiveLayer(ctx, l, sub[1])
	case oci.MediaTypeInstallerLayer, oci.MediaTypeDocsLayer, oci.MediaTypeLicensesLayer, oci.MediaTypeOSRepoLayer:
		return x.archiveLayer(ctx, l, "")
	case oci.MediaTypeHelmChart:
		return x.chartLayer(ctx, om, l)
	}
	return fmt.Errorf("%w: layer media type %q cannot be extracted", ErrMalformed, l.MediaType)
}

// uncompressedSize 读层的解压后大小注解，并计入合计的上限。
func (x *extractor) uncompressedSize(l ocispec.Descriptor) (int64, error) {
	s, ok := l.Annotations[oci.AnnotationUncompressedSize]
	if !ok {
		return 0, fmt.Errorf("%w: layer lacks %s", ErrMalformed, oci.AnnotationUncompressedSize)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: %s=%q", ErrMalformed, oci.AnnotationUncompressedSize, s)
	}
	return n, x.reserve(n)
}

func (x *extractor) reserve(n int64) error {
	if n > x.o.MaxTotalBytes-x.total {
		return fmt.Errorf("%w: %d more bytes would exceed the %d-byte limit", ErrSizeLimit, n, x.o.MaxTotalBytes)
	}
	x.total += n
	return nil
}

// layerStream 打开一层：边读边核对 digest 与大小，解 gzip，解出的数据必须恰好 size 字节。用完调用
// finish：读完剩余的数据（解压后与压缩前各自读到底），再核对 gzip 校验与 digest。
type layerStream struct {
	rc   io.ReadCloser
	vr   *content.VerifyReader
	gz   *gzip.Reader
	data *countingReader
	desc ocispec.Descriptor
	f    content.Fetcher
}

func openLayer(ctx context.Context, f content.Fetcher, l ocispec.Descriptor, size int64) (*layerStream, error) {
	rc, err := f.Fetch(ctx, l)
	if err != nil {
		return nil, fetchErr("layer "+l.Digest.String(), err, oci.IsLocal(f))
	}
	s := &layerStream{rc: rc, vr: content.NewVerifyReader(rc, l), desc: l, f: f}
	gz, err := gzip.NewReader(s.vr)
	if err != nil {
		_ = rc.Close()
		return nil, s.corrupt(err)
	}
	s.gz = gz
	s.data = &countingReader{r: io.LimitReader(gz, size+1), limit: size}
	return s, nil
}

// corrupt 给读层时出的错分类。gzip、tar 的格式错误、超出大小、不安全的条目，都可能只是内容被改过的表象，
// 所以先把压缩前的数据读完核对 digest：对不上报 ErrContentMismatch；对得上才说明签过名的层本身有问题，
// 原样报 ErrSizeLimit、ErrUnsafeEntry，别的格式错误报 ErrMalformed。写本地文件的错误（磁盘满、权限）
// 与读的过程中的传输错误原样返回。
func (s *layerStream) corrupt(err error) error {
	if e := fetchErr("layer "+s.desc.Digest.String(), err, oci.IsLocal(s.f)); errors.Is(e, ErrContentMismatch) {
		return e
	}
	var pe *fs.PathError
	if errors.As(err, &pe) && !errors.Is(err, ErrUnsafeEntry) {
		return err
	}
	if _, derr := io.Copy(io.Discard, s.vr); derr != nil {
		if e := fetchErr("layer "+s.desc.Digest.String(), derr, oci.IsLocal(s.f)); errors.Is(e, ErrContentMismatch) {
			return e
		}
		return fmt.Errorf("stage: read layer %s: %w (while handling: %w)", s.desc.Digest, derr, err)
	}
	if verr := s.vr.Verify(); verr != nil {
		return fetchErr("layer "+s.desc.Digest.String(), verr, true)
	}
	if errors.Is(err, ErrSizeLimit) || errors.Is(err, ErrUnsafeEntry) || errors.Is(err, ErrContentMismatch) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrMalformed, err)
}

func (s *layerStream) finish() error {
	if _, err := io.Copy(io.Discard, s.data); err != nil {
		return s.corrupt(err)
	}
	if s.data.n != s.data.limit {
		return s.corrupt(fmt.Errorf("%w: layer decompresses to %d bytes, the annotation says %d", ErrSizeLimit, s.data.n, s.data.limit))
	}
	if _, err := io.Copy(io.Discard, s.vr); err != nil {
		return s.corrupt(err)
	}
	if err := s.vr.Verify(); err != nil {
		return fetchErr("layer "+s.desc.Digest.String(), err, true)
	}
	return nil
}

func (s *layerStream) close() { _ = s.rc.Close() }

// countingReader 数读出的字节，超过 limit 时报 ErrSizeLimit（底层是 LimitReader(limit+1)，最多多读 1 字节）。
type countingReader struct {
	r     io.Reader
	n     int64
	limit int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		return n, fmt.Errorf("%w: layer decompresses to more than the %d bytes its annotation says", ErrSizeLimit, c.limit)
	}
	return n, err
}

// fileMode 读文件层的权限注解（八进制），只保留 0755 以内的位；没有时取 0644。
func fileMode(l ocispec.Descriptor) (fs.FileMode, error) {
	s, ok := l.Annotations[oci.AnnotationFileMode]
	if !ok {
		return 0o644, nil
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v > 0o777 {
		return 0, fmt.Errorf("%w: %s=%q", ErrMalformed, oci.AnnotationFileMode, s)
	}
	return sanitizeMode(fs.FileMode(v)), nil
}

func sanitizeMode(m fs.FileMode) fs.FileMode {
	m &= 0o755
	if m == 0 {
		return 0o644
	}
	return m
}

func (x *extractor) fileLayer(ctx context.Context, l ocispec.Descriptor, title string) error {
	size, err := x.uncompressedSize(l)
	if err != nil {
		return err
	}
	mode, err := fileMode(l)
	if err != nil {
		return err
	}
	want, err := fileSHA256(l)
	if err != nil {
		return err
	}
	s, err := openLayer(ctx, x.f, l, size)
	if err != nil {
		return err
	}
	defer s.close()
	f, err := x.writeFile(title, mode, s.data, l.Digest)
	if err != nil {
		return s.corrupt(err)
	}
	if err := s.finish(); err != nil {
		return err
	}
	if want != "" && f.Digest != want {
		return fmt.Errorf("%w: %s is %s, the layer annotation says %s", ErrContentMismatch, title, f.Digest, want)
	}
	return nil
}

func fileSHA256(l ocispec.Descriptor) (digest.Digest, error) {
	s, ok := l.Annotations[AnnotationFileSHA256]
	if !ok {
		return "", nil
	}
	if !sha256HexRE.MatchString(s) {
		return "", fmt.Errorf("%w: %s=%q", ErrMalformed, AnnotationFileSHA256, s)
	}
	return digest.NewDigestFromEncoded(digest.SHA256, s), nil
}

func (x *extractor) archiveLayer(ctx context.Context, l ocispec.Descriptor, sub string) error {
	size, err := x.uncompressedSize(l)
	if err != nil {
		return err
	}
	s, err := openLayer(ctx, x.f, l, size)
	if err != nil {
		return err
	}
	defer s.close()
	if err := x.untar(s.data, sub, size, l.Digest); err != nil {
		return s.corrupt(err)
	}
	return s.finish()
}

// untar 把 tar 数据流 r 解到 x.root（sub 非空时解到 x.root/sub 下）。写出的文件合计不超过 budget：tar 的
// 稀疏文件可以用很少的数据声明很大的文件。
func (x *extractor) untar(r io.Reader, sub string, budget int64, layer digest.Digest) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		x.n++
		if x.n > x.o.MaxEntries {
			return fmt.Errorf("%w: more than %d archive entries", ErrSizeLimit, x.o.MaxEntries)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			// PAX 全局头只有键值，没有文件（git archive 会写一个）。
			continue
		}
		rel, err := entryPath(hdr)
		if err != nil {
			return err
		}
		name := path.Join(sub, rel)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if name == "" {
				continue
			}
			if err := os.MkdirAll(filepath.Join(x.root, filepath.FromSlash(name)), 0o755); err != nil {
				return fmt.Errorf("%w: directory %q: %w", ErrUnsafeEntry, hdr.Name, err)
			}
		case tar.TypeReg:
			if rel == "" {
				return fmt.Errorf("%w: file entry %q has no name", ErrUnsafeEntry, hdr.Name)
			}
			if hdr.Size > budget {
				return fmt.Errorf("%w: %q is %d bytes, more than the layer holds", ErrSizeLimit, hdr.Name, hdr.Size)
			}
			budget -= hdr.Size
			if _, err := x.writeFile(name, sanitizeMode(fs.FileMode(hdr.Mode)), &exactReader{r: tr, n: hdr.Size}, layer); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: %q has type %q; only regular files and directories are allowed", ErrUnsafeEntry, hdr.Name, hdr.Typeflag)
		}
	}
}

// exactReader 读 tar 条目的数据，只到 n 字节。
type exactReader struct {
	r io.Reader
	n int64
}

func (e *exactReader) Read(p []byte) (int, error) {
	if e.n <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > e.n {
		p = p[:e.n]
	}
	n, err := e.r.Read(p)
	e.n -= int64(n)
	if errors.Is(err, io.EOF) && e.n > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// entryPath 检查 tar 条目的路径并返回规整后的相对路径（/ 分隔，去掉开头的 ./）；"" 表示归档的根。绝对路径、
// 含 .. 的路径、反斜杠与控制字符一律拒绝。
func entryPath(hdr *tar.Header) (string, error) {
	for k := range hdr.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return "", fmt.Errorf("%w: %q is a sparse file", ErrUnsafeEntry, hdr.Name)
		}
	}
	n := hdr.Name
	// 控制字符（换行、NUL、DEL 等）不会出现在正常的文件名里，却能把路径写进配置文件、校验和清单、日志时
	// 拆成多行（离线软件源的组件名就取自条目路径）。
	if n == "" || len(n) > maxNameLen || strings.ContainsFunc(n, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) ||
		strings.HasPrefix(n, "/") {
		return "", fmt.Errorf("%w: path %q", ErrUnsafeEntry, n)
	}
	for seg := range strings.SplitSeq(n, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path %q leaves the archive", ErrUnsafeEntry, n)
		}
	}
	c := path.Clean(n)
	if c == "." {
		return "", nil
	}
	if !filepath.IsLocal(filepath.FromSlash(c)) {
		return "", fmt.Errorf("%w: path %q", ErrUnsafeEntry, n)
	}
	return c, nil
}

// writeFile 在临时目录里新建文件 name（不覆盖已有的），写入 r 的全部数据并 fsync，返回它的记录。
func (x *extractor) writeFile(name string, mode fs.FileMode, r io.Reader, layer digest.Digest) (File, error) {
	p := filepath.Join(x.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return File{}, fmt.Errorf("%w: %q: %w", ErrUnsafeEntry, name, err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return File{}, fmt.Errorf("%w: %q appears twice", ErrUnsafeEntry, name)
		}
		return File{}, fmt.Errorf("%w: %q: %w", ErrUnsafeEntry, name, err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err == nil && !x.noSync {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return File{}, err
	}
	if err := os.Chmod(p, mode); err != nil {
		return File{}, err
	}
	rec := File{Path: name, Mode: mode, Size: n, Digest: digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(h.Sum(nil))), Layer: layer}
	x.files = append(x.files, rec)
	return rec, nil
}

// chartLayer 把 Helm chart 层原样写成 <名>-<版本>.tgz，名字与版本取自 chart 的 config。
func (x *extractor) chartLayer(ctx context.Context, om ocispec.Manifest, l ocispec.Descriptor) error {
	if om.Config.MediaType != oci.MediaTypeHelmConfig {
		return fmt.Errorf("%w: a chart layer needs a Helm config, got %q", ErrMalformed, om.Config.MediaType)
	}
	var cfg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if _, err := oci.FetchJSON(ctx, x.f, om.Config, &cfg); err != nil {
		return fetchErr("chart config", err, oci.IsLocal(x.f))
	}
	if !chartNameRE.MatchString(cfg.Name) || !chartVerRE.MatchString(cfg.Version) {
		return fmt.Errorf("%w: chart name %q or version %q", ErrMalformed, cfg.Name, cfg.Version)
	}
	if err := x.reserve(l.Size); err != nil {
		return err
	}
	rc, err := x.f.Fetch(ctx, l)
	if err != nil {
		return fetchErr("chart layer", err, oci.IsLocal(x.f))
	}
	defer rc.Close()
	vr := content.NewVerifyReader(rc, l)
	if _, err := x.writeFile(cfg.Name+"-"+cfg.Version+".tgz", 0o644, vr, l.Digest); err != nil {
		return fetchErr("chart layer", err, oci.IsLocal(x.f))
	}
	if err := vr.Verify(); err != nil {
		return fetchErr("chart layer", err, true)
	}
	return nil
}

// ReadFile 把文件类制品 a 里标题为 name 的文件层解压到内存（例如 SSH 引导要上传的主机 agent，lc §8.7；
// 包里的 bin/matrctl 与 tool/matrctl 的比对）。解压后超过 maxBytes 时拒绝。maxBytes 必须为正：文件整个读进
// 内存，不能像解到磁盘时那样退回 DefaultMaxTotalBytes（16 GiB），调用方按用途给上限（如 SSH 引导的 200 MiB）。
func ReadFile(ctx context.Context, ep oci.Endpoint, a manifest.Artifact, name string, maxBytes int64) ([]byte, File, error) {
	if maxBytes <= 0 {
		return nil, File{}, fmt.Errorf("stage: ReadFile needs a positive size limit, got %d", maxBytes)
	}
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		return nil, File{}, err
	}
	om, err := fetchArtifactManifest(ctx, repo, a)
	if err != nil {
		return nil, File{}, err
	}
	if err := CheckLayers(a, om.Layers); err != nil {
		return nil, File{}, err
	}
	for _, l := range om.Layers {
		if l.MediaType != oci.MediaTypeHostFileGzip || l.Annotations[ocispec.AnnotationTitle] != name {
			continue
		}
		x := &extractor{o: Options{MaxTotalBytes: maxBytes}.withDefaults(), f: repo}
		size, err := x.uncompressedSize(l)
		if err != nil {
			return nil, File{}, err
		}
		want, err := fileSHA256(l)
		if err != nil {
			return nil, File{}, err
		}
		mode, err := fileMode(l)
		if err != nil {
			return nil, File{}, err
		}
		s, err := openLayer(ctx, repo, l, size)
		if err != nil {
			return nil, File{}, err
		}
		defer s.close()
		data, err := io.ReadAll(s.data)
		if err != nil {
			return nil, File{}, s.corrupt(err)
		}
		if err := s.finish(); err != nil {
			return nil, File{}, err
		}
		f := File{Path: name, Mode: mode, Size: int64(len(data)), Digest: digest.FromBytes(data), Layer: l.Digest}
		if want != "" && f.Digest != want {
			return nil, File{}, fmt.Errorf("%w: %s is %s, the layer annotation says %s", ErrContentMismatch, name, f.Digest, want)
		}
		return data, f, nil
	}
	return nil, File{}, fmt.Errorf("%w: %s has no file layer %q", ErrMalformed, a.Name, name)
}
