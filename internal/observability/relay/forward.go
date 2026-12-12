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

package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ForwardedHeaders 是转发给上游的请求头，白名单（规格 X2 §4.3）：远程写入协议只靠这三个头描述请求体。
// 只读。
var ForwardedHeaders = []string{"Content-Type", "Content-Encoding", "X-Prometheus-Remote-Write-Version"}

// userAgent 是 HTTPForwarder 发往上游的 User-Agent；不转发 vmagent 自己的。
const userAgent = "matrspace-metrics-relay"

// maxDrainBytes 是读掉上游响应体的上限，读完才能复用连接；中继不把上游的响应体交给客户端。
const maxDrainBytes = 64 << 10

// maxRetryAfter 是 Retry-After 的上限：上游给出的值再大，也不让 vmagent 停得比这更久。
const maxRetryAfter = 5 * time.Minute

// Forwarder 把一次已认证的写入交给上游。h 只含 ForwardedHeaders；body 是完整的请求体。返回上游的状态码
// 与它要求的重试间隔（没有时为 0）；没有拿到上游的回答时返回错误。状态码怎样告诉 vmagent 由 Server 决定，
// Forwarder 原样返回。
type Forwarder interface {
	Forward(ctx context.Context, h http.Header, body io.Reader) (code int, retryAfter time.Duration, err error)
}

// FuncForwarder 让函数满足 Forwarder。hub 上网关用它直接调写入代理（write.Proxy.Write，带 hub 集群的 ID），
// 不经网络。
type FuncForwarder func(ctx context.Context, h http.Header, body io.Reader) (int, time.Duration, error)

// Forward 实现 Forwarder。
func (f FuncForwarder) Forward(ctx context.Context, h http.Header, body io.Reader) (int, time.Duration, error) {
	return f(ctx, h, body)
}

// HTTPForwarder 把写入 POST 到 URL。成员集群上 Client 是 agent 连 hub 的 mTLS 客户端（机器证书），URL 是
// <hub>/agent/v1/metrics/write：写进哪个集群由这张证书决定。
//
// 不跟随重定向：重定向会把这批指标（连同客户端证书的出示）带到 URL 之外的地方；上游回 3xx 时原样返回，
// Server 把它当作 503。
type HTTPForwarder struct {
	Client *http.Client
	URL    string
}

// errForwarderNotConfigured：HTTPForwarder 缺 Client 或 URL。
var errForwarderNotConfigured = errors.New("metrics relay: forwarder has no client or URL")

// Forward 实现 Forwarder。
func (f HTTPForwarder) Forward(ctx context.Context, h http.Header, body io.Reader) (int, time.Duration, error) {
	if f.Client == nil || f.URL == "" {
		return 0, 0, errForwarderNotConfigured
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.URL, body)
	if err != nil {
		return 0, 0, err
	}
	req.Header = filterHeaders(h)
	req.Header.Set("User-Agent", userAgent)

	c := *f.Client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
		_ = resp.Body.Close()
	}()
	return resp.StatusCode, parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()), nil
}

// filterHeaders 从空白开始，只抄 ForwardedHeaders 里的请求头（全部值照抄，校验是写入代理的事）。
func filterHeaders(in http.Header) http.Header {
	out := make(http.Header, len(ForwardedHeaders))
	for _, k := range ForwardedHeaders {
		if v := in.Values(k); len(v) > 0 {
			out[k] = slices.Clone(v)
		}
	}
	return out
}

// parseRetryAfter 解析 Retry-After（秒数或 HTTP 日期，RFC 9110 §10.2.3），结果在 [0, maxRetryAfter]；
// 解析不了时返回 0（由 Server 用默认值）。
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseUint(v, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		// 超出 uint64 的秒数（ErrRange）也是“很久”，与大于上限的值一样取上限。
		if err != nil || n >= uint64(maxRetryAfter/time.Second) {
			return maxRetryAfter
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(max(t.Sub(now), 0), maxRetryAfter)
	}
	return 0
}
