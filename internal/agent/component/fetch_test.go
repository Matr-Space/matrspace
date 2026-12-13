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

package component

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
)

// 测试用的 chart 制品，形状与 helm push 及发布工具推送的相同：config 是 Helm 的 config，一层 chart 内容。

const testChartRepo = "charts/e2e-probe"

func testChartTGZ(t testing.TB, name, version string) []byte {
	t.Helper()
	tgz, err := oci.TarGz([]oci.File{
		{Name: name + "/Chart.yaml", Data: fmt.Appendf(nil, "apiVersion: v2\nname: %s\nversion: %s\ntype: application\n", name, version)},
		{Name: name + "/values.yaml", Data: []byte("replicas: 1\n")},
		{Name: name + "/templates/configmap.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: probe\n")},
	}, ocitest.Epoch)
	if err != nil {
		t.Fatal(err)
	}
	return tgz
}

// chartParts 是推送一个 chart 制品的各部分，测试按需改动后由 push 推送。
type chartParts struct {
	tgz    []byte
	config ocispec.Descriptor
	layer  ocispec.Descriptor
	m      ocispec.Manifest
}

func newChartParts(t testing.TB, ctx context.Context, tgt oci.Target, version string) *chartParts {
	t.Helper()
	p := &chartParts{tgz: testChartTGZ(t, "e2e-probe", version)}
	cfg := fmt.Appendf(nil, `{"apiVersion":"v2","name":"e2e-probe","version":%q,"type":"application"}`, version)
	var err error
	if p.config, err = oci.PushBlob(ctx, tgt, oci.MediaTypeHelmConfig, cfg); err != nil {
		t.Fatal(err)
	}
	if p.layer, err = oci.PushBlob(ctx, tgt, oci.MediaTypeHelmChart, p.tgz); err != nil {
		t.Fatal(err)
	}
	p.m = ocispec.Manifest{
		Config:      p.config,
		Layers:      []ocispec.Descriptor{p.layer},
		Annotations: map[string]string{ocispec.AnnotationTitle: "e2e-probe", ocispec.AnnotationVersion: version},
	}
	return p
}

// push 推送 manifest（PushManifest 补上 schemaVersion 2 与 image manifest 的 mediaType）。
func (p *chartParts) push(t testing.TB, ctx context.Context, tgt oci.Target) ocispec.Descriptor {
	t.Helper()
	d, err := oci.PushManifest(ctx, tgt, p.m)
	if err != nil {
		t.Fatal(err)
	}
	return ocispec.Descriptor{MediaType: d.MediaType, Digest: d.Digest, Size: d.Size}
}

// pushTestChart 推送一个合规的 chart 制品，返回 manifest 的描述符与 chart 内容。
func pushTestChart(t testing.TB, ep oci.Endpoint, repo, version string) (ocispec.Descriptor, []byte) {
	t.Helper()
	ctx := context.Background()
	tgt, err := ep.Repo(repo)
	if err != nil {
		t.Fatal(err)
	}
	p := newChartParts(t, ctx, tgt, version)
	return p.push(t, ctx, tgt), p.tgz
}

func refOf(d ocispec.Descriptor) ChartRef {
	return ChartRef{Repository: testChartRepo, Digest: d.Digest.String()}
}

func TestFetchChart(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		ep   func(t *testing.T) oci.Endpoint
	}{
		{"layout", func(t *testing.T) oci.Endpoint { return ocitest.NewLayout(t) }},
		{"registry", func(t *testing.T) oci.Endpoint { return ocitest.NewRegistry(t, true).Endpoint(t, "matrspace") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ep := c.ep(t)
			desc, tgz := pushTestChart(t, ep, testChartRepo, "0.1.0")
			a, b, err := FetchChart(ctx, ep, refOf(desc))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b, tgz) {
				t.Fatal("archive differs from the pushed chart")
			}
			if a.Manifest.Digest != desc.Digest || a.Manifest.Size != desc.Size || a.Manifest.MediaType != ocispec.MediaTypeImageManifest {
				t.Fatalf("manifest descriptor %+v, want %+v", a.Manifest, desc)
			}
			if a.Chart.MediaType != oci.MediaTypeHelmChart || a.Config.MediaType != oci.MediaTypeHelmConfig || a.Provenance != nil {
				t.Fatalf("artifact %+v", a)
			}
		})
	}
}

