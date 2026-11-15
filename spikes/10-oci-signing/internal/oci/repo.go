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

package oci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/retry"
)

func specsVersioned() specs.Versioned { return specs.Versioned{SchemaVersion: 2} }

// FallbackTagRE 匹配 distribution-spec v1.1.1 的回退标签 `<算法>-<digest>`。
var FallbackTagRE = regexp.MustCompile(`^sha256-[0-9a-f]{64}$`)

// Target 是一个可读写、可列标签的仓库：远端仓库或本地 OCI layout。
type Target interface {
	oras.Target
	registry.TagLister
}

// Endpoint 描述一个远端仓库或一个本地 layout。
type Endpoint struct {
	// Registry 形如 host:port；为空时用 Layout。
	Registry string
	// Layout 是本地 OCI layout 目录（离线包的形态）。
	Layout string
	// PlainHTTP 用明文 HTTP 访问（验证环境里的仓库都不带 TLS）。
	PlainHTTP bool
	// User/Password 来自环境变量 OCISIGN_USER/OCISIGN_PASSWORD（只在 Harbor 上用）。
	User, Password string
}

// EndpointFromEnv 读取认证用的环境变量。
func EndpointFromEnv(reg, layout string) Endpoint {
	return Endpoint{Registry: reg, Layout: layout, PlainHTTP: os.Getenv("OCISIGN_TLS") != "1",
		User: os.Getenv("OCISIGN_USER"), Password: os.Getenv("OCISIGN_PASSWORD")}
}

func (e Endpoint) String() string {
	if e.Registry == "" {
		return "layout:" + e.Layout
	}
	return e.Registry
}

// Repo 打开端点里的一个仓库。
func (e Endpoint) Repo(name string) (Target, *remote.Repository, error) {
	if e.Registry == "" {
		st, err := oci.New(e.Layout + "/" + strings.ReplaceAll(name, "/", "_"))
		if err != nil {
			return nil, nil, err
		}
		return st, nil, nil
	}
	r, err := remote.NewRepository(e.Registry + "/" + name)
	if err != nil {
		return nil, nil, err
	}
	r.PlainHTTP = e.PlainHTTP
	// 目标仓库可能不允许删除（distribution 默认关闭删除）；旧的回退索引留给仓库的 GC。
	r.SkipReferrersGC = true
	r.Client = e.httpClient()
	return r, r, nil
}

// dialMap 读取 OCISIGN_DIAL_MAP（形如 "127.0.0.1:21080=v10-harbor-nginx:8080,..."）。
// 断网验签时验签进程跑在只连着隔离网络的容器里，Harbor 的令牌服务地址（realm）写的是宿主机端口，
// 用它把这个地址改拨到隔离网络里的容器名，其余地址照常拨号。
func dialMap() map[string]string {
	m := map[string]string{}
	for _, kv := range strings.Split(os.Getenv("OCISIGN_DIAL_MAP"), ",") {
		if a, b, ok := strings.Cut(strings.TrimSpace(kv), "="); ok {
			m[a] = b
		}
	}
	return m
}

func baseTransport() http.RoundTripper {
	m := dialMap()
	d := &net.Dialer{Timeout: 10 * time.Second}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if to, ok := m[addr]; ok {
			addr = to
		}
		return d.DialContext(ctx, network, addr)
	}
	return retry.NewTransport(t)
}

// httpClient 返回与 Repo 相同认证方式的 HTTP 客户端（也用于直接探测 Referrers API）。
func (e Endpoint) httpClient() remote.Client {
	c := &auth.Client{Client: &http.Client{Transport: baseTransport()}, Cache: auth.NewCache()}
	if e.User != "" {
		c.Credential = auth.StaticCredential(e.Registry, auth.Credential{Username: e.User, Password: e.Password})
	}
	return c
}

// ReferrersReport 分别记录经 Referrers API 与经回退标签各查到了什么。
type ReferrersReport struct {
	APIStatus      int                  `json:"apiStatus"` // 0 表示 layout，没有 API
	APIReferrers   []ocispec.Descriptor `json:"apiReferrers,omitempty"`
	FallbackTag    string               `json:"fallbackTag"`
	FallbackFound  bool                 `json:"fallbackFound"`
	FallbackItems  []ocispec.Descriptor `json:"fallbackReferrers,omitempty"`
	LayoutItems    []ocispec.Descriptor `json:"layoutReferrers,omitempty"`
	FallbackErrMsg string               `json:"fallbackErr,omitempty"`
}

