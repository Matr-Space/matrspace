//go:build integration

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

package supplychain

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"matrspace.com/matrspace/internal/hostops/registry"
	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// httpsClient 是只信任仓库根证书的 HTTP 客户端（不跟随重定向，不走代理）。
func httpsClient(t testing.TB, caFile string) *http.Client {
	t.Helper()
	pemBytes, err := os.ReadFile(caFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		t.Fatalf("no certificate in %s", caFile)
	}
	return &http.Client{
		Timeout:       30 * time.Second,
		Transport:     &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// TestZotRenderedConfig：按实现规格 §12.2 渲染的配置（registry.RenderZotConfig）在真实的 zot v2.1.24 上的认证与访问控制
// （P1.8b 的跟进项：之前只按 zot 源码与键白名单核对过）：
//   - 匿名一律 401（就绪检查依赖这一点，registry.WaitReady 把匿名 200 当作配置错误），错误口令同样 401；
//   - matr-reader 只能读 matrspace/**，matr-import 能读写 matrspace/**；两个用户都不能删除（“已发布的公共制品不删除”），
//     也碰不到 matrspace/** 之外的路径（defaultPolicy 为空）。
//
// 配置原样取渲染结果，不做任何改动；种子里的 docker schema 2 manifest（pushSubjects）因此也核对了决定 K-108。
func TestZotRenderedConfig(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	ctx := context.Background()
	zot := startZot(t, zotOptions{purpose: "acl-zot"})
	client := httpsClient(t, zot.caFile)

	// 以 matr-import 的身份推一个镜像，后面的读、删都对着它。
	seed := pushSubjects(t, zot.endpoint(t, zot.importer), "acl/seed")[0].desc
	wrong := account{user: zot.reader.user, password: zot.reader.password + "x"}
	type tc struct {
		name, method, path string
		who                *account
		want               int
	}
	manifestPath := "/v2/matrspace/acl/seed/manifests/" + seed.Digest.String()
	cases := []tc{
		{"anonymous ping", http.MethodGet, "/v2/", nil, http.StatusUnauthorized},
		{"anonymous catalog", http.MethodGet, "/v2/_catalog", nil, http.StatusUnauthorized},
		{"anonymous pull", http.MethodGet, manifestPath, nil, http.StatusUnauthorized},
		{"anonymous push", http.MethodPost, "/v2/matrspace/acl/anon/blobs/uploads/", nil, http.StatusUnauthorized},
		{"wrong password", http.MethodGet, manifestPath, &wrong, http.StatusUnauthorized},
		{"reader ping", http.MethodGet, "/v2/", &zot.reader, http.StatusOK},
		{"reader pull", http.MethodGet, manifestPath, &zot.reader, http.StatusOK},
		{"reader push", http.MethodPost, "/v2/matrspace/acl/reader/blobs/uploads/", &zot.reader, http.StatusForbidden},
		{"reader delete", http.MethodDelete, manifestPath, &zot.reader, http.StatusForbidden},
		{"reader outside the prefix", http.MethodGet, "/v2/other/x/tags/list", &zot.reader, http.StatusForbidden},
		{"importer pull", http.MethodGet, manifestPath, &zot.importer, http.StatusOK},
		{"importer push", http.MethodPost, "/v2/matrspace/acl/importer/blobs/uploads/", &zot.importer, http.StatusAccepted},
		{"importer delete", http.MethodDelete, manifestPath, &zot.importer, http.StatusForbidden},
		{"importer push outside the prefix", http.MethodPost, "/v2/other/x/blobs/uploads/", &zot.importer, http.StatusForbidden},
		{"importer read outside the prefix", http.MethodGet, "/v2/other/x/tags/list", &zot.importer, http.StatusForbidden},
	}
	for _, c := range cases {
		req, err := http.NewRequestWithContext(ctx, c.method, "https://"+zot.host+c.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", ocispec.MediaTypeImageManifest)
		if c.who != nil {
			req.SetBasicAuth(c.who.user, c.who.password)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: %s %s → %d, want %d", c.name, c.method, c.path, resp.StatusCode, c.want)
		}
		if resp.StatusCode == http.StatusUnauthorized && !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Basic") {
			t.Errorf("%s: 401 without a Basic challenge (%q): the legacy bearer mode would bypass accessControl", c.name, resp.Header.Get("WWW-Authenticate"))
		}
	}
	// 删除都被拒绝之后，镜像仍在。
	if _, err := zot.endpoint(t, zot.reader).Resolve(ctx, "acl/seed", seed.Digest.String()); err != nil {
		t.Fatalf("seed manifest gone after the denied deletes: %v", err)
	}
}

// TestZotDockerSchema2Compat：决定 K-108 在真实的 zot v2.1.24 上的两面。
//   - rendered：未经改动的渲染结果（registry.RenderZotConfig）带 http.compat ["docker2s2"]，matr-import 推得进 docker
//     schema 2 manifest，matr-reader 读回的媒体类型、digest 与字节都不变（原样存放，决定 K-100）。zot.go 去掉这一项时
//     这里失败——生产上 install.sh 第 5 步的 mirror push 同样会在 coredns、etcd 这类镜像上失败；
//   - without：同一份配置去掉这一项，docker schema 2 manifest 被拒（415），同一仓库里 OCI 的照样能推：说明这一项为什么
//     必须有。zot 改了缺省（不带也收）时这里失败，提醒复核 K-108。
func TestZotDockerSchema2Compat(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	t.Run("rendered", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		raw, err := registry.RenderZotConfig(registry.ZotConfig{})
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		if !hasDockerCompat(t, cfg) {
			// 不就此停下：下面在 zot 上推一次，把 415 也一并报出来。
			t.Errorf("registry.RenderZotConfig does not write http.compat [%q] (decision K-108)", dockerCompat)
		}
		zot := startZot(t, zotOptions{purpose: "compat-zot"})
		desc, err := pushSubjectsErr(t, zot.endpoint(t, zot.importer), "compat/docker")
		if err != nil {
			t.Fatalf("pushing a docker schema 2 manifest as matr-import with the rendered config: %v", err)
		}
		r, err := zot.endpoint(t, zot.reader).Repo("compat/docker")
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.Resolve(ctx, desc.Digest.String())
		if err != nil {
			t.Fatalf("resolving the docker schema 2 manifest as matr-reader: %v", err)
		}
		if got.MediaType != manifest.MediaTypeDockerManifest || got.Digest != desc.Digest || got.Size != desc.Size {
			t.Fatalf("zot serves %s %s (%d bytes), want %s %s (%d bytes): it must store docker manifests as-is",
				got.MediaType, got.Digest, got.Size, desc.MediaType, desc.Digest, desc.Size)
		}
		if _, err := content.FetchAll(ctx, r, desc); err != nil {
			t.Fatalf("fetching the docker schema 2 manifest as matr-reader: %v", err)
		}
	})
	t.Run("without", func(t *testing.T) {
		t.Parallel()
		zot := startZot(t, zotOptions{purpose: "nocompat-zot", noDockerCompat: true})
		_, err := pushSubjectsErr(t, zot.endpoint(t, zot.importer), "compat/docker")
		var er *errcode.ErrorResponse
		if !errors.As(err, &er) || er.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("pushing a docker schema 2 manifest without http.compat: %v, want 415 (zot changed its default; revisit decision K-108)", err)
		}
		if !strings.Contains(err.Error(), manifest.MediaTypeDockerManifest) {
			t.Fatalf("415 is not about the docker manifest media type: %v", err)
		}
	})
}

