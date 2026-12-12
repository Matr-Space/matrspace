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

// Package write 是指标的远程写入代理（v0.3.0 实现规格 X2 §4.2；决定 OB-2、OB-9）。
//
// 采集器（vmagent）不直接写后端。成员集群上它写给 matr-agent 里的中继，中继经长连接（2）用 agent
// 的机器证书 POST /agent/v1/metrics/write；hub 集群上它写给网关的 hub 内部中继端口。两条路都落到
// Proxy.Write：网关只信认证得到的集群 ID，删掉请求里客户端自带的保留标签（集群、租户），给每条
// 序列盖上 cluster_id=<不可变的集群 ID>，再转给后端（总体设计 4.1“写入：按集群签发的凭据……覆盖
// 写入集群标签，丢弃客户端自带的同名标签”）。所以集群 A 的凭据写不进带集群 B 标签的数据。
//
// 只接受 Prometheus 远程写入 1.0（snappy + protobuf）：VictoriaMetrics 自己的协议（zstd）与远程写入
// 2.0 一律 415，vmagent 要带 -remoteWrite.forcePromProto=true。报文用 protowire 逐字段改写：标签
// 重新编码，样本、exemplar、直方图逐字节复制，元数据丢掉。
//
// 检查的顺序与失败码（规格 §4.2）：方法 405（MachineHandler）、Content-Encoding 415、Content-Type 415、
// 同时处理的请求数 429（规格之外加的一层，见 Limits.MaxInFlight）、请求体大小 413、每集群令牌桶 429（Retry-After: 5）、解压后大小 413（先看 snappy 头里的长度，不先
// 分配）、解码 400、集群可写 403。后端的结果：2xx → 204，400 → 400，401/403 → 503（凭据问题，后端
// 客户端已安排重读），其余（429、5xx、超时、连不上）→ 503（Retry-After: 10，vmagent 在磁盘上缓冲）。
package write

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/klauspost/compress/snappy"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/requestid"
)

// Limits 是写入的上限。
type Limits struct {
	// MaxBodyBytes 是压缩后请求体的上限（--observability-write-max-body-bytes），默认 4 MiB。
	MaxBodyBytes int64
	// MaxDecodedBytes 是解压后的上限（--observability-write-max-decoded-bytes），默认 32 MiB；解压前
	// 按 snappy 头里写的长度检查。
	MaxDecodedBytes int64
	// MaxSeries 是一个请求里的序列数上限（--observability-write-max-series），默认 100000。
	MaxSeries int
	// BytesPerSecond 与 Burst 是每集群令牌桶的速率与容量，按压缩后的字节计
	// （--observability-write-cluster-bytes-per-second、--observability-write-cluster-burst），默认
	// 2 MiB/s 与 8 MiB。
	BytesPerSecond int64
	Burst          int64
	// MaxInFlight 是所有集群合计同时在处理的写入请求数上限，默认 8。占位在读请求体之前，所以它也
	// 限住了写入路径的内存：一个请求至多占 MaxBodyBytes 加两倍 MaxDecodedBytes 左右（压缩体、解压
	// 结果、改写结果）。满了等至多 1 秒，仍满就 429（Retry-After: 5）。令牌桶在读完请求体之后才知道
	// 字节数，挡不住许多连接同时送来大请求体，所以要这一层。
	MaxInFlight int
}

// DefaultLimits 返回规格 §4.2 的默认上限。
func DefaultLimits() Limits {
	return Limits{
		MaxBodyBytes:    4 << 20,
		MaxDecodedBytes: 32 << 20,
		MaxSeries:       100000,
		BytesPerSecond:  2 << 20,
		Burst:           8 << 20,
		MaxInFlight:     8,
	}
}

// Validate 检查上限都为正，且一个最大的请求能放进令牌桶（否则它永远 429）。
func (l Limits) Validate() error {
	switch {
	case l.MaxBodyBytes <= 0, l.MaxDecodedBytes <= 0, l.MaxSeries <= 0, l.BytesPerSecond <= 0, l.Burst <= 0, l.MaxInFlight <= 0:
		return errors.New("observability write limits must all be positive")
	case l.Burst < l.MaxBodyBytes:
		return fmt.Errorf("observability write burst (%d) must be at least the maximum body size (%d)", l.Burst, l.MaxBodyBytes)
	}
	return nil
}

// ClusterState 回答一个集群现在能不能写入指标。实现（X2.5 的接线）基于网关的 Cluster 缓存：集群
// 不存在返回 ErrClusterUnknown，正在删除返回 ErrClusterDeleting，集群 ID 冲突返回
// ErrClusterIDConflict；这三种都是 403。别的错误（例如缓存还没同步）是 503，客户端稍后重试。
type ClusterState interface {
	Writable(id assertion.ClusterID) error
}

