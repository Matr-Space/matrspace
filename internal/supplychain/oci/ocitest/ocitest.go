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

// Package ocitest 是供应链测试用的夹具：进程内的 OCI 仓库（有或没有 Referrers API），以及验证 10 用过的
// 样例扩展包与目录制品。只用于测试，不进产品代码。
package ocitest

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"

	"matrspace.com/matrspace/internal/supplychain/oci"
)

// Epoch 是夹具制品统一使用的时间戳，保证同样的输入得到同样的 digest。
var Epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Registry 是一个进程内的 OCI 仓库。
type Registry struct {
	// Host 是 127.0.0.1:<端口>。
	Host string
	// ReferrersAPI 表示它提供 Referrers API（zot、Harbor 的行为）；为假时对 /referrers/ 回 404，
	// 客户端只能用回退标签（distribution 的行为，验证 10 §5.2）。
	ReferrersAPI bool
	// CAFile 是 TLS 仓库的服务器证书（PEM），可交给 oci.EndpointOptions.CAFile；明文仓库为空。
	CAFile string
	// Requests 记下收到的请求（方法 + 路径），供测试核对“没有上传任何内容”等。
	Requests func() []string
	// UserAgents 记下收到的 User-Agent。
	UserAgents func() []string

	srv  *httptest.Server
	opts RegistryOptions
}

// RegistryOptions 是 NewRegistryWithOptions 的选项。
type RegistryOptions struct {
	// ReferrersAPI 同 Registry.ReferrersAPI。
	ReferrersAPI bool
	// TLS 为真时用 httptest 的自签证书提供 HTTPS。
	TLS bool
	// Username 非空时要求 basic 认证（用户名与 Password 都对才放行）。
	Username, Password string
	// Wrap 非空时包在仓库的处理器外面（认证与请求记录之后），用来模拟个别请求的故障，如某个 blob 只
	// 返回一半就断开连接。
	Wrap func(http.Handler) http.Handler
}

// Close 提前关闭仓库（用来模拟仓库不可达）。
func (r *Registry) Close() { r.srv.Close() }

// RawRemote 返回仓库里完整路径为 path 的 oras-go 仓库实例，并强制设定它认为的 Referrers API 能力：
// 设为有 API 时推送 referrer 不写回退索引，用来模拟别的工具（如 Harbor 自带复制）推过去的内容。
// 只用于明文、无认证的仓库。
func RawRemote(t testing.TB, r *Registry, path string, referrersAPI bool) *remote.Repository {
	t.Helper()
	if r.opts.TLS || r.opts.Username != "" {
		t.Fatal("ocitest: RawRemote needs a plain-HTTP registry without authentication")
	}
	rr, err := remote.NewRepository(r.Host + "/" + path)
	if err != nil {
		t.Fatal(err)
	}
	rr.PlainHTTP = true
	if err := rr.SetReferrersCapability(referrersAPI); err != nil {
		t.Fatal(err)
	}
	return rr
}

// NewRegistry 启动一个明文、无认证的进程内仓库，测试结束时关闭。
func NewRegistry(t testing.TB, referrersAPI bool) *Registry {
	t.Helper()
	return NewRegistryWithOptions(t, RegistryOptions{ReferrersAPI: referrersAPI})
}

// NewRegistryWithOptions 按选项启动一个进程内仓库，测试结束时关闭。
func NewRegistryWithOptions(t testing.TB, o RegistryOptions) *Registry {
	t.Helper()
	h := ggcrregistry.New(
		ggcrregistry.Logger(log.New(io.Discard, "", 0)),
		ggcrregistry.WithReferrersSupport(o.ReferrersAPI),
	)
	if o.Wrap != nil {
		h = o.Wrap(h)
	}
	rec := &recorder{next: h, opts: o}
	r := &Registry{ReferrersAPI: o.ReferrersAPI, Requests: rec.snapshot, UserAgents: rec.userAgents, opts: o}
	r.srv = httptest.NewUnstartedServer(rec)
	// 不受信证书的握手失败是部分测试的预期结果，不打到测试输出里。
	r.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	if o.TLS {
		r.srv.StartTLS()
		r.CAFile = filepath.Join(t.TempDir(), "registry-ca.pem")
		pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.srv.Certificate().Raw})
		if err := os.WriteFile(r.CAFile, pemBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		r.srv.Start()
	}
	t.Cleanup(r.srv.Close)
	r.Host = strings.TrimPrefix(strings.TrimPrefix(r.srv.URL, "http://"), "https://")
	return r
}

