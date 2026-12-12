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

// Package backend 是网关访问指标后端（VictoriaMetrics 单机版，Helm 发布 observability，命名空间
// matr-ext-observability）的唯一客户端（v0.3.0 实现规格 X2 §4.1）。
//
// 为什么单独成包、接口这么窄：后端没有自己的租户隔离，谁能向它发任意请求，谁就能读写任意集群的
// 指标（总体设计 4.1 硬约束 5）。所以这里只提供三个操作，各对应一个固定路径：
//
//   - Write：POST /api/v1/write，请求体是 write 包改写过的 Prometheus 远程写入 1.0 报文；
//   - Query：POST /api/v1/query；
//   - QueryRange：POST /api/v1/query_range。
//
// 没有通用转发，也不抄调用方的任何请求头。查询都带 extra_label=cluster_id=<ID>：查询模板本身已给
// 每个选择器写了 cluster_id 匹配（catalog 的静态检查），这是后端执行的第二层、独立的过滤；集群 ID
// 为空时拒绝发出，不会发出不带集群过滤的查询。
//
// 凭据：后端要求基本认证（-httpAuth.*），用户名与密码在 Secret observability-backend-auth 的
// username、password 两个键里，只有网关的 ServiceAccount 读得到（chart 的 resourceNames Role）。
// 本包第一次用到时读 Secret，之后每 60 秒、以及后端回 401 时（至多每 10 秒一次）重读；Secret 不在
// 或内容不合法时每次调用都返回 ErrUnavailable，不退回任何默认凭据（决定 OB-13 失败即关闭）。凭据
// 不经命令行、环境变量与日志。
package backend

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// WritePath、QueryPath、QueryRangePath 是本包请求的全部路径。
	WritePath      = "/api/v1/write"
	QueryPath      = "/api/v1/query"
	QueryRangePath = "/api/v1/query_range"

	// DefaultQueryTimeout 与 DefaultWriteTimeout 是单次请求的默认超时。
	DefaultQueryTimeout = 30 * time.Second
	DefaultWriteTimeout = 10 * time.Second

	// UsernameKey 与 PasswordKey 是凭据 Secret 里的两个键。
	UsernameKey = "username"
	PasswordKey = "password"

	// MaxResponseBytes 是查询响应体的上限（8 MiB）。固定查询的结果远小于它；超过时按后端出错处理，
	// 不读进内存。
	MaxResponseBytes = 8 << 20

	// credentialRefresh 是凭据的定期重读间隔；credentialRetry 是 Secret 不在、内容不合法或读失败之后
	// 的重试间隔，也是后端回 401 时强制重读的最小间隔。
	credentialRefresh = 60 * time.Second
	credentialRetry   = 10 * time.Second
	// secretGetTimeout 限制一次读 Secret 的时间：读 Secret 时持锁，其他调用在等它。
	secretGetTimeout = 5 * time.Second
	// maxErrorBytes 是从后端的错误响应里留下的字节数，只用于日志与错误信息。
	maxErrorBytes = 512
)

var (
	// ErrUnavailable 表示后端现在不能用：凭据 Secret 不在或内容不合法，或连不上后端（连接错误、
	// 超时）。连接错误同时包着原始错误，errors.Is(err, context.DeadlineExceeded) 仍然成立。
	ErrUnavailable = errors.New("observability backend unavailable")
	// ErrBadResponse 表示后端的响应不合预期：不是合法的 JSON、形状不对或 status 不是 success。
	ErrBadResponse = errors.New("observability backend returned a malformed response")
	// ErrResponseTooLarge 表示查询响应超过 MaxResponseBytes；它同时是 ErrBadResponse。
	ErrResponseTooLarge = fmt.Errorf("%w: response exceeds %d bytes", ErrBadResponse, MaxResponseBytes)
)

// StatusError 是后端回的非 2xx 状态。Message 取自响应体（Prometheus 查询 API 的 error 字段，或
// 写入响应的正文），截到 512 字节，只用于日志，不原样返回给用户（硬约束 5）。
type StatusError struct {
	Code      int
	ErrorType string
	Message   string
}

func (e *StatusError) Error() string {
	if e.ErrorType != "" {
		return fmt.Sprintf("observability backend returned HTTP %d (%s): %s", e.Code, e.ErrorType, e.Message)
	}
	return fmt.Sprintf("observability backend returned HTTP %d: %s", e.Code, e.Message)
}

// Options 是客户端的配置。
type Options struct {
	// URL 是后端的根地址（--observability-backend-url），例如
	// http://observability-victoria-metrics.matr-ext-observability.svc:8428。只接受 http 与 https，
	// 不能带路径、查询串、片段与用户信息：凭据只从 Secret 来，请求只发到上面三个固定路径。
	URL *url.URL
	// AuthSecret 是凭据 Secret（--observability-backend-auth-secret），例如
	// matr-ext-observability/observability-backend-auth。
	AuthSecret types.NamespacedName
	// QueryTimeout 与 WriteTimeout 是单次请求的超时；为 0 时分别取 30 秒与 10 秒。查询的超时同时作为
	// timeout 参数交给后端，让后端在网关放弃之前自己停下。
	QueryTimeout time.Duration
	WriteTimeout time.Duration
	// Now 返回当前时间；为空时用 time.Now。只用于凭据的重读间隔与查询的 timeout 参数，测试用它控制时间。
	Now func() time.Time
}

