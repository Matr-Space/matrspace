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
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/registry"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/retry"

	"matrspace.com/matrspace/internal/version"
)

// LayoutScheme 是本地 OCI layout 端点的前缀：oci-layout:<目录>。
const LayoutScheme = "oci-layout:"

// Target 是一个可读写、可列标签的仓库：远端仓库或 layout 里的一个 <repo>。
type Target interface {
	oras.Target
	registry.TagLister
}

// ErrEndpointNotInitialized 表示 Endpoint 不是由 NewLayout、NewRegistry 或 ParseEndpoint 构造的。
var ErrEndpointNotInitialized = errors.New("oci: endpoint not initialized (use NewLayout, NewRegistry or ParseEndpoint)")

// Endpoint 是一个远端仓库前缀或一个本地 OCI layout。按值传递；同一个端点的各个副本共享 layout 的存储、
// HTTP 客户端与各仓库 Referrers API 的探测结果，所以只能由 NewLayout、NewRegistry 或 ParseEndpoint 构造。
type Endpoint struct {
	// Registry 是 host[:port]；为空时是 layout 端点。
	Registry string
	// Prefix 是仓库路径前缀（如 matrspace），仓库 r 的路径是 <Prefix>/<r>；layout 端点不用。
	Prefix string
	// Layout 是 OCI layout 目录（含 oci-layout 与 index.json）。
	Layout string
	// PlainHTTP 用明文 HTTP 访问仓库（只用于测试与 kind 的本地仓库）。
	PlainHTTP bool

	state *endpointState
}

type endpointState struct {
	// layout 端点：整个目录共用一个 oci.Store。index.json 由它在每次推送 manifest 与打标签时重写，
	// 两个 Store 同时写同一个目录会互相覆盖，所以必须共享。
	store *oci.Store
	// 远端端点：带认证、重试与 TLS 设置的 HTTP 客户端。
	client remote.Client

	mu sync.Mutex
	// referrersAPI 记下每个仓库（完整路径）探测到的 Referrers API 能力。
	referrersAPI map[string]bool
}

// EndpointOptions 是构造端点的选项，对应 matrctl 的 --<方向>-* 参数。
type EndpointOptions struct {
	// PlainHTTP 用明文 HTTP。
	PlainHTTP bool
	// CAFile 是校验仓库证书用的 CA（PEM）；与 RootCAs 都为空时用系统的根证书。
	CAFile string
	// RootCAs 是程序内已有的 CA 池（例如主机代理从平台 PKI 拿到的根），与 CAFile 二选一。
	RootCAs *x509.CertPool
	// Username 与 PasswordFile 给出 basic 认证（口令从文件读，避免出现在进程参数里）。
	Username     string
	PasswordFile string
	// DockerConfig 是 docker 的 config.json，按其中的凭据访问仓库。
	DockerConfig string
	// Credential 是程序内给出凭据的函数（例如从 Secret 读）。Username、DockerConfig、Credential 三者
	// 只能给一种。
	Credential auth.CredentialFunc
	// UserAgent 默认是 matrspace/<版本>。
	UserAgent string
	// CreateLayout 为真时 oci-layout:<目录> 不存在就创建（作为复制目标时）。
	CreateLayout bool
}

// ParseEndpoint 解析端点：
//   - oci-layout:<目录>：OCI layout；
//   - 一个已存在的目录：离线包目录，用其中的 oci/；
//   - <host[:port]>[/<前缀>]：远端仓库。
func ParseEndpoint(s string, o EndpointOptions) (Endpoint, error) {
	if s == "" {
		return Endpoint{}, errors.New("oci: empty endpoint")
	}
	if dir, ok := strings.CutPrefix(s, LayoutScheme); ok {
		return NewLayout(dir, o.CreateLayout)
	}
	if fi, err := os.Stat(s); err == nil && fi.IsDir() {
		dir := filepath.Join(s, "oci")
		if _, err := os.Stat(filepath.Join(dir, ocispec.ImageLayoutFile)); err != nil {
			return Endpoint{}, fmt.Errorf("oci: %s is a directory but not a package (no oci/%s); use %s<dir> for a bare layout", s, ocispec.ImageLayoutFile, LayoutScheme)
		}
		return NewLayout(dir, false)
	}
	host, prefix, _ := strings.Cut(s, "/")
	return NewRegistry(host, prefix, o)
}