// Helm 4 的 helm push（pkg/registry 的 tagManifest）写的 manifest 不带 mediaType 与 artifactType，只在推送
// 时以 Content-Type 声明 image manifest。这样的 chart 也要取得到，远端仓库与 layout 都一样。
func TestFetchChartHelmPushShape(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		ep   func(t *testing.T) oci.Endpoint
	}{
		{"layout", func(t *testing.T) oci.Endpoint { return ocitest.NewLayout(t) }},
		{"registry", func(t *testing.T) oci.Endpoint { return ocitest.NewRegistry(t, true).Endpoint(t, "matrspace") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ep := c.ep(t)
			tgt, err := ep.Repo(testChartRepo)
			if err != nil {
				t.Fatal(err)
			}
			p := newChartParts(t, ctx, tgt, "0.1.0")
			// 与 tagManifest 相同：只填 schemaVersion、config、layers 与 annotations。
			b, err := json.Marshal(ocispec.Manifest{
				Versioned:   specs.Versioned{SchemaVersion: 2},
				Config:      p.m.Config,
				Layers:      p.m.Layers,
				Annotations: p.m.Annotations,
			})
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte(`"mediaType":"`+ocispec.MediaTypeImageManifest)) || bytes.Contains(b, []byte("artifactType")) {
				t.Fatalf("precondition: the Helm-shaped manifest must not carry mediaType or artifactType: %s", b)
			}
			desc, err := oci.PushBlob(ctx, tgt, ocispec.MediaTypeImageManifest, b)
			if err != nil {
				t.Fatal(err)
			}
			a, archive, err := FetchChart(ctx, ep, refOf(desc))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(archive, p.tgz) || a.Manifest.MediaType != ocispec.MediaTypeImageManifest || a.Manifest.Digest != desc.Digest {
				t.Fatalf("artifact %+v", a)
			}
		})
	}
}

// 先取 manifest、验签之后再取内容层：ResolveChart 不取 chart 内容。
func TestResolveChartDoesNotFetchTheLayer(t *testing.T) {
	ctx := context.Background()
	reg := ocitest.NewRegistry(t, true)
	ep := reg.Endpoint(t, "matrspace")
	desc, _ := pushTestChart(t, ep, testChartRepo, "0.1.0")
	before := len(reg.Requests())
	a, err := ResolveChart(ctx, ep, refOf(desc))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reg.Requests()[before:] {
		if strings.Contains(r, "/blobs/") {
			t.Fatalf("ResolveChart fetched a blob: %s", r)
		}
	}
	if _, err := a.FetchArchive(ctx); err != nil {
		t.Fatal(err)
	}
	var blobGets int
	for _, r := range reg.Requests()[before:] {
		if strings.HasPrefix(r, "GET ") && strings.HasSuffix(r, "/blobs/"+a.Chart.Digest.String()) {
			blobGets++
		}
	}
	if blobGets != 1 {
		t.Fatalf("chart layer fetched %d times, want 1", blobGets)
	}
	if _, err := (&ChartArtifact{}).FetchArchive(ctx); err == nil {
		t.Fatal("FetchArchive of a zero ChartArtifact succeeded")
	}
}