// Client 是指标后端的客户端，可并发使用。
type Client struct {
	writeURL, queryURL, queryRangeURL string

	hc           *http.Client
	secrets      client.Reader
	secret       types.NamespacedName
	queryTimeout time.Duration
	writeTimeout time.Duration
	now          func() time.Time
	log          logr.Logger

	mu sync.Mutex
	// authz 是 Authorization 头的值；为空表示现在没有可用的凭据。
	authz string
	// reloadAt 是下一次重读 Secret 的时间；零值表示还没读过。
	reloadAt time.Time
	// lastForced 是上一次因 401 强制重读的时间。
	lastForced time.Time
}

// New 返回后端客户端。secrets 用不经缓存的读客户端（网关的 direct 客户端）：网关的 RBAC 只给这一个
// Secret 的 get，缓存客户端要 list/watch。New 不访问网络，第一次调用时才读 Secret。
func New(o Options, secrets client.Reader, log logr.Logger) (*Client, error) {
	if err := validateURL(o.URL); err != nil {
		return nil, err
	}
	if o.AuthSecret.Namespace == "" || o.AuthSecret.Name == "" {
		return nil, errors.New("observability backend: auth secret must be <namespace>/<name>")
	}
	if secrets == nil {
		return nil, errors.New("observability backend: a secret reader is required")
	}
	if o.QueryTimeout < 0 || o.WriteTimeout < 0 {
		return nil, errors.New("observability backend: timeouts must not be negative")
	}
	// 根地址只留 scheme 与 host（validateURL 只放过空路径与 "/"）。
	base := (&url.URL{Scheme: o.URL.Scheme, Host: o.URL.Host}).String()
	c := &Client{
		writeURL:      base + WritePath,
		queryURL:      base + QueryPath,
		queryRangeURL: base + QueryRangePath,
		hc:            newHTTPClient(),
		secrets:       secrets,
		secret:        o.AuthSecret,
		queryTimeout:  o.QueryTimeout,
		writeTimeout:  o.WriteTimeout,
		now:           o.Now,
		log:           log,
	}
	if c.queryTimeout == 0 {
		c.queryTimeout = DefaultQueryTimeout
	}
	if c.writeTimeout == 0 {
		c.writeTimeout = DefaultWriteTimeout
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c, nil
}

func validateURL(u *url.URL) error {
	switch {
	case u == nil:
		return errors.New("observability backend: URL is required")
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("observability backend: URL scheme must be http or https, got %q", u.Scheme)
	case u.Opaque != "" || u.Host == "":
		return errors.New("observability backend: URL must be an absolute http(s)://host[:port] URL")
	case u.User != nil:
		return errors.New("observability backend: URL must not carry user info; credentials come from the auth secret")
	case u.Path != "" && u.Path != "/", u.RawPath != "":
		return errors.New("observability backend: URL must not have a path; requests go only to /api/v1/{write,query,query_range}")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "":
		return errors.New("observability backend: URL must not have a query or fragment")
	}
	return nil
}

// newHTTPClient 建自己的传输，而不是复制 http.DefaultTransport：后者可能被别的代码换掉，后端的
// 连接设置不应随之改变。
//
//   - 不读代理环境变量（Proxy 为空）：后端只在集群内，请求与基本认证不能被 HTTP(S)_PROXY 引到别处。
//   - 不跟随重定向：重定向会把请求带到固定路径之外；3xx 按后端出错处理。
//   - 不协商压缩：查询响应的 8 MiB 上限按读到的字节算，就是解压后的大小。
func newHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
			DisableCompression:    true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Write 把 snappy 压缩的远程写入 1.0 报文发给后端（POST /api/v1/write），返回后端的状态码。请求头
// 只有 Content-Type、Content-Encoding、X-Prometheus-Remote-Write-Version 与 Authorization 四个
// （User-Agent 也不发）。
//
// 返回值：2xx 时 (状态码, nil)；其他状态码时 (状态码, *StatusError)；没有凭据或连不上时
// (0, 包着 ErrUnavailable 的错误)。后端回 401 时安排重读凭据，本次调用不重试：远程写入的客户端
// 自己会重发（vmagent 在磁盘上缓冲）。
func (c *Client) Write(ctx context.Context, snappyBody []byte) (int, error) {
	authz, err := c.authorization(ctx)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.writeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.writeURL, bytes.NewReader(snappyBody))
	if err != nil {
		return 0, fmt.Errorf("observability backend: build write request: %w", err)
	}
	req.Header = http.Header{
		"Content-Type":                      {"application/x-protobuf"},
		"Content-Encoding":                  {"snappy"},
		"X-Prometheus-Remote-Write-Version": {"0.1.0"},
		"Authorization":                     {authz},
		// 值为空的 User-Agent 让 net/http 不发默认的 Go-http-client/1.1。
		"User-Agent": {""},
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	msg := readErrorBody(resp)
	if resp.StatusCode/100 == 2 {
		return resp.StatusCode, nil
	}
	c.noteStatus(resp.StatusCode)
	return resp.StatusCode, &StatusError{Code: resp.StatusCode, Message: msg}
}

// readErrorBody 读出（并丢弃其余的）响应体，留下至多 512 字节、去掉控制字符的文本供日志用。连接
// 复用要求把响应体读完，但读多少由我们定：超过 64 KiB 的就不读了，直接关连接。
func readErrorBody(resp *http.Response) string {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return sanitize(b)
}

func sanitize(b []byte) string {
	if len(b) > maxErrorBytes {
		b = b[:maxErrorBytes]
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		b = b[n:]
		switch {
		case r == utf8.RuneError && n <= 1:
			sb.WriteRune(utf8.RuneError)
		case r < 0x20 || r == 0x7f:
			sb.WriteByte(' ')
		default:
			sb.WriteRune(r)
		}
	}
	return strings.TrimSpace(sb.String())
}

// noteStatus 在后端回 401 时安排下一次调用重读凭据，至多每 10 秒一次：凭据轮换后（bootstrap 钩子
// 重建 Secret）不必等满 60 秒；凭据一直不对时也不会每个请求都去读 apiserver。
func (c *Client) noteStatus(code int) {
	if code != http.StatusUnauthorized {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !c.lastForced.IsZero() && now.Sub(c.lastForced) < credentialRetry {
		return
	}
	c.lastForced = now
	c.reloadAt = now
	c.log.Info("observability backend rejected the credentials; re-reading the auth secret", "secret", c.secret.String())
}

// authorization 返回 Authorization 头的值，必要时先重读 Secret。读 Secret 时持锁：并发的调用等同
// 一次读取，而不是各读一次；读取用不随调用方取消的上下文，至多 5 秒，一个调用方断开不会让别的
// 调用方拿到读失败。
func (c *Client) authorization(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !c.reloadAt.IsZero() && now.Before(c.reloadAt) {
		if c.authz == "" {
			return "", ErrUnavailable
		}
		return c.authz, nil
	}
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), secretGetTimeout)
	defer cancel()
	authz, err := c.loadSecret(gctx)
	switch {
	case err == nil:
		if c.authz == "" {
			c.log.Info("loaded observability backend credentials", "secret", c.secret.String())
		}
		c.authz = authz
		c.reloadAt = now.Add(credentialRefresh)
	case errors.Is(err, errSecretUnusable):
		// Secret 不在或内容不合法：撤掉已有的凭据（删 Secret 就是撤销），过一会儿再看。
		if c.authz != "" || c.reloadAt.IsZero() {
			c.log.Info("observability backend credentials unavailable", "secret", c.secret.String(), "reason", err.Error())
		}
		c.authz = ""
		c.reloadAt = now.Add(credentialRetry)
	default:
		// 读 apiserver 失败（暂时的）：手里有凭据就接着用，过一会儿再读。
		c.log.Error(err, "read observability backend auth secret", "secret", c.secret.String())
		c.reloadAt = now.Add(credentialRetry)
	}
	if c.authz == "" {
		return "", ErrUnavailable
	}
	return c.authz, nil
}