// Endpoint 返回指向这个明文仓库、前缀为 prefix 的端点。
func (r *Registry) Endpoint(t testing.TB, prefix string) oci.Endpoint {
	t.Helper()
	if r.opts.TLS || r.opts.Username != "" {
		t.Fatal("ocitest: build endpoints of TLS or authenticated registries with oci.NewRegistry")
	}
	ep, err := oci.NewRegistry(r.Host, prefix, oci.EndpointOptions{PlainHTTP: true})
	if err != nil {
		t.Fatalf("registry endpoint: %v", err)
	}
	return ep
}

type recorder struct {
	next http.Handler
	opts RegistryOptions
	mu   sync.Mutex
	reqs []string
	uas  []string
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Method+" "+req.URL.Path)
	r.uas = append(r.uas, req.UserAgent())
	r.mu.Unlock()
	if r.opts.Username != "" {
		u, p, ok := req.BasicAuth()
		if !ok || u != r.opts.Username || p != r.opts.Password {
			w.Header().Set("WWW-Authenticate", `Basic realm="ocitest"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	r.next.ServeHTTP(w, req)
}

func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.reqs...)
}

func (r *recorder) userAgents() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.uas...)
}

// NewLayout 在测试的临时目录里建一个空的 OCI layout 端点。
func NewLayout(t testing.TB) oci.Endpoint {
	t.Helper()
	ep, err := oci.NewLayout(t.TempDir(), true)
	if err != nil {
		t.Fatalf("layout endpoint: %v", err)
	}
	return ep
}

// Pusher 是构建夹具需要的那部分 oci.Target。
type Pusher interface {
	content.Pusher
	content.Tagger
}

// ExtensionOptions 描述一个样例扩展版本。
type ExtensionOptions struct {
	Name    string
	Version string
}

// BuildExtension 按 RFC 0003 §3.1、§3.2 推送一个扩展版本：五个子项与带 artifactType 的顶层 index，并给
// index 打上版本标签。内容是确定的：同名同版本在任何仓库里 digest 都相同（验证 10 §4 第 1 条）。
func BuildExtension(ctx context.Context, t Pusher, o ExtensionOptions) (ocispec.Descriptor, error) {
	meta := fmt.Sprintf("apiVersion: extension.matrspace.com/v1alpha1\nkind: ExtensionManifest\nname: %s\nversion: %s\nlicense: Apache-2.0\n", o.Name, o.Version)
	tgz := func(files ...oci.File) ([]byte, error) { return oci.TarGz(files, Epoch) }
	type part struct {
		name string
		mk   func() (ocispec.Descriptor, error)
	}
	parts := []part{
		{"metadata", func() (ocispec.Descriptor, error) {
			return oci.PushArtifact(ctx, t, oci.ArtifactTypeMetadata, []oci.Layer{{MediaType: oci.MediaTypeMetadataLayer, Data: []byte(meta)}}, nil, nil)
		}},
		{"hub-chart", func() (ocispec.Descriptor, error) { return chart(ctx, t, o.Name, o.Version, "hub") }},
		{"agent-chart", func() (ocispec.Descriptor, error) { return chart(ctx, t, o.Name+"-agent", o.Version, "agent") }},
		{"ui", func() (ocispec.Descriptor, error) {
			b, err := tgz(oci.File{Name: "plugin.json", Data: []byte(fmt.Sprintf(`{"name":%q,"version":%q}`, o.Name, o.Version))},
				oci.File{Name: "remoteEntry.js", Data: []byte("export default {};\n")})
			if err != nil {
				return ocispec.Descriptor{}, err
			}
			return oci.PushArtifact(ctx, t, oci.ArtifactTypeUI, []oci.Layer{{MediaType: oci.MediaTypeUILayer, Data: b}}, nil, nil)
		}},
		{"resources", func() (ocispec.Descriptor, error) {
			b, err := tgz(oci.File{Name: "i18n/zh.json", Data: []byte(`{"widgets":"小部件"}`)})
			if err != nil {
				return ocispec.Descriptor{}, err
			}
			return oci.PushArtifact(ctx, t, oci.ArtifactTypeResources, []oci.Layer{{MediaType: oci.MediaTypeResourcesLayer, Data: b}}, nil, nil)
		}},
	}
	var manifests []ocispec.Descriptor
	for _, p := range parts {
		d, err := p.mk()
		if err != nil {
			return d, fmt.Errorf("%s: %w", p.name, err)
		}
		d.Annotations = map[string]string{oci.AnnotationPart: p.name}
		manifests = append(manifests, d)
	}
	desc, err := oci.PushIndex(ctx, t, ocispec.Index{
		ArtifactType: oci.ArtifactTypeExtension,
		Manifests:    manifests,
		Annotations:  map[string]string{oci.AnnotationName: o.Name, oci.AnnotationVersion: o.Version},
	})
	if err != nil {
		return desc, err
	}
	return desc, t.Tag(ctx, desc, o.Version)
}

func chart(ctx context.Context, t content.Pusher, name, version, side string) (ocispec.Descriptor, error) {
	chartYAML := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\ndescription: test chart (%s side)\ntype: application\n", name, version, side)
	tgz, err := oci.TarGz([]oci.File{
		{Name: name + "/Chart.yaml", Data: []byte(chartYAML)},
		{Name: name + "/values.yaml", Data: []byte("message: hello\n")},
	}, Epoch)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	cfgJSON, err := json.Marshal(map[string]string{"apiVersion": "v2", "name": name, "version": version, "type": "application"})
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	cfg, err := oci.PushBlob(ctx, t, oci.MediaTypeHelmConfig, cfgJSON)
	if err != nil {
		return cfg, err
	}
	layer, err := oci.PushBlob(ctx, t, oci.MediaTypeHelmChart, tgz)
	if err != nil {
		return layer, err
	}
	return oci.PushManifest(ctx, t, ocispec.Manifest{
		Config:      cfg,
		Layers:      []ocispec.Descriptor{layer},
		Annotations: map[string]string{ocispec.AnnotationTitle: name, ocispec.AnnotationVersion: version},
	})
}

// BuildCatalog 推送目录仓库的两个制品：标签 index 指向目录索引，标签 revocations 指向撤销制品
// （RFC 0003 §5.1）。
func BuildCatalog(ctx context.Context, t Pusher) (index, revocations ocispec.Descriptor, err error) {
	index, err = oci.PushArtifact(ctx, t, oci.ArtifactTypeCatalog,
		[]oci.Layer{{MediaType: oci.MediaTypeCatalogLayer, Data: []byte(`{"generation":1,"extensions":[{"name":"widgets","repository":"ext/widgets"}]}`)}}, nil, nil)
	if err != nil {
		return index, revocations, err
	}
	if err = t.Tag(ctx, index, "index"); err != nil {
		return index, revocations, err
	}
	revocations, err = oci.PushArtifact(ctx, t, oci.ArtifactTypeRevocations,
		[]oci.Layer{{MediaType: oci.MediaTypeRevocationsLayer, Data: []byte(`{"generation":1,"revoked":[]}`)}}, nil, nil)
	if err != nil {
		return index, revocations, err
	}
	return index, revocations, t.Tag(ctx, revocations, "revocations")
}