// NewLayout 打开 dir 里的 OCI layout。create 为假时 dir 必须已是 layout。
func NewLayout(dir string, create bool) (Endpoint, error) {
	if dir == "" {
		return Endpoint{}, errors.New("oci: empty layout directory")
	}
	if !create {
		if _, err := os.Stat(filepath.Join(dir, ocispec.ImageLayoutFile)); err != nil {
			return Endpoint{}, fmt.Errorf("oci: %s is not an OCI layout: %w", dir, err)
		}
	}
	st, err := oci.New(dir)
	if err != nil {
		return Endpoint{}, fmt.Errorf("oci: open layout %s: %w", dir, err)
	}
	return Endpoint{Layout: dir, state: &endpointState{store: st, referrersAPI: map[string]bool{}}}, nil
}

// NewRegistry 构造远端仓库端点。prefix 可以为空。
func NewRegistry(host, prefix string, o EndpointOptions) (Endpoint, error) {
	ref := registry.Reference{Registry: host}
	if err := ref.ValidateRegistry(); err != nil {
		return Endpoint{}, fmt.Errorf("oci: %q is neither a package directory nor <host[:port]>/<prefix>: %w", host+"/"+prefix, err)
	}
	prefix = strings.Trim(prefix, "/")
	if prefix != "" {
		// 前缀与仓库名合起来才是完整路径；用一个占位的仓库名校验前缀本身的写法。
		ref.Repository = prefix + "/x"
		if err := ref.ValidateRepository(); err != nil {
			return Endpoint{}, fmt.Errorf("oci: invalid repository prefix %q: %w", prefix, err)
		}
	}
	client, err := newClient(host, o)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{
		Registry:  host,
		Prefix:    prefix,
		PlainHTTP: o.PlainHTTP,
		state:     &endpointState{client: client, referrersAPI: map[string]bool{}},
	}, nil
}

func newClient(host string, o EndpointOptions) (remote.Client, error) {
	// 自己建传输而不是复制 http.DefaultTransport：后者可能被别的代码换掉（测试里就会），
	// 仓库访问的代理、超时与 TLS 设置不应随之改变。
	base := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	pool := o.RootCAs
	if o.CAFile != "" {
		if pool != nil {
			return nil, errors.New("oci: CA file and CA pool are mutually exclusive")
		}
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("oci: read CA file: %w", err)
		}
		pool = x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("oci: no certificate found in %s", o.CAFile)
		}
	}
	if pool != nil {
		base.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	ua := o.UserAgent
	if ua == "" {
		ua = "matrspace/" + version.Get().GitVersion
	}
	c := &auth.Client{
		Client: &http.Client{Transport: retry.NewTransport(base)},
		Header: http.Header{"User-Agent": {ua}},
		Cache:  auth.NewCache(),
	}
	sources := 0
	for _, set := range []bool{o.Username != "", o.DockerConfig != "", o.Credential != nil} {
		if set {
			sources++
		}
	}
	switch {
	case sources > 1:
		return nil, errors.New("oci: username, docker config and credential function are mutually exclusive")
	case o.PasswordFile != "" && o.Username == "":
		return nil, errors.New("oci: password file given without a username")
	case o.Credential != nil:
		c.Credential = o.Credential
	case o.Username != "":
		if o.PasswordFile == "" {
			return nil, errors.New("oci: username given without a password file")
		}
		b, err := os.ReadFile(o.PasswordFile)
		if err != nil {
			return nil, fmt.Errorf("oci: read password file: %w", err)
		}
		c.Credential = auth.StaticCredential(host, auth.Credential{
			Username: o.Username,
			Password: strings.TrimRight(string(b), "\r\n"),
		})
	case o.DockerConfig != "":
		st, err := credentials.NewStore(o.DockerConfig, credentials.StoreOptions{})
		if err != nil {
			return nil, fmt.Errorf("oci: load docker config: %w", err)
		}
		c.Credential = credentials.Credential(st)
	}
	return c, nil
}