// 每条形状规则一个失败的例子（实现规格 components §13.1 “fetch”）。
func TestFetchChartRejectsShapes(t *testing.T) {
	ctx := context.Background()
	ep := ocitest.NewLayout(t)
	tgt, err := ep.Repo(testChartRepo)
	if err != nil {
		t.Fatal(err)
	}
	blob := func(mediaType string, data []byte) ocispec.Descriptor {
		d, err := oci.PushBlob(ctx, tgt, mediaType, data)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	cases := []struct {
		name   string
		mutate func(p *chartParts)
		match  string
	}{
		{"two chart layers", func(p *chartParts) {
			p.m.Layers = append(p.m.Layers, blob(oci.MediaTypeHelmChart, testChartTGZ(t, "other", "0.1.0")))
		}, "2 chart content layers"},
		{"no chart layer", func(p *chartParts) {
			p.m.Layers = []ocispec.Descriptor{blob(MediaTypeHelmProvenance, []byte("prov"))}
		}, "0 chart content layers"},
		{"no layers", func(p *chartParts) { p.m.Layers = nil }, "0 chart content layers"},
		{"two provenance layers", func(p *chartParts) {
			p.m.Layers = append(p.m.Layers, blob(MediaTypeHelmProvenance, []byte("a")), blob(MediaTypeHelmProvenance, []byte("b")))
		}, "more than one provenance layer"},
		{"foreign layer", func(p *chartParts) {
			p.m.Layers = append(p.m.Layers, blob("application/vnd.oci.image.layer.v1.tar+gzip", []byte("x")))
		}, "which a Helm chart does not carry"},
		{"empty config", func(p *chartParts) { p.m.Config = blob(oci.MediaTypeEmpty, []byte("{}")) }, "config mediaType"},
		{"image config", func(p *chartParts) {
			p.m.Config = blob(ocispec.MediaTypeImageConfig, []byte(`{"architecture":"amd64","os":"linux","rootfs":{"type":"layers","diff_ids":[]}}`))
		}, "config mediaType"},
		{"other artifactType", func(p *chartParts) { p.m.ArtifactType = oci.ArtifactTypeDocs }, "is not a Helm chart"},
		{"chart layer over the limit", func(p *chartParts) {
			// 只写描述符、不推内容：大小在取之前就被拒绝。
			p.m.Layers[0] = ocispec.Descriptor{MediaType: oci.MediaTypeHelmChart, Digest: digest.FromString("big"), Size: MaxChartBytes + 1}
		}, "chart layer is 10485761 bytes"},
		{"empty chart layer", func(p *chartParts) { p.m.Layers[0] = blob(oci.MediaTypeHelmChart, nil) }, "chart layer is 0 bytes"},
		{"layer with urls", func(p *chartParts) { p.m.Layers[0].URLs = []string{"https://elsewhere.example/chart.tgz"} }, "carries urls"},
		{"sha512 layer", func(p *chartParts) {
			p.m.Layers[0].Digest = digest.SHA512.FromBytes(p.tgz)
		}, "is not sha256"},
		{"negative size", func(p *chartParts) { p.m.Layers[0].Size = -1 }, "negative size"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newChartParts(t, ctx, tgt, "0.1.0")
			c.mutate(p)
			desc := p.push(t, ctx, tgt)
			_, _, err := FetchChart(ctx, ep, refOf(desc))
			if !errors.Is(err, ErrChartInvalid) || errors.Is(err, ErrChartFetch) {
				t.Fatalf("error %v, want ErrChartInvalid only", err)
			}
			if !strings.Contains(err.Error(), c.match) {
				t.Fatalf("error %q, want it to contain %q", err, c.match)
			}
		})
	}

	// 有一层 provenance、artifactType 写成 Helm config 的类型都合规。
	p := newChartParts(t, ctx, tgt, "0.2.0")
	p.m.ArtifactType = oci.MediaTypeHelmConfig
	p.m.Layers = append(p.m.Layers, blob(MediaTypeHelmProvenance, []byte("prov")))
	a, b, err := FetchChart(ctx, ep, refOf(p.push(t, ctx, tgt)))
	if err != nil {
		t.Fatal(err)
	}
	if a.Provenance == nil || a.Provenance.MediaType != MediaTypeHelmProvenance || !bytes.Equal(b, p.tgz) {
		t.Fatalf("chart with provenance: %+v", a)
	}
}

func TestFetchChartRejectsManifestLevel(t *testing.T) {
	ctx := context.Background()
	ep := ocitest.NewLayout(t)
	tgt, err := ep.Repo(testChartRepo)
	if err != nil {
		t.Fatal(err)
	}
	p := newChartParts(t, ctx, tgt, "0.1.0")
	raw := func(mutate func(m map[string]any)) ocispec.Descriptor {
		b, err := json.Marshal(p.m)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		m["schemaVersion"], m["mediaType"] = 2, ocispec.MediaTypeImageManifest
		mutate(m)
		if b, err = json.Marshal(m); err != nil {
			t.Fatal(err)
		}
		d, err := oci.PushBlob(ctx, tgt, ocispec.MediaTypeImageManifest, b)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	idx, err := oci.PushIndex(ctx, tgt, ocispec.Index{Manifests: []ocispec.Descriptor{}})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		desc  ocispec.Descriptor
		match string
	}{
		{"index instead of manifest", idx, "has media type \"application/vnd.oci.image.index.v1+json\""},
		{"schema version 1", raw(func(m map[string]any) { m["schemaVersion"] = 1 }), "schemaVersion 1"},
		{"manifest mediaType field", raw(func(m map[string]any) { m["mediaType"] = "application/vnd.docker.distribution.manifest.v2+json" }), "manifest mediaType"},
		// 文档里不写 mediaType 时，带 manifests 的是 image index，不当作 manifest 读。
		{"index body without mediaType", raw(func(m map[string]any) {
			delete(m, "mediaType")
			m["manifests"] = []any{}
		}), "it is an image index"},
		{"manifests next to the manifest mediaType", raw(func(m map[string]any) { m["manifests"] = nil }), "it is an image index"},
		{"manifest over the limit", raw(func(m map[string]any) {
			m["annotations"] = map[string]string{"padding": strings.Repeat("x", MaxChartManifestBytes)}
		}), "limit 65536"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := FetchChart(ctx, ep, ChartRef{Repository: testChartRepo, Digest: c.desc.Digest.String()})
			if !errors.Is(err, ErrChartInvalid) || !strings.Contains(err.Error(), c.match) {
				t.Fatalf("error %v, want ErrChartInvalid containing %q", err, c.match)
			}
		})
	}
}