var errSecretUnusable = errors.New("auth secret unusable")

func (c *Client) loadSecret(ctx context.Context) (string, error) {
	var s corev1.Secret
	if err := c.secrets.Get(ctx, c.secret, &s); err != nil {
		if apierrors.IsNotFound(err) {
			return "", fmt.Errorf("%w: secret not found", errSecretUnusable)
		}
		return "", err
	}
	user, pass := s.Data[UsernameKey], s.Data[PasswordKey]
	if err := validateCredential(UsernameKey, user, true); err != nil {
		return "", err
	}
	if err := validateCredential(PasswordKey, pass, false); err != nil {
		return "", err
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(string(user)+":"+string(pass))), nil
}

// validateCredential 拒绝空值与控制字符（常见的是 kubectl create secret --from-file 带进来的换行）：
// 后端从同一个 Secret 的文件读密码，两边对换行的处理不一定相同，与其悄悄地认证失败，不如明确地
// 报“不可用”。用户名还不能含冒号（基本认证用冒号分隔用户名与密码）。错误信息不含凭据本身。
func validateCredential(key string, v []byte, username bool) error {
	if len(v) == 0 {
		return fmt.Errorf("%w: key %q is missing or empty", errSecretUnusable, key)
	}
	if !utf8.Valid(v) {
		return fmt.Errorf("%w: key %q is not valid UTF-8", errSecretUnusable, key)
	}
	for _, r := range string(v) {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: key %q contains a control character (a trailing newline?)", errSecretUnusable, key)
		}
		if username && r == ':' {
			return fmt.Errorf("%w: key %q contains a colon", errSecretUnusable, key)
		}
	}
	return nil
}
