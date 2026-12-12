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
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// hostileHeaders 是 vmagent（或冒充它的人）可能带来的、一个都不能到达上游的请求头。
var hostileHeaders = map[string][]string{
	"Authorization":       {"Bearer vmagent-token"},
	"Proxy-Authorization": {"Basic x"},
	"Cookie":              {"__Host-matr-session=s"},
	"X-Forwarded-For":     {"1.2.3.4"},
	"X-Forwarded-Host":    {"evil"},
	"Forwarded":           {"for=1.2.3.4"},
	"Impersonate-User":    {"system:admin"},
	"Impersonate-Group":   {"system:masters"},
	"Matr-Assertion":      {"forged"},
	"X-Remote-User":       {"admin"},
	"X-Scope-Orgid":       {"other-tenant"},
	"Accountid":           {"1"},
	"Projectid":           {"2"},
	"User-Agent":          {"vmagent"},
	"Te":                  {"trailers"},
	"Connection":          {"close"},
}

// remoteWriteHeaders 是 vmagent 以 Prometheus 协议写入时带的头。
var remoteWriteHeaders = map[string][]string{
	"Content-Type":                      {"application/x-protobuf"},
	"Content-Encoding":                  {"snappy"},
	"X-Prometheus-Remote-Write-Version": {"0.1.0"},
}

func inboundHeaders() http.Header {
	h := http.Header{}
	for _, m := range []map[string][]string{hostileHeaders, remoteWriteHeaders} {
		for k, v := range m {
			h[http.CanonicalHeaderKey(k)] = slices.Clone(v)
		}
	}
	return h
}

func TestFilterHeaders(t *testing.T) {
	in := inboundHeaders()
	in.Add("Content-Encoding", "zstd") // 多个值照抄，由写入代理拒绝
	out := filterHeaders(in)
	for k := range out {
		if !slices.Contains(ForwardedHeaders, k) {
			t.Errorf("转发了白名单外的头 %s", k)
		}
	}
	for _, k := range ForwardedHeaders {
		if !slices.Equal(out.Values(k), in.Values(k)) {
			t.Errorf("%s = %q，期望 %q", k, out.Values(k), in.Values(k))
		}
	}
	// 结果与入站头不共享底层数组。
	in["Content-Type"][0] = "text/html"
	if out.Get("Content-Type") != "application/x-protobuf" {
		t.Error("filterHeaders 的结果与入站头共享了值")
	}
	if got := filterHeaders(http.Header{"Authorization": {"Bearer t"}}); len(got) != 0 {
		t.Errorf("只有凭据的入站头应得到空集，得到 %v", got)
	}
}

func TestHTTPForwarder(t *testing.T) {
	body := bytes.Repeat([]byte("snappy-block"), 1000)
	var got struct {
		method, path string
		header       http.Header
		body         []byte
		length       int64
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.header, got.length = r.Method, r.URL.Path, r.Header.Clone(), r.ContentLength
		got.body, _ = io.ReadAll(r.Body)
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusServiceUnavailable)
		// 大的响应体被读掉、丢弃，不影响结果。
		_, _ = w.Write(bytes.Repeat([]byte("x"), 1<<20))
	}))
	t.Cleanup(upstream.Close)

	f := HTTPForwarder{Client: upstream.Client(), URL: upstream.URL + "/agent/v1/metrics/write"}
	code, retryAfter, err := f.Forward(t.Context(), filterHeaders(inboundHeaders()), bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if code != http.StatusServiceUnavailable || retryAfter != 7*time.Second {
		t.Fatalf("code = %d, retryAfter = %v", code, retryAfter)
	}
	if got.method != http.MethodPost || got.path != "/agent/v1/metrics/write" {
		t.Fatalf("上游收到 %s %s", got.method, got.path)
	}
	if !bytes.Equal(got.body, body) || got.length != int64(len(body)) {
		t.Fatalf("请求体不一致：%d 字节，Content-Length %d", len(got.body), got.length)
	}
	for k, v := range remoteWriteHeaders {
		if !slices.Equal(got.header.Values(k), v) {
			t.Errorf("%s = %q，期望 %q", k, got.header.Values(k), v)
		}
	}
	// 上游看到的头只有白名单与 Go 的传输层自己加的几个。
	transport := []string{"Content-Length", "User-Agent", "Accept-Encoding"}
	for k := range got.header {
		if !slices.Contains(ForwardedHeaders, k) && !slices.Contains(transport, k) {
			t.Errorf("上游收到白名单外的头 %s: %q", k, got.header.Values(k))
		}
	}
	if ua := got.header.Get("User-Agent"); ua != userAgent {
		t.Errorf("User-Agent = %q，不应转发 vmagent 的", ua)
	}
}