func TestChartRefValidate(t *testing.T) {
	good := ChartRef{Repository: "charts/e2e-probe", Digest: "sha256:" + strings.Repeat("0", 64)}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	// 仓库名按 OCI distribution 的写法，与 BD 的 CRD 相同：分隔符还有 __ 与连续的 -。
	for _, repo := range []string{"charts/a--b", "charts/a__b", "charts/a---b", "charts/a.b_c-d", "a", "team/charts/e2e-probe"} {
		if err := (ChartRef{Repository: repo, Digest: good.Digest}).Validate(); err != nil {
			t.Errorf("Validate(%q) = %v, want accepted", repo, err)
		}
	}
	for _, r := range []ChartRef{
		{Repository: "", Digest: good.Digest},
		{Repository: "charts/a___b", Digest: good.Digest},
		{Repository: "charts/a._b", Digest: good.Digest},
		{Repository: "charts/a-", Digest: good.Digest},
		{Repository: "charts/-a", Digest: good.Digest},
		{Repository: "charts/", Digest: good.Digest},
		{Repository: "Charts/e2e", Digest: good.Digest},
		{Repository: "/charts/e2e", Digest: good.Digest},
		{Repository: "charts/e2e:tag", Digest: good.Digest},
		{Repository: "charts/e2e@sha256", Digest: good.Digest},
		{Repository: "charts//e2e", Digest: good.Digest},
		{Repository: "../charts", Digest: good.Digest},
		{Repository: strings.Repeat("a", 256), Digest: good.Digest},
		{Repository: good.Repository, Digest: ""},
		{Repository: good.Repository, Digest: "0.1.0"},
		{Repository: good.Repository, Digest: "sha512:" + strings.Repeat("0", 128)},
		{Repository: good.Repository, Digest: "sha256:" + strings.Repeat("A", 64)},
	} {
		if err := r.Validate(); !errors.Is(err, ErrChartInvalid) {
			t.Errorf("Validate(%+v) = %v, want ErrChartInvalid", r, err)
		}
		if _, err := ResolveChart(context.Background(), ocitest.NewLayout(t), r); !errors.Is(err, ErrChartInvalid) {
			t.Errorf("ResolveChart(%+v) = %v, want ErrChartInvalid", r, err)
		}
	}
}

// 取不到（不存在、传输错误）与内容不对分开：前者重试可能好转，后者不会。
func TestFetchChartErrorClasses(t *testing.T) {
	ctx := context.Background()

	t.Run("not found", func(t *testing.T) {
		for name, ep := range map[string]oci.Endpoint{
			"layout":   ocitest.NewLayout(t),
			"registry": ocitest.NewRegistry(t, true).Endpoint(t, "matrspace"),
		} {
			_, err := ResolveChart(ctx, ep, ChartRef{Repository: testChartRepo, Digest: digest.FromString("absent").String()})
			if !errors.Is(err, ErrChartFetch) || errors.Is(err, ErrChartInvalid) || !strings.Contains(err.Error(), "not found") {
				t.Fatalf("%s: %v, want ErrChartFetch (not found)", name, err)
			}
		}
	})

	t.Run("registry unreachable", func(t *testing.T) {
		reg := ocitest.NewRegistry(t, true)
		ep := reg.Endpoint(t, "matrspace")
		desc, _ := pushTestChart(t, ep, testChartRepo, "0.1.0")
		reg.Close()
		_, err := ResolveChart(ctx, ep, refOf(desc))
		if !errors.Is(err, ErrChartFetch) || errors.Is(err, ErrChartInvalid) {
			t.Fatalf("%v, want ErrChartFetch", err)
		}
	})

	t.Run("remote short read is retried, not invalid", func(t *testing.T) {
		var layer string
		reg := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, Wrap: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && layer != "" && strings.HasSuffix(r.URL.Path, "/blobs/"+layer) {
					// 应答头说的是完整大小，只写一半就结束：客户端读到意外的 EOF。
					w.Header().Set("Content-Length", "100")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(make([]byte, 50))
					return
				}
				next.ServeHTTP(w, r)
			})
		}})
		ep := reg.Endpoint(t, "matrspace")
		desc, _ := pushTestChart(t, ep, testChartRepo, "0.1.0")
		a, err := ResolveChart(ctx, ep, refOf(desc))
		if err != nil {
			t.Fatal(err)
		}
		layer = a.Chart.Digest.String()
		if _, err := a.FetchArchive(ctx); !errors.Is(err, ErrChartFetch) || errors.Is(err, ErrChartInvalid) {
			t.Fatalf("%v, want ErrChartFetch", err)
		}
	})

	// layout（离线包）里被改过、被截断的内容重试也不会好转，算内容不对。
	for _, c := range []struct {
		name  string
		write func(b []byte) []byte
	}{
		{"tampered layer", func(b []byte) []byte { b = bytes.Clone(b); b[len(b)/2] ^= 0xff; return b }},
		{"truncated layer", func(b []byte) []byte { return b[:len(b)/2] }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ep := ocitest.NewLayout(t)
			desc, tgz := pushTestChart(t, ep, testChartRepo, "0.1.0")
			a, err := ResolveChart(ctx, ep, refOf(desc))
			if err != nil {
				t.Fatal(err)
			}
			// layout 里的 blob 是只读文件：先删再写。
			path := filepath.Join(ep.Layout, "blobs", "sha256", a.Chart.Digest.Encoded())
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, c.write(tgz), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := a.FetchArchive(ctx); !errors.Is(err, ErrChartInvalid) {
				t.Fatalf("%v, want ErrChartInvalid", err)
			}
		})
	}
}