// All 合并两条路查到的 referrer（按 digest 去重）。
func (r ReferrersReport) All() []ocispec.Descriptor {
	seen := map[digest.Digest]bool{}
	var out []ocispec.Descriptor
	for _, l := range [][]ocispec.Descriptor{r.APIReferrers, r.FallbackItems, r.LayoutItems} {
		for _, d := range l {
			if !seen[d.Digest] {
				seen[d.Digest] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// Source 说明签名是从哪条路取到的。
func (r ReferrersReport) Source() string {
	var s []string
	if len(r.APIReferrers) > 0 {
		s = append(s, "referrers-api")
	}
	if len(r.FallbackItems) > 0 {
		s = append(s, "fallback-tag")
	}
	if len(r.LayoutItems) > 0 {
		s = append(s, "layout")
	}
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, "+")
}

// Discover 先查 Referrers API，再查回退标签，两条路的结果都记下（RFC 0003 §4.6 的“发现”一行）。
func (e Endpoint) Discover(ctx context.Context, name string, subject ocispec.Descriptor) (ReferrersReport, error) {
	rep := ReferrersReport{FallbackTag: strings.Replace(subject.Digest.String(), ":", "-", 1)}
	t, _, err := e.Repo(name)
	if err != nil {
		return rep, err
	}
	if e.Registry == "" {
		gs, ok := t.(content.ReadOnlyGraphStorage)
		if !ok {
			return rep, errors.New("layout store has no graph")
		}
		refs, err := registry.Referrers(ctx, gs, subject, "")
		rep.LayoutItems = refs
		return rep, err
	}
	scheme := "https"
	if e.PlainHTTP {
		scheme = "http"
	}
	u := fmt.Sprintf("%s://%s/v2/%s/referrers/%s", scheme, e.Registry, name, subject.Digest)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Accept", ocispec.MediaTypeImageIndex)
	resp, err := e.httpClient().Do(req)
	if err != nil {
		return rep, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	rep.APIStatus = resp.StatusCode
	if resp.StatusCode == http.StatusOK {
		var idx ocispec.Index
		if err := json.Unmarshal(body, &idx); err == nil {
			rep.APIReferrers = idx.Manifests
		}
	}
	// 回退标签
	desc, err := t.Resolve(ctx, rep.FallbackTag)
	if err != nil {
		if !errors.Is(err, errdef.ErrNotFound) {
			rep.FallbackErrMsg = err.Error()
		}
		return rep, nil
	}
	rep.FallbackFound = true
	b, err := content.FetchAll(ctx, t, desc)
	if err != nil {
		rep.FallbackErrMsg = err.Error()
		return rep, nil
	}
	var idx ocispec.Index
	if err := json.Unmarshal(b, &idx); err != nil {
		rep.FallbackErrMsg = err.Error()
		return rep, nil
	}
	rep.FallbackItems = idx.Manifests
	return rep, nil
}

// ProbeReferrersAPI 探测目标仓库是否提供 Referrers API：200 且返回 index 即视为提供。
func (e Endpoint) ProbeReferrersAPI(ctx context.Context, name string, subject digest.Digest) (bool, int, error) {
	if e.Registry == "" {
		return false, 0, nil
	}
	scheme := "https"
	if e.PlainHTTP {
		scheme = "http"
	}
	u := fmt.Sprintf("%s://%s/v2/%s/referrers/%s", scheme, e.Registry, name, subject)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Accept", ocispec.MediaTypeImageIndex)
	resp, err := e.httpClient().Do(req)
	if err != nil {
		return false, 0, err
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	return resp.StatusCode == http.StatusOK && strings.HasPrefix(ct, ocispec.MediaTypeImageIndex), resp.StatusCode, nil
}

// Tags 列出仓库的全部标签。
func Tags(ctx context.Context, t registry.TagLister) ([]string, error) {
	var out []string
	err := t.Tags(ctx, "", func(tags []string) error {
		out = append(out, tags...)
		return nil
	})
	return out, err
}

// FetchJSON 按描述符取回内容（oras-go 按 digest 与大小核对）并解码。
func FetchJSON(ctx context.Context, f content.Fetcher, d ocispec.Descriptor, v any) ([]byte, error) {
	b, err := content.FetchAll(ctx, f, d)
	if err != nil {
		return nil, err
	}
	if v != nil {
		if err := json.Unmarshal(b, v); err != nil {
			return b, err
		}
	}
	return b, nil
}

// TagsPaged 直接调用 `/v2/<name>/tags/list?n=<n>`，按 Link 头翻页，返回每一页的标签。
// 用来确认标签列表接口与分页可用（RFC 0003 §5.1、附录 A 第 7 条）。layout 没有这个接口。
func (e Endpoint) TagsPaged(ctx context.Context, name string, n int) ([][]string, error) {
	if e.Registry == "" {
		return nil, errors.New("layout has no tags/list endpoint")
	}
	scheme := "https"
	if e.PlainHTTP {
		scheme = "http"
	}
	base := scheme + "://" + e.Registry
	next := fmt.Sprintf("/v2/%s/tags/list?n=%d", name, n)
	var pages [][]string
	for i := 0; next != "" && i < 1000; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+next, nil)
		resp, err := e.httpClient().Do(req)
		if err != nil {
			return pages, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return pages, fmt.Errorf("tags/list: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var tl struct {
			Tags []string `json:"tags"`
		}
		if err := json.Unmarshal(body, &tl); err != nil {
			return pages, err
		}
		pages = append(pages, tl.Tags)
		next = ""
		// Link: </v2/<name>/tags/list?last=x&n=1>; rel="next"（也可能是绝对地址）
		if l := resp.Header.Get("Link"); l != "" {
			if _, b, ok := strings.Cut(l, "<"); ok {
				if u, _, ok := strings.Cut(b, ">"); ok {
					next = u
					if strings.HasPrefix(next, "http://") || strings.HasPrefix(next, "https://") {
						rest := next[strings.Index(next, "//")+2:]
						if i := strings.Index(rest, "/"); i >= 0 {
							next = rest[i:]
						}
					}
				}
			}
		}
	}
	return pages, nil
}
