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

package stage

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// ErrOSRepoMetadataMismatch 表示离线软件源里的元数据文件与签名的版本清单对不上（或缺失）。
var ErrOSRepoMetadataMismatch = errors.New("stage: osrepo metadata does not match the release manifest")

// RepoID 是离线软件源在 dnf 里的仓库标识。
const RepoID = "matrspace-osrepo"

var (
	// repoDirRE 限制写进源配置的目录：绝对路径，没有空白与 dnf、apt 配置里有含义的字符。
	repoDirRE = regexp.MustCompile(`^/[A-Za-z0-9._/+-]+$`)
	// debSuiteNameRE 与 debComponentRE 限制写进 apt 源列表行的 suite 与组件名。它们取自签名内容里的路径
	// （dists/<suite>/InRelease、dists/<suite>/<组件>/binary-<架构>/Packages*），路径本身只排除了 NUL、
	// 反斜杠与控制字符，空格或 [ ] 会让一行变成别的意思（多出一个组件、多出一段选项），所以按 Debian 的
	// 习惯写法收紧：小写字母数字开头，之后是小写字母数字与 . + _ -（suite 与清单校验一致，只有 . -）。
	debSuiteNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	debComponentRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.+_-]*$`)
	// variantRE 限制写进 dnf 仓库名的变体（与清单校验一致）。
	variantRE = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)
)

// DebSuite 是 deb 源里的一个 suite 与它带的组件。
type DebSuite struct {
	Suite      string
	Components []string
}

// OSRepo 是解到本机的离线软件源。
type OSRepo struct {
	// Name 是制品名，如 osrepo/rocky9.7。
	Name string
	// Variant 是 <发行版><版本>，如 rocky9.7。
	Variant string
	// Dir 是解出的目录（绝对路径）。
	Dir           string
	Distro        string
	VersionID     string
	Format        string
	VendorKeyring string
	// Arch 是 deb 的架构名（amd64），从包的架构来。
	Arch string
	// Suites 只用于 deb：从签名的元数据路径 dists/<suite>/InRelease 得到 suite，从解出的
	// dists/<suite>/<组件>/binary-<架构>/Packages* 得到组件。
	Suites []DebSuite
	Files  []File
}

// ExtractOSRepo 把版本清单 m 里名为 name 的离线软件源解到 dstDir（实现规格 supplychain §9.4、§10），并在
// 换到 dstDir 之前核对每个元数据文件（rpm：repodata/repomd.xml；deb：dists/<suite>/InRelease）与清单里的
// digest 一致：元数据由厂商签名链覆盖各个包（gpgcheck=1、signed-by），它的 digest 又在根签名的清单里，
// 两段签名由此接上（决定 K-102）。在主机上按 O-03、O-04 安装（hostops.Remediate）是 C 线的事；源配置
// 由 RepoConfig 生成。
func ExtractOSRepo(ctx context.Context, ep oci.Endpoint, m *manifest.Manifest, name, dstDir string) (*OSRepo, error) {
	a, ok := m.FindArtifact(name)
	if !ok {
		return nil, fmt.Errorf("%w: no artifact %q in the release manifest", ErrMalformed, name)
	}
	if a.Kind != manifest.KindOSRepo || a.OSRepo == nil {
		return nil, fmt.Errorf("%w: %s is not an osrepo artifact", ErrMalformed, name)
	}
	pkg, ok := m.FindPackage(a.Package)
	if !ok {
		return nil, fmt.Errorf("%w: %s belongs to unknown package %q", ErrMalformed, name, a.Package)
	}
	abs, err := filepath.Abs(dstDir)
	if err != nil {
		return nil, fmt.Errorf("stage: %w", err)
	}
	r := &OSRepo{Name: a.Name, Variant: pkg.Variant, Dir: abs, Distro: a.OSRepo.Distro, VersionID: a.OSRepo.VersionID,
		Format: a.OSRepo.Format, VendorKeyring: a.OSRepo.VendorKeyring, Arch: pkg.Arch}
	files, err := extract(ctx, ep, *a, abs, Options{}, func(files []File) error {
		byPath := map[string]digest.Digest{}
		for _, f := range files {
			byPath[f.Path] = f.Digest
		}
		if err := checkMetadata(a, byPath); err != nil {
			return err
		}
		if r.Format == manifest.FormatDeb {
			suites, err := debSuites(a.OSRepo.Metadata, files, r.Arch)
			if err != nil {
				return err
			}
			r.Suites = suites
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	r.Files = files
	return r, nil
}

// checkMetadata 核对元数据文件的 digest。got 按层内路径索引。
func checkMetadata(a *manifest.Artifact, got map[string]digest.Digest) error {
	for _, md := range a.OSRepo.Metadata {
		d, ok := got[md.Path]
		switch {
		case !ok:
			return fmt.Errorf("%w: %s has no %s", ErrOSRepoMetadataMismatch, a.Name, md.Path)
		case d != md.Digest:
			return fmt.Errorf("%w: %s %s is %s, the release manifest says %s", ErrOSRepoMetadataMismatch, a.Name, md.Path, d, md.Digest)
		}
	}
	return nil
}

// debSuites 从元数据路径 dists/<suite>/InRelease 得到 suite，从解出的 dists/<suite>/<组件>/binary-<架构>/
// Packages* 得到组件。suite 或组件名不能安全地写进 apt 源列表行时拒绝整个软件源（ErrMalformed）：它们来自
// 签名的内容，但 stage 不信任签过名的内容一定无害。
func debSuites(metadata []manifest.FileDigest, files []File, arch string) ([]DebSuite, error) {
	var out []DebSuite
	for _, md := range metadata {
		rest, ok := strings.CutPrefix(md.Path, "dists/")
		suite, ok2 := strings.CutSuffix(rest, "/InRelease")
		if !ok || !ok2 || !debSuiteNameRE.MatchString(suite) {
			return nil, fmt.Errorf("%w: deb metadata %q is not dists/<suite>/InRelease with a plain suite name", ErrMalformed, md.Path)
		}
		comps := map[string]bool{}
		for _, f := range files {
			rest, ok := strings.CutPrefix(f.Path, "dists/"+suite+"/")
			if !ok {
				continue
			}
			parts := strings.Split(rest, "/")
			if len(parts) == 3 && parts[1] == "binary-"+arch && strings.HasPrefix(parts[2], "Packages") {
				if !debComponentRE.MatchString(parts[0]) {
					return nil, fmt.Errorf("%w: component %q of suite %s cannot be written into an apt source", ErrMalformed, parts[0], suite)
				}
				comps[parts[0]] = true
			}
		}
		if len(comps) == 0 {
			return nil, fmt.Errorf("%w: suite %s has no binary-%s package index", ErrOSRepoMetadataMismatch, suite, arch)
		}
		s := DebSuite{Suite: suite}
		for c := range comps {
			s.Components = append(s.Components, c)
		}
		sort.Strings(s.Components)
		out = append(out, s)
	}
	return out, nil
}

// RepoConfig 生成主机上用这个离线软件源的配置（实现规格 supplychain §9.4）：
//   - rpm：dnf 的 .repo 内容，仓库 matrspace-osrepo 默认不启用（安装时 --disablerepo='*' --enablerepo=…），
//     gpgcheck=1，用主机上的厂商公钥；
//   - deb：apt 的源列表，每个 suite 一行，signed-by 主机上的厂商密钥环，check-valid-until=no（快照里的
//     InRelease 会过期，签名照样核对）。
//
// 从不写 trusted=yes：离线软件源强制开启包签名校验（总体设计 4.10；RFC 0004 §6.2 O-04）。写进配置的每个
// 值（目录、密钥路径、变体、suite、组件）都先按白名单核对，调用方自己拼的 OSRepo 也不能借换行、空格或
// [ ] 多写一行或一段选项。
func (r *OSRepo) RepoConfig() ([]byte, error) {
	if !repoDirRE.MatchString(r.Dir) || path.Clean(r.Dir) != r.Dir {
		return nil, fmt.Errorf("stage: repository directory %q cannot be written into a source configuration", r.Dir)
	}
	if !repoDirRE.MatchString(r.VendorKeyring) || path.Clean(r.VendorKeyring) != r.VendorKeyring {
		return nil, fmt.Errorf("stage: vendor keyring %q cannot be written into a source configuration", r.VendorKeyring)
	}
	var b strings.Builder
	switch r.Format {
	case manifest.FormatRPM:
		if !variantRE.MatchString(r.Variant) {
			return nil, fmt.Errorf("stage: variant %q cannot be written into a source configuration", r.Variant)
		}
		fmt.Fprintf(&b, "[%s]\nname=MatrSpace offline repository %s\nbaseurl=file://%s\nenabled=0\ngpgcheck=1\nrepo_gpgcheck=0\ngpgkey=file://%s\n",
			RepoID, r.Variant, r.Dir, r.VendorKeyring)
	case manifest.FormatDeb:
		if len(r.Suites) == 0 {
			return nil, fmt.Errorf("stage: %s has no suites", r.Name)
		}
		for _, s := range r.Suites {
			if !debSuiteNameRE.MatchString(s.Suite) || len(s.Components) == 0 {
				return nil, fmt.Errorf("stage: suite %q (%d components) cannot be written into an apt source", s.Suite, len(s.Components))
			}
			for _, c := range s.Components {
				if !debComponentRE.MatchString(c) {
					return nil, fmt.Errorf("stage: component %q of suite %s cannot be written into an apt source", c, s.Suite)
				}
			}
			fmt.Fprintf(&b, "deb [signed-by=%s check-valid-until=no] file:%s %s %s\n", r.VendorKeyring, r.Dir, s.Suite, strings.Join(s.Components, " "))
		}
	default:
		return nil, fmt.Errorf("stage: unknown repository format %q", r.Format)
	}
	return []byte(b.String()), nil
}

// ScanArchive 读一个 tar+gzip 层（不落盘），返回其中路径在 want 里的普通文件的 sha256，同时核对层的 digest
// 与解压后大小注解。mirror verify 用它证明离线软件源的元数据与签名的清单一致。want 里的路径用层内的相对
// 路径（如 repodata/repomd.xml）；层里写成 ./repodata/repomd.xml 也算同一个。
func ScanArchive(ctx context.Context, f content.Fetcher, l ocispec.Descriptor, want []string) (map[string]digest.Digest, error) {
	x := &extractor{o: Options{}.withDefaults(), f: f}
	size, err := x.uncompressedSize(l)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, w := range want {
		wanted[w] = true
	}
	s, err := openLayer(ctx, f, l, size)
	if err != nil {
		return nil, err
	}
	defer s.close()
	out := map[string]digest.Digest{}
	tr := tar.NewReader(s.data)
	entries := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, s.corrupt(err)
		}
		entries++
		if entries > x.o.MaxEntries {
			return nil, s.corrupt(fmt.Errorf("%w: more than %d archive entries", ErrSizeLimit, x.o.MaxEntries))
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := entryPath(hdr)
		if err != nil {
			return nil, s.corrupt(err)
		}
		if hdr.Typeflag != tar.TypeReg || !wanted[name] {
			continue
		}
		if _, dup := out[name]; dup {
			return nil, s.corrupt(fmt.Errorf("%w: %q appears twice", ErrUnsafeEntry, name))
		}
		h := sha256.New()
		if _, err := io.Copy(h, tr); err != nil {
			return nil, s.corrupt(err)
		}
		out[name] = digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(h.Sum(nil)))
	}
	if err := s.finish(); err != nil {
		return nil, err
	}
	return out, nil
}

// VerifyOSRepoMetadata 在层的数据流里核对离线软件源制品 a 的元数据文件（mirror verify 的第 6 步）。
// f 是制品所在的仓库。返回层的描述符，供调用方记为已深度核对。
func VerifyOSRepoMetadata(ctx context.Context, f content.Fetcher, a manifest.Artifact) (ocispec.Descriptor, error) {
	if a.Kind != manifest.KindOSRepo || a.OSRepo == nil {
		return ocispec.Descriptor{}, fmt.Errorf("%w: %s is not an osrepo artifact", ErrMalformed, a.Name)
	}
	om, err := fetchArtifactManifest(ctx, f, a)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	// 与 ExtractOSRepo 同一条规则（恰好一层离线软件源层）：verify 通过的制品在主机上同样能解出。
	if err := CheckLayers(a, om.Layers); err != nil {
		return ocispec.Descriptor{}, err
	}
	var want []string
	for _, md := range a.OSRepo.Metadata {
		want = append(want, md.Path)
	}
	got, err := ScanArchive(ctx, f, om.Layers[0], want)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	return om.Layers[0], checkMetadata(&a, got)
}