var (
	ErrClusterUnknown    = errors.New("cluster is not registered")
	ErrClusterDeleting   = errors.New("cluster is being deleted")
	ErrClusterIDConflict = errors.New("cluster ID is claimed by more than one cluster")
)

// Backend 是后端的写入接口，由 *backend.Client 实现：返回后端的状态码，连不上或没有凭据时返回
// 错误（状态码为 0）。
type Backend interface {
	Write(ctx context.Context, snappyBody []byte) (int, error)
}

const (
	// ViaHubRelay 是 hub 集群自己的采集器经网关内部中继写入时的 via（规格 §4.7）。
	ViaHubRelay = "hub-relay"

	retryAfterRateLimited = 5 * time.Second
	retryAfterUnavailable = 10 * time.Second
	// inFlightWait 是 MaxInFlight 满时等待空位的上限。
	inFlightWait = time.Second
	// warnInterval 是同一集群“保留标签被覆盖”告警日志的最小间隔。
	warnInterval = time.Minute
	// sweepInterval 是清理空闲的令牌桶与告警记录的间隔。
	sweepInterval = time.Minute
)

type viaKey struct{}

// WithVia 记下写入经过的通道，写进审计日志：机器端点是 matr:agent:<ID>，hub 中继是 ViaHubRelay。
func WithVia(ctx context.Context, via string) context.Context {
	return context.WithValue(ctx, viaKey{}, via)
}

func viaFrom(ctx context.Context) string {
	if v, ok := ctx.Value(viaKey{}).(string); ok && v != "" {
		return v
	}
	return "unspecified"
}

// Result 是一次写入的结果。
type Result struct {
	// Code 是返回给客户端的状态码（成功时 204）。
	Code int
	// RetryAfter 不为 0 时作为 Retry-After 返回。
	RetryAfter time.Duration
	// Reason 是简短的原因，返回给客户端并写进审计日志；不含后端的原文。
	Reason string
	// Bytes 是读到的压缩后请求体字节数（超过上限的请求为 0）。
	Bytes int
	// Stats 是改写的计数（Series、Relabeled、Dropped）。
	Stats

	// backendStatus 与 cause 只写进日志。
	backendStatus int
	cause         error
}

// Proxy 是写入代理，可并发使用。
type Proxy struct {
	backend  Backend
	clusters ClusterState
	limits   Limits
	log      logr.Logger
	now      func() time.Time
	inFlight chan struct{}
	// inFlightWait 是等空位的上限（inFlightWait 常量；测试里改短）。
	inFlightWait time.Duration

	mu        sync.Mutex
	buckets   map[assertion.ClusterID]*bucket
	warned    map[assertion.ClusterID]time.Time
	lastSweep time.Time
}

// NewProxy 返回写入代理。
func NewProxy(b Backend, clusters ClusterState, l Limits, log logr.Logger) (*Proxy, error) {
	if b == nil || clusters == nil {
		return nil, errors.New("observability write proxy: backend and cluster state are required")
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &Proxy{
		backend:      b,
		clusters:     clusters,
		limits:       l,
		log:          log,
		now:          time.Now,
		inFlight:     make(chan struct{}, l.MaxInFlight),
		inFlightWait: inFlightWait,
		buckets:      map[assertion.ClusterID]*bucket{},
		warned:       map[assertion.ClusterID]time.Time{},
	}, nil
}

// ClusterPrincipalFunc 从已认证的机器请求里取集群 ID（P2.1 的机器认证，只认 agent 证书；主机证书等
// 别的类别返回 false）。
type ClusterPrincipalFunc func(*http.Request) (assertion.ClusterID, bool)

// MachineHandler 返回机器端点 POST /agent/v1/metrics/write 的处理器（由 P2.1 的
// machine.Options.MetricsWrite 挂载，认证在它之前）。拿不到 agent 主体的请求 403。
func (p *Proxy) MachineHandler(principal ClusterPrincipalFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := p.now()
		id, ok := principal(r)
		if !ok || id == "" {
			res := Result{Code: http.StatusForbidden, Reason: "metrics write requires an agent machine certificate"}
			p.record(r.Context(), "", start, res)
			respond(w, res)
			return
		}
		ctx := WithVia(r.Context(), assertion.Prefix+"agent:"+string(id))
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			res := Result{Code: http.StatusMethodNotAllowed, Reason: "only POST is allowed"}
			p.record(ctx, id, start, res)
			respond(w, res)
			return
		}
		respond(w, p.Write(ctx, id, r.Header, r.Body))
	})
}

