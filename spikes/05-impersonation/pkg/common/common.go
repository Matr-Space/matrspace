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

// Package common 放原型各部分共用的小工具。
package common

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// LoadConfig 读 kubeconfig。
func LoadConfig(path string) (*rest.Config, error) {
	return clientcmd.BuildConfigFromFlags("", path)
}

// Clientset 由 rest.Config 建客户端。
func Clientset(cfg *rest.Config) *kubernetes.Clientset {
	c := rest.CopyConfig(cfg)
	c.QPS = 500
	c.Burst = 1000
	return kubernetes.NewForConfigOrDie(c)
}

// Upstream 是到 kube-apiserver 的传输：一个可走 HTTP/2，一个只走 HTTP/1.1（升级请求用）。
type Upstream struct {
	URL *url.URL
	H2  http.RoundTripper
	H1  http.RoundTripper
}

// NewUpstream 由 rest.Config 取出地址与 CA，丢弃其中的凭据（凭据由调用方逐请求设置）。
func NewUpstream(cfg *rest.Config) (*Upstream, error) {
	c := rest.AnonymousClientConfig(cfg)
	tc, err := rest.TLSConfigFor(c)
	if err != nil {
		return nil, err
	}
	if tc == nil {
		tc = &tls.Config{}
	}
	u, err := url.Parse(cfg.Host)
	if err != nil {
		return nil, err
	}
	h2tc := tc.Clone()
	h2 := &http.Transport{TLSClientConfig: h2tc, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 100, IdleConnTimeout: 90 * time.Second}
	h1tc := tc.Clone()
	h1tc.NextProtos = []string{"http/1.1"}
	h1 := &http.Transport{TLSClientConfig: h1tc, ForceAttemptHTTP2: false, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}, MaxIdleConnsPerHost: 100}
	return &Upstream{URL: u, H2: h2, H1: h1}, nil
}

// IsUpgrade 判断是否是升级请求（exec、attach、端口转发）。
func IsUpgrade(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") && r.Header.Get("Upgrade") != ""
}

// Recorder 记录延迟样本。
type Recorder struct {
	mu      sync.Mutex
	samples map[string][]time.Duration
}

// Add 记一个样本。
func (r *Recorder) Add(label string, d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.samples == nil {
		r.samples = map[string][]time.Duration{}
	}
	if len(r.samples[label]) < 1_000_000 {
		r.samples[label] = append(r.samples[label], d)
	}
}

// Stats 是一组样本的分位数（毫秒）。
type Stats struct {
	Count int     `json:"count"`
	Mean  float64 `json:"mean_ms"`
	P50   float64 `json:"p50_ms"`
	P90   float64 `json:"p90_ms"`
	P99   float64 `json:"p99_ms"`
	Max   float64 `json:"max_ms"`
}

// Summarize 计算分位数。
func Summarize(ds []time.Duration) Stats {
	if len(ds) == 0 {
		return Stats{}
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	var sum time.Duration
	for _, d := range s {
		sum += d
	}
	q := func(p float64) float64 {
		i := int(p*float64(len(s))+0.5) - 1
		if i < 0 {
			i = 0
		}
		if i >= len(s) {
			i = len(s) - 1
		}
		return ms(s[i])
	}
	return Stats{Count: len(s), Mean: ms(sum) / float64(len(s)), P50: q(0.50), P90: q(0.90), P99: q(0.99), Max: ms(s[len(s)-1])}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// Snapshot 返回并可选清空全部样本的统计。
func (r *Recorder) Snapshot(reset bool) map[string]Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]Stats{}
	for k, v := range r.samples {
		out[k] = Summarize(v)
	}
	if reset {
		r.samples = nil
	}
	return out
}

// ServeJSON 输出 JSON。
func ServeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Println(err)
	}
}

// WithToken 返回只带 token 凭据的配置。
func WithToken(cfg *rest.Config, token string) *rest.Config {
	c := rest.AnonymousClientConfig(cfg)
	c.BearerToken = token
	c.QPS = 500
	c.Burst = 1000
	return c
}