// pushSubjectsErr 推一个 OCI 镜像（必须成功）与一个 docker schema 2 镜像，返回后者的错误。
func pushSubjectsErr(t testing.TB, ep oci.Endpoint, repo string) (ocispec.Descriptor, error) {
	t.Helper()
	ctx := context.Background()
	r, err := ep.Repo(repo)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := oci.TarGz([]oci.File{{Name: "nonce", Mode: 0o644, Data: randomBytes(t, 16)}}, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(ocispec.Image{Platform: ocispec.Platform{OS: "linux", Architecture: "amd64"}, RootFS: ocispec.RootFS{Type: "layers"}})
	if err != nil {
		t.Fatal(err)
	}
	ld, err := oci.PushBlob(ctx, r, "application/vnd.docker.image.rootfs.diff.tar.gzip", layer)
	if err != nil {
		t.Fatal(err)
	}
	cd, err := oci.PushBlob(ctx, r, manifest.MediaTypeDockerImageConfig, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// OCI 的 manifest 在同一个仓库里能推：415 只针对 docker 的媒体类型，不是认证或路径的问题。
	ociLD, err := oci.PushBlob(ctx, r, ocispec.MediaTypeImageLayerGzip, layer)
	if err != nil {
		t.Fatal(err)
	}
	ociCD, err := oci.PushBlob(ctx, r, ocispec.MediaTypeImageConfig, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oci.PushManifest(ctx, r, ocispec.Manifest{Config: ociCD, Layers: []ocispec.Descriptor{ociLD}}); err != nil {
		t.Fatalf("OCI manifest: %v", err)
	}
	body, err := json.Marshal(struct {
		SchemaVersion int                  `json:"schemaVersion"`
		MediaType     string               `json:"mediaType"`
		Config        ocispec.Descriptor   `json:"config"`
		Layers        []ocispec.Descriptor `json:"layers"`
	}{2, manifest.MediaTypeDockerManifest, cd, []ocispec.Descriptor{ld}})
	if err != nil {
		t.Fatal(err)
	}
	return oci.PushBlob(ctx, r, manifest.MediaTypeDockerManifest, body)
}