// Write 处理一个远程写入请求：h 是请求头（只看 Content-Encoding 与 Content-Type，一个也不转发），
// body 是请求体。id 是认证得到的集群 ID，盖到每条序列上。每个请求写一条审计日志。
func (p *Proxy) Write(ctx context.Context, id assertion.ClusterID, h http.Header, body io.Reader) Result {
	start := p.now()
	res := p.write(ctx, id, h, body)
	p.record(ctx, id, start, res)
	return res
}

func (p *Proxy) write(ctx context.Context, id assertion.ClusterID, h http.Header, body io.Reader) Result {
	if !snappyEncoded(h) {
		return Result{Code: http.StatusUnsupportedMediaType,
			Reason: "Content-Encoding must be snappy (Prometheus remote write 1.0; run vmagent with -remoteWrite.forcePromProto=true)"}
	}
	if !remoteWrite1(h) {
		return Result{Code: http.StatusUnsupportedMediaType,
			Reason: "Content-Type must be application/x-protobuf (Prometheus remote write 1.0)"}
	}
	release, ok := p.acquire(ctx)
	if !ok {
		return Result{Code: http.StatusTooManyRequests, RetryAfter: retryAfterRateLimited, Reason: "too many concurrent metrics writes"}
	}
	defer release()
	raw, err := readBody(body, p.limits.MaxBodyBytes)
	if errors.Is(err, errBodyTooLarge) {
		return Result{Code: http.StatusRequestEntityTooLarge,
			Reason: fmt.Sprintf("request body exceeds %d bytes", p.limits.MaxBodyBytes)}
	}
	if err != nil {
		return Result{Code: http.StatusBadRequest, Reason: "cannot read request body", cause: err}
	}
	res := Result{Bytes: len(raw)}
	if !p.allow(id, len(raw)) {
		res.Code, res.RetryAfter, res.Reason = http.StatusTooManyRequests, retryAfterRateLimited, "per-cluster write rate exceeded"
		return res
	}
	n, err := snappy.DecodedLen(raw)
	if err != nil {
		res.Code, res.Reason, res.cause = http.StatusBadRequest, "body is not a snappy block", err
		return res
	}
	if int64(n) > p.limits.MaxDecodedBytes {
		res.Code, res.Reason = http.StatusRequestEntityTooLarge, fmt.Sprintf("decoded body exceeds %d bytes", p.limits.MaxDecodedBytes)
		return res
	}
	decoded, err := snappy.Decode(nil, raw)
	if err != nil {
		res.Code, res.Reason, res.cause = http.StatusBadRequest, "body is not a snappy block", err
		return res
	}
	out, st, err := Rewrite(decoded, string(id), p.limits.MaxSeries)
	res.Stats = st
	switch {
	case errors.Is(err, ErrTooManySeries):
		res.Code, res.Reason = http.StatusRequestEntityTooLarge, fmt.Sprintf("more than %d series in one request", p.limits.MaxSeries)
		return res
	case err != nil:
		res.Code, res.Reason, res.cause = http.StatusBadRequest, "body is not a remote-write 1.0 WriteRequest", err
		return res
	}
	if err := p.clusters.Writable(id); err != nil {
		if errors.Is(err, ErrClusterUnknown) || errors.Is(err, ErrClusterDeleting) || errors.Is(err, ErrClusterIDConflict) {
			res.Code, res.Reason = http.StatusForbidden, "cluster may not write metrics: "+err.Error()
			return res
		}
		res.Code, res.RetryAfter, res.Reason, res.cause = http.StatusServiceUnavailable, retryAfterUnavailable, "cluster state unavailable", err
		return res
	}
	if st.Series == 0 {
		res.Code = http.StatusNoContent
		return res
	}
	code, err := p.backend.Write(ctx, snappy.Encode(nil, out))
	res.backendStatus, res.cause = code, err
	switch {
	case err == nil && code/100 == 2:
		res.Code = http.StatusNoContent
	case code == http.StatusBadRequest:
		res.Code, res.Reason = http.StatusBadRequest, "metrics backend rejected the request"
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		res.Code, res.RetryAfter, res.Reason = http.StatusServiceUnavailable, retryAfterUnavailable, "metrics backend rejected the gateway credentials"
	default:
		res.Code, res.RetryAfter, res.Reason = http.StatusServiceUnavailable, retryAfterUnavailable, "metrics backend unavailable"
	}
	return res
}