// 仓库可以返回任何字节（只要 digest 对得上）：解码失败的也要归为内容不对。
func TestParseChartManifestUndecodable(t *testing.T) {
	for _, b := range []string{``, `x`, `[]`, `{"schemaVersion":"2"}`, `{"schemaVersion":2,"config":"x"}`, `{"schemaVersion":2,"layers":{}}`} {
		if _, _, _, err := parseChartManifest([]byte(b)); err == nil {
			t.Errorf("parseChartManifest(%q) accepted", b)
		}
	}
}

// chart manifest 来自仓库、不受信：解析不能崩溃，接受的 manifest 一定合乎各条形状规则。
func FuzzParseChartManifest(f *testing.F) {
	ctx := context.Background()
	ep := ocitest.NewLayout(f)
	tgt, err := ep.Repo(testChartRepo)
	if err != nil {
		f.Fatal(err)
	}
	p := newChartParts(f, ctx, tgt, "0.1.0")
	p.m.SchemaVersion = 2
	p.m.MediaType = ocispec.MediaTypeImageManifest
	good, err := json.Marshal(p.m)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	p.m.Layers = append(p.m.Layers, ocispec.Descriptor{MediaType: MediaTypeHelmProvenance, Digest: digest.FromString("p"), Size: 1})
	withProv, err := json.Marshal(p.m)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(withProv)
	f.Add([]byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","layers":null}`))
	// helm push 的形状：不写 mediaType。
	p.m.MediaType = ""
	helmShaped, err := json.Marshal(p.m)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(helmShaped)
	f.Add([]byte(`{"schemaVersion":2,"manifests":[]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, b []byte) {
		cfg, chart, prov, err := parseChartManifest(b)
		if err != nil {
			return
		}
		var m ocispec.Manifest
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("accepted bytes that do not decode: %v", err)
		}
		if m.SchemaVersion != 2 || (m.MediaType != "" && m.MediaType != ocispec.MediaTypeImageManifest) || cfg.MediaType != oci.MediaTypeHelmConfig {
			t.Fatalf("accepted manifest %+v", m)
		}
		var idx struct {
			Manifests json.RawMessage `json:"manifests"`
		}
		if err := json.Unmarshal(b, &idx); err != nil || idx.Manifests != nil {
			t.Fatalf("accepted a document with a manifests field: %s", idx.Manifests)
		}
		if chart.MediaType != oci.MediaTypeHelmChart || chart.Size <= 0 || chart.Size > MaxChartBytes || chart.Digest.Algorithm() != digest.SHA256 || len(chart.URLs) != 0 {
			t.Fatalf("accepted chart layer %+v", chart)
		}
		if chart.Digest.Validate() != nil {
			t.Fatalf("accepted chart digest %q", chart.Digest)
		}
		n := 0
		for _, l := range m.Layers {
			switch l.MediaType {
			case oci.MediaTypeHelmChart:
				n++
			case MediaTypeHelmProvenance:
			default:
				t.Fatalf("accepted layer type %q", l.MediaType)
			}
		}
		if n != 1 || (prov != nil && prov.MediaType != MediaTypeHelmProvenance) {
			t.Fatalf("accepted %d chart layers, provenance %+v", n, prov)
		}
	})
}
