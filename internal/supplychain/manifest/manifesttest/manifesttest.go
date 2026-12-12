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

// Package manifesttest 是供应链测试用的夹具：在离线包目录里构造一个完整、已签名的小版本（版本清单与根
// 签名、镜像（其中一个是 docker schema 2 的上游镜像）、系统镜像包、主机二进制、主机 agent、工具、chart、
// 安装程序、文档、许可证、离线软件源，每个制品带发版钥匙的签名，要求 SBOM 的带 SPDX referrer）。形状与
// 实现规格 supplychain §4、§5、§8 一致，内容是几字节的占位。只用于测试，不进产品代码。
package manifesttest

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

// Epoch 是夹具统一的时间戳。
var Epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// AnnotationFileSHA256 是文件层上解压后文件的 SHA-256（计划 §12.2.4 对 P2.11 的修订）。与
// stage.AnnotationFileSHA256 相同，这里另写一份免得夹具引用被测的包。
const AnnotationFileSHA256 = "com.matrspace.file.sha256"

// 夹具里的 Kubernetes 版本与几个名字。
const (
	Kubernetes   = "v1.36.8"
	ZotVersion   = "v2.1.24"
	RootKeyID    = "test-root"
	ReleaseKeyID = "test-release"
)

// Keys 是一组测试钥匙：根钥匙签版本清单，发版钥匙签制品。
type Keys struct {
	Root    *sign.Keypair
	Release *sign.Keypair
}

// NewKeypair 生成一把 ECDSA P-256 钥匙。
func NewKeypair(t testing.TB) *sign.Keypair {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kp, err := sign.NewKeypair(k)
	if err != nil {
		t.Fatal(err)
	}
	return kp
}

// NewKeys 生成一组测试钥匙。
func NewKeys(t testing.TB) Keys {
	t.Helper()
	return Keys{Root: NewKeypair(t), Release: NewKeypair(t)}
}