// String 返回端点的写法，可再交给 ParseEndpoint。
func (e Endpoint) String() string {
	if e.Registry == "" {
		return LayoutScheme + e.Layout
	}
	if e.Prefix == "" {
		return e.Registry
	}
	return e.Registry + "/" + e.Prefix
}

// IsLayout 表示端点是本地 OCI layout。
func (e Endpoint) IsLayout() bool { return e.Registry == "" }

// RepoPath 返回仓库 r 在仓库里的完整路径（layout 端点就是 r 本身）。
func (e Endpoint) RepoPath(r string) string {
	if e.IsLayout() || e.Prefix == "" {
		return r
	}
	return path.Join(e.Prefix, r)
}

// RepoRef 返回仓库 r 便于人读的位置，用于报告。
func (e Endpoint) RepoRef(r string) string {
	if e.IsLayout() {
		return LayoutScheme + e.Layout + "#" + r
	}
	return e.Registry + "/" + e.RepoPath(r)
}

// Repo 打开端点里的仓库 r。远端仓库已探测过 Referrers API 时，把结果告诉 oras-go，
// 由它决定推送带 subject 的 manifest 时是否维护回退标签。
func (e Endpoint) Repo(r string) (Target, error) {
	if e.state == nil {
		return nil, ErrEndpointNotInitialized
	}
	if r == "" {
		return nil, errors.New("oci: empty repository name")
	}
	if e.IsLayout() {
		if strings.Contains(r, ":") || strings.Contains(r, "@") {
			return nil, fmt.Errorf("oci: invalid repository name %q", r)
		}
		return &layoutRepo{store: e.state.store, repo: r}, nil
	}
	rr, err := e.newRemote(r)
	if err != nil {
		return nil, err
	}
	if ok, known := e.referrersCapability(r); known {
		if err := rr.SetReferrersCapability(ok); err != nil {
			return nil, err
		}
	}
	return rr, nil
}

// newRemote 返回一个全新的 remote.Repository（Referrers API 的状态未知）。
func (e Endpoint) newRemote(r string) (*remote.Repository, error) {
	rr, err := remote.NewRepository(e.Registry + "/" + e.RepoPath(r))
	if err != nil {
		return nil, fmt.Errorf("oci: %w", err)
	}
	rr.Client = e.state.client
	rr.PlainHTTP = e.PlainHTTP
	// 目标仓库可能不允许删除（distribution 默认关闭删除）；被替换的旧回退索引留给仓库自己的 GC。
	rr.SkipReferrersGC = true
	return rr, nil
}

func (e Endpoint) referrersCapability(r string) (ok, known bool) {
	e.state.mu.Lock()
	defer e.state.mu.Unlock()
	ok, known = e.state.referrersAPI[e.RepoPath(r)]
	return ok, known
}

func (e Endpoint) setReferrersCapability(r string, ok bool) {
	e.state.mu.Lock()
	defer e.state.mu.Unlock()
	e.state.referrersAPI[e.RepoPath(r)] = ok
}

// Resolve 把仓库 r 里的引用（标签或 digest）解析成描述符。
func (e Endpoint) Resolve(ctx context.Context, r, reference string) (ocispec.Descriptor, error) {
	t, err := e.Repo(r)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	return t.Resolve(ctx, reference)
}