// acquire 占一个处理中的位置，至多等 1 秒。
func (p *Proxy) acquire(ctx context.Context) (release func(), ok bool) {
	release = func() { <-p.inFlight }
	select {
	case p.inFlight <- struct{}{}:
		return release, true
	default:
	}
	t := time.NewTimer(p.inFlightWait)
	defer t.Stop()
	select {
	case p.inFlight <- struct{}{}:
		return release, true
	case <-t.C:
	case <-ctx.Done():
	}
	return nil, false
}

// snappyEncoded 要求恰好一个 Content-Encoding，值为 snappy。zstd（VictoriaMetrics 协议）、gzip、
// 多个编码叠加都不接受。
func snappyEncoded(h http.Header) bool {
	vs := h.Values("Content-Encoding")
	return len(vs) == 1 && strings.EqualFold(strings.TrimSpace(vs[0]), "snappy")
}

// remoteWrite1 要求恰好一个 Content-Type，媒体类型为 application/x-protobuf；参数 proto 不在或为
// prometheus.WriteRequest（远程写入 2.0 的 io.prometheus.write.v2.Request 不接受）。
func remoteWrite1(h http.Header) bool {
	vs := h.Values("Content-Type")
	if len(vs) != 1 {
		return false
	}
	mt, params, err := mime.ParseMediaType(vs[0])
	if err != nil || mt != "application/x-protobuf" {
		return false
	}
	proto, ok := params["proto"]
	return !ok || proto == "prometheus.WriteRequest"
}

var errBodyTooLarge = errors.New("request body too large")

// readBody 至多读 max+1 字节；超过 max（或外层的 http.MaxBytesReader 先拦下）返回 errBodyTooLarge。
func readBody(body io.Reader, maxBytes int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
			return nil, errBodyTooLarge
		}
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, errBodyTooLarge
	}
	return b, nil
}

// record 写审计日志与指标。审计的主体是采集器 matr:collector:<ID>，经 via 写入（决定 OB-2：阶段一
// 由 agent 代采集器写）。
func (p *Proxy) record(ctx context.Context, id assertion.ClusterID, start time.Time, res Result) {
	observe(res)
	principal := ""
	if id != "" {
		principal = assertion.Prefix + "collector:" + string(id)
	}
	kv := []any{
		"principal", principal,
		"via", viaFrom(ctx),
		"requestID", requestid.From(ctx),
		"code", res.Code,
		"bytes", res.Bytes,
		"series", res.Series,
		"relabeled", res.Relabeled,
		"dropped", res.DroppedTotal(),
		"latencyMs", p.now().Sub(start).Milliseconds(),
	}
	if res.Reason != "" {
		kv = append(kv, "reason", res.Reason)
	}
	if res.backendStatus != 0 {
		kv = append(kv, "backendStatus", res.backendStatus)
	}
	if res.cause != nil {
		kv = append(kv, "error", res.cause.Error())
	}
	p.log.Info("observability.write", kv...)

	if res.Relabeled > 0 && p.shouldWarn(id) {
		// 冒充的迹象：客户端在写别的集群或租户的标签（也可能是采集配置写错了）。每集群每分钟至多一条。
		p.log.Info("observability.write.reservedLabelsOverwritten",
			"principal", principal, "via", viaFrom(ctx), "relabeled", res.Relabeled, "series", res.In)
	}
}

func (p *Proxy) shouldWarn(id assertion.ClusterID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if last, ok := p.warned[id]; ok && now.Sub(last) < warnInterval {
		return false
	}
	p.warned[id] = now
	return true
}

func respond(w http.ResponseWriter, res Result) {
	if res.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((res.RetryAfter+time.Second-1)/time.Second)))
	}
	if res.Code == http.StatusNoContent {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeStatus(w, res.Code, res.Reason)
}

// writeStatus 写 Kubernetes Status 形式的错误，与网关别处的错误一致。
func writeStatus(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Message:  message,
		Reason:   statusReason(code),
		Code:     int32(code),
	})
}

func statusReason(code int) metav1.StatusReason {
	switch code {
	case http.StatusBadRequest:
		return metav1.StatusReasonBadRequest
	case http.StatusForbidden:
		return metav1.StatusReasonForbidden
	case http.StatusMethodNotAllowed:
		return metav1.StatusReasonMethodNotAllowed
	case http.StatusRequestEntityTooLarge:
		return metav1.StatusReasonRequestEntityTooLarge
	case http.StatusUnsupportedMediaType:
		return metav1.StatusReasonUnsupportedMediaType
	case http.StatusTooManyRequests:
		return metav1.StatusReasonTooManyRequests
	case http.StatusServiceUnavailable:
		return metav1.StatusReasonServiceUnavailable
	}
	return metav1.StatusReasonUnknown
}