// TrustKey 把一把钥匙转成根公钥（如同编进二进制的根）。
func TrustKey(t testing.TB, id string, kp *sign.Keypair) trust.PublicKey {
	t.Helper()
	pemBytes, err := kp.PublicKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	k, err := trust.ParsePublicKeyPEM(id, pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Signer 把一把钥匙写成清单里的发版公钥。
func Signer(t testing.TB, id string, kp *sign.Keypair) manifest.PublicKey {
	t.Helper()
	pemBytes, err := kp.PublicKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	fp, err := kp.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	return manifest.PublicKey{ID: id, Algorithm: manifest.AlgorithmECDSAP256SHA256, PEM: string(pemBytes), Fingerprint: fp,
		Uses: []string{manifest.UseArtifacts, manifest.UseExtensions}}
}

// Options 描述要构造的版本。
type Options struct {
	// Version 默认 v0.3.0。
	Version string
	// Keys 默认新生成一组。
	Keys *Keys
	// OSRepos 是要带的离线软件源变体（rocky、ubuntu、debian 开头）；nil 时取 rocky9.7 与 ubuntu24.04，空切片
	// 表示不带。
	OSRepos []string
	// ArtifactSigner 给每个制品选签名钥匙；返回 nil 时不签。默认都用发版钥匙。
	ArtifactSigner func(artifact string) *sign.Keypair
	// ManifestSigner 是签版本清单的钥匙，默认根钥匙。
	ManifestSigner *sign.Keypair
	// Mutate 在清单编码、签名之前修改它（构造不一致的清单）。
	Mutate func(*manifest.Manifest)
	// SkipSBOMPush 为真的制品名：清单里照样列出 SBOM，但不把它推进 layout（SBOM 缺失）。
	SkipSBOMPush map[string]bool
}

// Release 是构造出来的版本。
type Release struct {
	Manifest *manifest.Manifest
	// Descriptor 是版本清单制品的描述符。
	Descriptor ocispec.Descriptor
	Keys       Keys
	// Roots 是验它用的根公钥（根钥匙）。
	Roots []trust.PublicKey
	// Dirs 是每个包的离线包目录（含 oci/），按包名索引。
	Dirs map[string]string
	// Files 是文件类制品里各文件解压后的内容，按“制品名/文件在目标目录里的路径”索引。
	Files map[string][]byte
}

// BasePackage 返回基础包的名字。
func (r *Release) BasePackage() string {
	return manifest.PackageName(manifest.CategoryBase, "", r.Manifest.Version, "amd64")
}

// Endpoint 打开包 pkg 的 layout。
func (r *Release) Endpoint(t testing.TB, pkg string) oci.Endpoint {
	t.Helper()
	dir, ok := r.Dirs[pkg]
	if !ok {
		t.Fatalf("no package %s", pkg)
	}
	ep, err := oci.ParseEndpoint(dir, oci.EndpointOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

type builder struct {
	t       testing.TB
	ctx     context.Context
	o       Options
	version string
	eps     map[string]oci.Endpoint
	r       *Release
	arts    []manifest.Artifact
}

// Build 在 root 下为每个包建一个离线包目录 <root>/<包名>/oci，各自带同一份版本清单与根签名。
func Build(t testing.TB, root string, o Options) *Release {
	t.Helper()
	if o.Version == "" {
		o.Version = "v0.3.0"
	}
	if o.Keys == nil {
		k := NewKeys(t)
		o.Keys = &k
	}
	if o.OSRepos == nil {
		o.OSRepos = []string{"rocky9.7", "ubuntu24.04"}
	}
	if o.ArtifactSigner == nil {
		o.ArtifactSigner = func(string) *sign.Keypair { return o.Keys.Release }
	}
	if o.ManifestSigner == nil {
		o.ManifestSigner = o.Keys.Root
	}
	b := &builder{t: t, ctx: context.Background(), o: o, version: o.Version, eps: map[string]oci.Endpoint{},
		r: &Release{Keys: *o.Keys, Dirs: map[string]string{}, Files: map[string][]byte{}}}
	b.r.Roots = []trust.PublicKey{TrustKey(t, RootKeyID, o.Keys.Root)}

	base := manifest.PackageName(manifest.CategoryBase, "", o.Version, "amd64")
	pkgs := []manifest.Package{{Name: base, Category: manifest.CategoryBase, Arch: "amd64", Required: true}}
	for _, v := range o.OSRepos {
		pkgs = append(pkgs, manifest.Package{Name: manifest.PackageName(manifest.CategoryOSRepo, v, o.Version, "amd64"), Category: manifest.CategoryOSRepo, Variant: v, Arch: "amd64"})
	}
	for _, p := range pkgs {
		dir := filepath.Join(root, p.Name)
		ep, err := oci.NewLayout(filepath.Join(dir, "oci"), true)
		if err != nil {
			t.Fatal(err)
		}
		b.eps[p.Name] = ep
		b.r.Dirs[p.Name] = dir
	}

	b.images(base)
	b.hostBinaries(base)
	b.fileArtifact(base, manifest.KindHostAgent, "host-agent/"+o.Version+"-amd64", "host/agent", o.Version+"-amd64", oci.ArtifactTypeHostAgent, "matr-hostagent", []byte("#!hostagent "+o.Version+"\n"))
	b.fileArtifact(base, manifest.KindTool, "tool/zot", "tools/zot", ZotVersion+"-amd64", oci.ArtifactTypeTool, "zot", []byte("zot binary\n"))
	b.chart(base)
	b.contentArchive(base, manifest.KindInstaller, "installer", "installer", o.Version+"-amd64", oci.ArtifactTypeInstaller, oci.MediaTypeInstallerLayer, []oci.File{
		{Name: "install.sh", Mode: 0o755, Data: []byte("#!/bin/sh\necho install\n")},
		{Name: "manifests/crds/clusters.yaml", Data: []byte("kind: CustomResourceDefinition\n")},
	})
	b.contentArchive(base, manifest.KindDocs, "docs", "docs", o.Version, oci.ArtifactTypeDocs, oci.MediaTypeDocsLayer, []oci.File{
		{Name: "docs/index.html", Data: []byte("<html>docs</html>\n")},
	})
	b.contentArchive(base, manifest.KindLicenses, "licenses", "licenses", o.Version+"-amd64", oci.ArtifactTypeLicenses, oci.MediaTypeLicensesLayer, []oci.File{
		{Name: "licenses/LICENSE", Data: []byte("Apache-2.0\n")},
	})
	for _, v := range o.OSRepos {
		b.osrepo(manifest.PackageName(manifest.CategoryOSRepo, v, o.Version, "amd64"), v)
	}

	m := &manifest.Manifest{
		APIVersion: manifest.APIVersion, Kind: manifest.Kind, Version: o.Version,
		Commit: strings.Repeat("0123456789", 4), Created: Epoch.Format(time.RFC3339), Channel: manifest.ChannelCommunity,
		Tuple:     map[string]string{"kubernetes": Kubernetes, "containerd": "2.3.8", "zot": ZotVersion, "go": "1.27.5"},
		Signers:   manifest.Signers{Artifacts: []manifest.PublicKey{Signer(t, ReleaseKeyID, o.Keys.Release)}},
		Packages:  pkgs,
		Artifacts: b.arts,
		Policy: manifest.Policy{FirstPartyExtensionNames: []string{"cluster-lifecycle"},
			ProtectedNamespaces: []string{"matr-platform", "matr-keys"}, SystemExtensions: []json.RawMessage{}},
	}
	if o.Mutate != nil {
		o.Mutate(m)
	}
	body, err := manifest.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	b.r.Manifest = m

	// 清单推进基础包，根钥匙签一次；其余包复制同一份清单与签名。
	baseEP := b.eps[base]
	repo := b.repo(baseEP, manifest.Repository)
	desc, err := oci.PushArtifact(b.ctx, repo, oci.ArtifactTypeReleaseManifest,
		[]oci.Layer{{MediaType: oci.MediaTypeReleaseManifest, Data: body}},
		map[string]string{ocispec.AnnotationCreated: Epoch.Format(time.RFC3339), ocispec.AnnotationVersion: o.Version}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Tag(b.ctx, desc, o.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := sign.SignArtifactWithOptions(b.ctx, repo, desc, o.ManifestSigner, sign.Options{Created: Epoch}); err != nil {
		t.Fatal(err)
	}
	b.r.Descriptor = desc
	for name, ep := range b.eps {
		if name == base {
			continue
		}
		if _, err := oci.CopyArtifact(b.ctx, baseEP, ep, manifest.Repository, manifest.Repository, desc, o.Version, oci.CopyOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return b.r
}

func (b *builder) repo(ep oci.Endpoint, r string) oci.Target {
	b.t.Helper()
	t, err := ep.Repo(r)
	if err != nil {
		b.t.Fatal(err)
	}
	return t
}

// finish 签名、推 SBOM、给制品打标签并记进清单。
func (b *builder) finish(pkg string, a manifest.Artifact, desc ocispec.Descriptor, sbomScope string) {
	b.t.Helper()
	ep := b.eps[pkg]
	repo := b.repo(ep, a.Repository)
	if err := repo.Tag(b.ctx, desc, a.Tag); err != nil {
		b.t.Fatal(err)
	}
	a.Package = pkg
	a.Digest, a.MediaType, a.Size = desc.Digest, desc.MediaType, desc.Size
	if sbomScope != "" {
		doc := fmt.Sprintf(`{"spdxVersion":"SPDX-2.3","dataLicense":"CC0-1.0","SPDXID":"SPDXRef-DOCUMENT","name":%q}`, a.Name)
		target := repo
		if b.o.SkipSBOMPush[a.Name] {
			// 只算出 digest，不推进 layout。
			scratch, err := oci.NewLayout(b.t.TempDir(), true)
			if err != nil {
				b.t.Fatal(err)
			}
			target = b.repo(scratch, a.Repository)
		}
		sd, err := oci.PushArtifact(b.ctx, target, oci.ArtifactTypeSPDX,
			[]oci.Layer{{MediaType: oci.MediaTypeSPDX, Data: []byte(doc), Annotations: map[string]string{ocispec.AnnotationTitle: "sbom.spdx.json"}}},
			map[string]string{oci.AnnotationSBOMScope: sbomScope, ocispec.AnnotationCreated: Epoch.Format(time.RFC3339)}, &desc)
		if err != nil {
			b.t.Fatal(err)
		}
		a.SBOMs = append(a.SBOMs, manifest.SBOMRef{Digest: sd.Digest, Format: manifest.SBOMFormatSPDX23, Scope: sbomScope})
	}
	if kp := b.o.ArtifactSigner(a.Name); kp != nil {
		if _, err := sign.SignArtifactWithOptions(b.ctx, repo, desc, kp, sign.Options{Created: Epoch}); err != nil {
			b.t.Fatal(err)
		}
	}
	b.arts = append(b.arts, a)
}

type image struct {
	name, host, path, tag string
	roles                 []string
	// docker 为真时是 docker schema 2 的平台 manifest（上游镜像原样保留，决定 K-100），清单里的 artifactType
	// 记成它的 config 媒体类型。
	docker bool
}

// docker schema 2 镜像层的媒体类型。
const mediaTypeDockerLayer = "application/vnd.docker.image.rootfs.diff.tar.gzip"

func (b *builder) images(pkg string) {
	b.t.Helper()
	ep := b.eps[pkg]
	imgs := []image{
		{"image/kube-apiserver", "registry.k8s.io", "kube-apiserver", Kubernetes, []string{manifest.RoleHubSystem, manifest.RoleMemberSystem}, false},
		{"image/pause", "registry.k8s.io", "pause", "3.10.1", []string{manifest.RoleHubSystem, manifest.RoleMemberSystem}, false},
		{"image/matr-agent", "registry.matrspace.invalid", "matrspace/matr-agent", b.version, []string{manifest.RoleMemberSystem}, false},
		{"image/coredns", "registry.k8s.io", "coredns/coredns", "v1.12.4", []string{manifest.RoleHubSystem}, true},
	}
	var children []ocispec.Descriptor
	var names []string
	for _, im := range imgs {
		repoPath := "images/" + im.host + "/" + im.path
		repo := b.repo(ep, repoPath)
		layer, err := oci.TarGz([]oci.File{{Name: "bin/" + filepath.Base(im.path), Mode: 0o755, Data: []byte(im.name + "\n")}}, Epoch)
		if err != nil {
			b.t.Fatal(err)
		}
		layerType, configType := ocispec.MediaTypeImageLayerGzip, ocispec.MediaTypeImageConfig
		if im.docker {
			layerType, configType = mediaTypeDockerLayer, manifest.MediaTypeDockerImageConfig
		}
		ld, err := oci.PushBlob(b.ctx, repo, layerType, layer)
		if err != nil {
			b.t.Fatal(err)
		}
		diffID := digest.FromBytes(gunzip(b.t, layer))
		cfg, err := json.Marshal(ocispec.Image{Platform: ocispec.Platform{OS: "linux", Architecture: "amd64"},
			RootFS: ocispec.RootFS{Type: "layers", DiffIDs: []digest.Digest{diffID}}})
		if err != nil {
			b.t.Fatal(err)
		}
		cd, err := oci.PushBlob(b.ctx, repo, configType, cfg)
		if err != nil {
			b.t.Fatal(err)
		}
		var desc ocispec.Descriptor
		artifactType := "" // 普通镜像不写 artifactType
		if im.docker {
			desc = b.pushDockerManifest(repo, cd, ld)
			artifactType = manifest.MediaTypeDockerImageConfig
		} else if desc, err = oci.PushManifest(b.ctx, repo, ocispec.Manifest{Config: cd, Layers: []ocispec.Descriptor{ld}}); err != nil {
			b.t.Fatal(err)
		}
		desc.ArtifactType = ""
		canonical := im.host + "/" + im.path + ":" + im.tag
		b.finish(pkg, manifest.Artifact{Name: im.name, Kind: manifest.KindImage, Repository: repoPath, Tag: im.tag, ArtifactType: artifactType,
			Platform: "linux/amd64", Roles: im.roles, Image: &manifest.ImageInfo{Canonical: canonical}}, desc, manifest.ScopeImage)
		if slices.Contains(im.roles, manifest.RoleMemberSystem) {
			c := ocispec.Descriptor{MediaType: desc.MediaType, Digest: desc.Digest, Size: desc.Size,
				Annotations: map[string]string{oci.AnnotationContainerdName: canonical}}
			children = append(children, c)
			names = append(names, im.name)
		}
	}
	// 系统镜像包：同一个 layout 里子项共用 blob；index 在 host/images。
	repo := b.repo(ep, "host/images")
	idx, err := oci.PushIndex(b.ctx, repo, ocispec.Index{ArtifactType: oci.ArtifactTypeHostImages, Manifests: children,
		Annotations: map[string]string{ocispec.AnnotationCreated: Epoch.Format(time.RFC3339)}})
	if err != nil {
		b.t.Fatal(err)
	}
	b.finish(pkg, manifest.Artifact{Name: "host-images/" + Kubernetes, Kind: manifest.KindHostImages, Repository: "host/images",
		Tag: b.version + "-" + Kubernetes + "-amd64", ArtifactType: oci.ArtifactTypeHostImages,
		HostImages: &manifest.HostImagesInfo{Kubernetes: Kubernetes, Images: names}}, idx, "")
}

// pushDockerManifest 推一个 docker schema 2 的平台 manifest（没有 artifactType 字段）。
func (b *builder) pushDockerManifest(repo oci.Target, config, layer ocispec.Descriptor) ocispec.Descriptor {
	b.t.Helper()
	data, err := json.Marshal(struct {
		SchemaVersion int                  `json:"schemaVersion"`
		MediaType     string               `json:"mediaType"`
		Config        ocispec.Descriptor   `json:"config"`
		Layers        []ocispec.Descriptor `json:"layers"`
	}{2, manifest.MediaTypeDockerManifest, config, []ocispec.Descriptor{layer}})
	if err != nil {
		b.t.Fatal(err)
	}
	desc, err := oci.PushBlob(b.ctx, repo, manifest.MediaTypeDockerManifest, data)
	if err != nil {
		b.t.Fatal(err)
	}
	return desc
}

// FileLayer 是一个文件层：gzip 压缩的单个文件，带标题、权限、解压后大小与 SHA-256 注解。
func FileLayer(t testing.TB, title string, mode os.FileMode, data []byte) oci.Layer {
	t.Helper()
	sum := sha256.Sum256(data)
	return oci.Layer{MediaType: oci.MediaTypeHostFileGzip, Data: gz(t, data), Annotations: map[string]string{
		ocispec.AnnotationTitle:        title,
		oci.AnnotationFileMode:         fmt.Sprintf("%04o", mode),
		oci.AnnotationUncompressedSize: strconv.Itoa(len(data)),
		AnnotationFileSHA256:           hex.EncodeToString(sum[:]),
	}}
}

// ArchiveLayer 是一个 tar+gzip 层，带标题与解压后大小注解。
func ArchiveLayer(t testing.TB, mediaType, title string, files []oci.File) oci.Layer {
	t.Helper()
	b, err := oci.TarGz(files, Epoch)
	if err != nil {
		t.Fatal(err)
	}
	ann := map[string]string{oci.AnnotationUncompressedSize: strconv.Itoa(len(gunzip(t, b)))}
	if title != "" {
		ann[ocispec.AnnotationTitle] = title
	}
	return oci.Layer{MediaType: mediaType, Data: b, Annotations: ann}
}

func (b *builder) hostBinaries(pkg string) {
	b.t.Helper()
	name := "host-binaries/" + Kubernetes
	kubeadm := []byte("kubeadm " + Kubernetes + "\n")
	containerd := []oci.File{
		{Name: "bin/containerd", Mode: 0o755, Data: []byte("containerd\n")},
		{Name: "bin/ctr", Mode: 0o755, Data: []byte("ctr\n")},
	}
	layers := []oci.Layer{
		FileLayer(b.t, "kubeadm", 0o755, kubeadm),
		ArchiveLayer(b.t, oci.MediaTypeHostArchive, "containerd.tar.gz", containerd),
	}
	b.r.Files[name+"/kubeadm"] = kubeadm
	for _, f := range containerd {
		b.r.Files[name+"/containerd/"+f.Name] = f.Data
	}
	desc := b.push(pkg, "host/binaries", oci.ArtifactTypeHostBinaries, layers)
	b.finish(pkg, manifest.Artifact{Name: name, Kind: manifest.KindHostBinaries, Repository: "host/binaries",
		Tag: Kubernetes + "-amd64", ArtifactType: oci.ArtifactTypeHostBinaries}, desc, manifest.ScopeHostFiles)
}

func (b *builder) fileArtifact(pkg, kind, name, repo, tag, artifactType, file string, data []byte) {
	b.t.Helper()
	b.r.Files[name+"/"+file] = data
	desc := b.push(pkg, repo, artifactType, []oci.Layer{FileLayer(b.t, file, 0o755, data)})
	b.finish(pkg, manifest.Artifact{Name: name, Kind: kind, Repository: repo, Tag: tag, ArtifactType: artifactType}, desc, manifest.ScopeHostFiles)
}

func (b *builder) contentArchive(pkg, kind, name, repo, tag, artifactType, mediaType string, files []oci.File) {
	b.t.Helper()
	for _, f := range files {
		b.r.Files[name+"/"+f.Name] = f.Data
	}
	desc := b.push(pkg, repo, artifactType, []oci.Layer{ArchiveLayer(b.t, mediaType, "", files)})
	b.finish(pkg, manifest.Artifact{Name: name, Kind: kind, Repository: repo, Tag: tag, ArtifactType: artifactType}, desc, "")
}

func (b *builder) push(pkg, repo, artifactType string, layers []oci.Layer) ocispec.Descriptor {
	b.t.Helper()
	desc, err := oci.PushArtifact(b.ctx, b.repo(b.eps[pkg], repo), artifactType, layers,
		map[string]string{ocispec.AnnotationCreated: Epoch.Format(time.RFC3339)}, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	return desc
}

func (b *builder) chart(pkg string) {
	b.t.Helper()
	chartVersion := strings.TrimPrefix(b.version, "v")
	tgz, err := oci.TarGz([]oci.File{
		{Name: "matrspace/Chart.yaml", Data: []byte("apiVersion: v2\nname: matrspace\nversion: " + chartVersion + "\n")},
		{Name: "matrspace/values.yaml", Data: []byte("{}\n")},
	}, Epoch)
	if err != nil {
		b.t.Fatal(err)
	}
	b.r.Files["chart/matrspace/matrspace-"+chartVersion+".tgz"] = tgz
	repo := b.repo(b.eps[pkg], "charts/matrspace")
	cfgJSON, err := json.Marshal(map[string]string{"apiVersion": "v2", "name": "matrspace", "version": chartVersion})
	if err != nil {
		b.t.Fatal(err)
	}
	cfg, err := oci.PushBlob(b.ctx, repo, oci.MediaTypeHelmConfig, cfgJSON)
	if err != nil {
		b.t.Fatal(err)
	}
	layer, err := oci.PushBlob(b.ctx, repo, oci.MediaTypeHelmChart, tgz)
	if err != nil {
		b.t.Fatal(err)
	}
	desc, err := oci.PushManifest(b.ctx, repo, ocispec.Manifest{Config: cfg, Layers: []ocispec.Descriptor{layer}})
	if err != nil {
		b.t.Fatal(err)
	}
	desc.ArtifactType = oci.MediaTypeHelmConfig
	b.finish(pkg, manifest.Artifact{Name: "chart/matrspace", Kind: manifest.KindChart, Repository: "charts/matrspace",
		Tag: chartVersion, ArtifactType: oci.MediaTypeHelmConfig}, desc, "")
}

func (b *builder) osrepo(pkg, variant string) {
	b.t.Helper()
	info := &manifest.OSRepoInfo{Packages: []string{"chrony=4.6-1"}}
	var files []oci.File
	switch {
	case strings.HasPrefix(variant, "rocky"):
		info.Distro, info.VersionID, info.Format = "rocky", strings.TrimPrefix(variant, "rocky"), manifest.FormatRPM
		info.VendorKeyring = "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-9"
		files = []oci.File{
			{Name: "repodata/repomd.xml", Data: []byte("<repomd>" + variant + "</repomd>\n")},
			{Name: "repodata/primary.xml.gz", Data: []byte("primary\n")},
			{Name: "Packages/chrony-4.6-1.x86_64.rpm", Data: []byte("rpm\n")},
		}
	case strings.HasPrefix(variant, "ubuntu"):
		info.Distro, info.VersionID, info.Format = "ubuntu", strings.TrimPrefix(variant, "ubuntu"), manifest.FormatDeb
		info.VendorKeyring = "/usr/share/keyrings/ubuntu-archive-keyring.gpg"
		files = []oci.File{
			{Name: "dists/noble/InRelease", Data: []byte("Suite: noble\nComponents: main universe\n")},
			{Name: "dists/noble/main/binary-amd64/Packages.xz", Data: []byte("packages\n")},
			{Name: "dists/noble-updates/InRelease", Data: []byte("Suite: noble-updates\n")},
			{Name: "dists/noble-updates/main/binary-amd64/Packages.xz", Data: []byte("packages\n")},
			{Name: "dists/noble-updates/universe/binary-amd64/Packages.xz", Data: []byte("packages\n")},
			{Name: "pool/main/c/chrony/chrony_4.6-1_amd64.deb", Data: []byte("deb\n")},
		}
	case strings.HasPrefix(variant, "debian"):
		info.Distro, info.VersionID, info.Format = "debian", strings.TrimPrefix(variant, "debian"), manifest.FormatDeb
		info.VendorKeyring = "/usr/share/keyrings/debian-archive-keyring.gpg"
		files = []oci.File{
			{Name: "dists/trixie/InRelease", Data: []byte("Suite: stable\nCodename: trixie\n")},
			{Name: "dists/trixie/main/binary-amd64/Packages.gz", Data: []byte("packages\n")},
			{Name: "pool/main/c/chrony/chrony_4.6-1_amd64.deb", Data: []byte("deb\n")},
		}
	default:
		b.t.Fatalf("manifesttest: unsupported osrepo variant %s", variant)
	}
	name := manifest.KindOSRepo + "/" + variant
	for _, f := range files {
		b.r.Files[name+"/"+f.Name] = f.Data
		if f.Name == "repodata/repomd.xml" || strings.HasSuffix(f.Name, "/InRelease") {
			info.Metadata = append(info.Metadata, manifest.FileDigest{Path: f.Name, Digest: digest.FromBytes(f.Data)})
		}
	}
	desc := b.push(pkg, "host/osrepo", oci.ArtifactTypeOSRepo, []oci.Layer{ArchiveLayer(b.t, oci.MediaTypeOSRepoLayer, variant+".tar.gz", files)})
	b.finish(pkg, manifest.Artifact{Name: name, Kind: manifest.KindOSRepo, Repository: "host/osrepo",
		Tag: variant + "-" + b.version + "-amd64", ArtifactType: oci.ArtifactTypeOSRepo, OSRepo: info}, desc, manifest.ScopeOSRepo)
}

func gz(t testing.TB, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gunzip(t testing.TB, b []byte) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