// TestHTTPForwarderDoesNotFollowRedirects：上游回重定向时，指标不被带到别处，状态码原样返回（Server 当作 503）。
func TestHTTPForwarderDoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(other.Close)
	for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/api/v1/write", code)
		}))
		client := upstream.Client()
		client.CheckRedirect = nil // 调用方的客户端照默认会跟随重定向
		f := HTTPForwarder{Client: client, URL: upstream.URL}
		got, _, err := f.Forward(t.Context(), http.Header{}, strings.NewReader("body"))
		upstream.Close()
		if err != nil || got != code {
			t.Errorf("%d：Forward = %d, %v", code, got, err)
		}
		if status, _ := mapUpstream(got, 0); status != http.StatusServiceUnavailable {
			t.Errorf("%d 应换成 503，得到 %d", code, status)
		}
	}
	if n := elsewhere.Load(); n != 0 {
		t.Fatalf("重定向目标收到了 %d 个请求", n)
	}
}

func TestHTTPForwarderErrors(t *testing.T) {
	if _, _, err := (HTTPForwarder{URL: "https://hub.invalid"}).Forward(t.Context(), http.Header{}, strings.NewReader("")); !errors.Is(err, errForwarderNotConfigured) {
		t.Errorf("没有 Client：%v", err)
	}
	if _, _, err := (HTTPForwarder{Client: http.DefaultClient}).Forward(t.Context(), http.Header{}, strings.NewReader("")); !errors.Is(err, errForwarderNotConfigured) {
		t.Errorf("没有 URL：%v", err)
	}
	if _, _, err := (HTTPForwarder{Client: http.DefaultClient, URL: "://bad"}).Forward(t.Context(), http.Header{}, strings.NewReader("")); err == nil {
		t.Error("URL 解析不了时应报错")
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if _, _, err := (HTTPForwarder{Client: closed.Client(), URL: closed.URL}).Forward(t.Context(), http.Header{}, strings.NewReader("")); err == nil {
		t.Error("上游不可达时应报错")
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"", 0},
		{"0", 0},
		{"5", 5 * time.Second},
		{" 7 ", 7 * time.Second},
		{"299", 299 * time.Second},
		{"300", maxRetryAfter},
		{"99999999999999999999", maxRetryAfter}, // 溢出 uint64
		{"18446744073709551615", maxRetryAfter},
		{"-1", 0},
		{"1.5", 0},
		{"1e3", 0},
		{"soon", 0},
		{now.Add(30 * time.Second).Format(http.TimeFormat), 30 * time.Second},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0},
		{now.Add(time.Hour).Format(http.TimeFormat), maxRetryAfter},
		{now.Add(30 * time.Second).Format(time.RFC850), 30 * time.Second},
	}
	for _, tc := range cases {
		if got := parseRetryAfter(tc.in, now); got != tc.want {
			t.Errorf("parseRetryAfter(%q) = %v，期望 %v", tc.in, got, tc.want)
		}
	}
}

func TestFuncForwarder(t *testing.T) {
	var gotBody string
	f := FuncForwarder(func(_ context.Context, h http.Header, body io.Reader) (int, time.Duration, error) {
		b, _ := io.ReadAll(body)
		gotBody = string(b) + "|" + h.Get("Content-Type")
		return http.StatusTooManyRequests, 3 * time.Second, nil
	})
	code, ra, err := f.Forward(t.Context(), http.Header{"Content-Type": {"application/x-protobuf"}}, strings.NewReader("b"))
	if err != nil || code != http.StatusTooManyRequests || ra != 3*time.Second || gotBody != "b|application/x-protobuf" {
		t.Fatalf("Forward = %d %v %v，函数收到 %q", code, ra, err, gotBody)
	}
}
