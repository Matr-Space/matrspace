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
// 检查的顺序与失败码（规格 §4.2，加了规格之外的几项，标“另加”）：方法 405（MachineHandler）；集群 ID
// 不合法 503（另加，Retry-After: 10，见 Proxy.write）；Content-Encoding 415；Content-Type 415；
// Content-Length 超过请求体上限 413（另加，不必读）；本集群同时处理的请求数 429（另加，Retry-After: 5，
// 见 Limits.MaxInFlightPerCluster）；请求体大小 413，读请求体超时 408（另加，机器端点）；每集群令牌桶
// 429（Retry-After: 5）；解压后大小 413（先看 snappy 头里的长度，不先分配）；内存预算 429（另加，
// Retry-After: 5，见 Limits.MemoryBudgetBytes）；解码 400（序列过多 413）；集群可写 403。之后按指标名的
// 白名单、标签字节数与每集群的序列预算丢掉序列（另加，S15，见 cardinality.go），不改返回码。后端的结果：
// 2xx → 204，400 → 400，401/403 → 503（凭据问题，后端客户端已安排重读），其余（429、5xx、超时、
// 连不上）→ 503（Retry-After: 10，vmagent 在磁盘上缓冲）。
//
// 内存与公平：写入代理跑在网关里，网关同时承担所有 API 的授权，所以一个集群的写入不能占满网关的
// 内存，也不能挤掉别的集群的写入。读请求体时只占本集群的位置（每集群至多 MaxInFlightPerCluster 个，
// 机器端点另有读超时），慢慢送请求体的集群只卡住自己；读完之后按这个请求要分配的字节数从全局的
// 内存预算里预留，解压、改写、编码都在预留之内，送给后端时只留压缩后的大小。
package write

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/klauspost/compress/snappy"
	"golang.org/x/sync/semaphore"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/requestid"
)

// Limits 是写入的上限。
type Limits struct {
	// MaxBodyBytes 是压缩后请求体的上限（--observability-write-max-body-bytes），默认 4 MiB。
	MaxBodyBytes int64
	// MaxDecodedBytes 是解压后的上限（--observability-write-max-decoded-bytes），默认 16 MiB；解压前
	// 按 snappy 头里写的长度检查。规格写的是 32 MiB，这里改小：它决定了一个请求至多预留多少内存
	// （见 MemoryBudgetBytes），而 vmagent 的块上限 -remoteWrite.maxBlockSize 按未压缩的大小算，默认
	// 8 MiB，扩展里的 vmagent 设为 2 MiB，正常的写入离 16 MiB 很远。
	MaxDecodedBytes int64
	// MaxSeries 是一个请求里的序列数上限（--observability-write-max-series），默认 100000。
	MaxSeries int
	// BytesPerSecond 与 Burst 是每集群令牌桶的速率与容量，按压缩后的字节计
	// （--observability-write-cluster-bytes-per-second、--observability-write-cluster-burst），默认
	// 2 MiB/s 与 8 MiB。
	BytesPerSecond int64
	Burst          int64
	// MaxInFlightPerCluster 是一个集群同时在处理的写入请求数上限，默认 2（规格之外加的一层）。占位在
	// 读请求体之前，一直占到请求结束；满了等至多 1 秒，仍满就 429（Retry-After: 5）。令牌桶在读完请求
	// 体之后才知道字节数，挡不住许多连接同时慢慢送请求体；有了这一层，一个集群（哪怕它的 agent 证书
	// 泄露了）至多占这么多位置，读请求体卡住的也只是它自己的写入。agent 里的中继同时至多转 4 个请求
	// （规格 §4.3），多出来的等一会儿，处理一个请求通常只要几毫秒。
	MaxInFlightPerCluster int
	// MemoryBudgetBytes 是所有集群合计在处理中的写入请求能预留的内存，默认 96 MiB（规格之外加的
	// 一层）。读完请求体之后、解压之前，按这个请求从此要占的字节数一次预留：请求体缓冲、解压结果与
	// 固定开销（decodeCost），改写输出与 snappy 编码（rewriteCost；序列数还不知道，先按上限算，数出
	// 序列后降到确切的值）；编码之后只留压缩后的大小，直到后端写完。预留不到就等至多 1 秒，仍不够就
	// 429（Retry-After: 5）。上限之内最大的请求也要放得进去（Validate）。网关容器的内存上限是 512 MiB（chart 的 values.yaml），Go 的
	// 堆在两次回收之间还会长到存活内存的两倍左右，预算要给网关的授权与代理留足余量。
	MemoryBudgetBytes int64
	// MaxClusterSeriesPerHour 是一个集群在一个小时窗口里能写进后端的不同序列数
	// （--observability-write-cluster-max-series-per-hour），默认 50000（规格之外加的一层，S15；见
	// cardinality.go）。序列按改写后的标签集合计，长期存在的序列每个窗口记一次，所以它也是一个集群
	// 同时活跃的序列数的上限；窗口从这个集群在上一个窗口过期之后的第一次写入算起，到期从零开始。窗口
	// 里已有的序列照常写入；预算用完之后的新序列丢掉，计入 dropped_total{reason="cardinality"}，请求
	// 照常 204。白名单之下一个集群平常的序列约是每个 Pod 2 条、每个节点 6 条、每块 GPU 几条，50000 够
	// 两万来个 Pod；它是后端每小时上限（charts/observability 的 cardinality.maxHourlySeries，默认
	// 200000）的四分之一：窗口与后端的轮换不对齐，最坏时一个集群在后端的一个小时里写进两个窗口的量，
	// 也只占一半，挤不掉别的集群。
	//
	// 这一项与 MaxClusterSeriesPerDay、MaxTrackedSeries 都是每个网关副本各记各的（令牌桶与
	// MaxInFlightPerCluster 也是）：内核 chart 的 apiserver.replicas 为 N 时，一个集群的写入可能落到任何
	// 副本，它实际的预算是 N 倍，“四分之一”的关系只在单副本时成立。多副本时这三个标志要设为目标值
	// 除以副本数（批次 1 的待办，X2.5 接线时做；TestBackendChartMatchesLimits 按内核 chart 的默认副本数
	// 核对）。MaxSeriesLabelBytes 不记状态，与副本数无关。
	MaxClusterSeriesPerHour int
	// MaxClusterSeriesPerDay 是一个集群在一个天窗口（24 小时）里能写进后端的不同序列数
	// （--observability-write-cluster-max-series-per-day），默认 75000（规格之外加的一层，S15）。长期存在
	// 的序列每个天窗口只记一次，新序列（新 Pod、新节点）才多占预算。没有它，小时窗口每小时从零开始，
	// 一个只造新序列的集群一天能写进 24 倍的小时预算，一个集群就能占满后端每天的上限，那一天里所有
	// 集群的新序列都在后端被丢掉（检查点 1 复审）。它是后端每天上限（cardinality.maxDailySeries，默认
	// 300000）的四分之一，比小时预算多出的一半留给 Pod 换代带来的新序列；不小于 MaxClusterSeriesPerHour。
	// 天窗口过期时小时窗口跟着从零开始。副本数的影响同上。
	MaxClusterSeriesPerDay int
	// MaxTrackedSeries 是所有集群的小时窗口与天窗口里合计记着的序列数上限（一条序列在两个窗口里各算
	// 一次；--observability-write-max-tracked-series），默认 1000000（规格之外加的一层，S15）。到了上限，
	// 任何集群的新序列都丢掉（同样计入 reason="cardinality"）。它限住序列预算在网关里占的内存：每条
	// 序列只记一个 8 字节的哈希，哈希表翻倍增长，每条至多约 22 字节，默认上限下约 21 MiB，每个在写的
	// 集群另有两张 2 KiB 的起步表。取后端两个上限之和的两倍：平常先起作用的是后端的上限，这里是网关
	// 内存的兜底。不小于 MaxClusterSeriesPerHour 与 MaxClusterSeriesPerDay 之和（一个集群用满自己的
	// 预算时要放得下）。副本数的影响同上。
	MaxTrackedSeries int
}

// DefaultLimits 返回默认上限：规格 §4.2 的几项（解压后的上限改小，见 Limits），加上每集群的并发数、
// 内存预算与序列预算。
func DefaultLimits() Limits {
	return Limits{
		MaxBodyBytes:            4 << 20,
		MaxDecodedBytes:         16 << 20,
		MaxSeries:               100000,
		BytesPerSecond:          2 << 20,
		Burst:                   8 << 20,
		MaxInFlightPerCluster:   2,
		MemoryBudgetBytes:       96 << 20,
		MaxClusterSeriesPerHour: 50000,
		MaxClusterSeriesPerDay:  75000,
		MaxTrackedSeries:        1000000,
	}
}

// maxLimitBytes 是请求体与解压后上限的最大可设值（1 GiB），远大于任何合理的设置；有它，成本的计算
// 不会溢出，snappy 的最坏长度也总有定义。
const maxLimitBytes = 1 << 30

// Validate 检查上限都为正、不过大，一个最大的请求能放进令牌桶（否则它永远 429），也放得进内存预算
// （否则它永远等不到预留）；一个集群每天的序列预算不小于每小时的，两者之和不超过合计的上限。
func (l Limits) Validate() error {
	switch {
	case l.MaxBodyBytes <= 0, l.MaxDecodedBytes <= 0, l.MaxSeries <= 0, l.BytesPerSecond <= 0, l.Burst <= 0,
		l.MaxInFlightPerCluster <= 0, l.MemoryBudgetBytes <= 0, l.MaxClusterSeriesPerHour <= 0, l.MaxClusterSeriesPerDay <= 0,
		l.MaxTrackedSeries <= 0:
		return errors.New("observability write limits must all be positive")
	case l.MaxBodyBytes > maxLimitBytes, l.MaxDecodedBytes > maxLimitBytes:
		return fmt.Errorf("observability write body and decoded limits must not exceed %d bytes", maxLimitBytes)
	case l.Burst < l.MaxBodyBytes:
		return fmt.Errorf("observability write burst (%d) must be at least the maximum body size (%d)", l.Burst, l.MaxBodyBytes)
	case l.MaxTrackedSeries > maxTrackedSeriesLimit:
		return fmt.Errorf("observability write tracked series (%d) must not exceed %d", l.MaxTrackedSeries, maxTrackedSeriesLimit)
	case l.MaxClusterSeriesPerDay < l.MaxClusterSeriesPerHour:
		return fmt.Errorf("observability write per-cluster daily series budget (%d) must be at least the hourly one (%d)",
			l.MaxClusterSeriesPerDay, l.MaxClusterSeriesPerHour)
	case int64(l.MaxClusterSeriesPerHour)+int64(l.MaxClusterSeriesPerDay) > int64(l.MaxTrackedSeries):
		return fmt.Errorf("observability write per-cluster series budgets (%d per hour plus %d per day) must not exceed the tracked series limit (%d)",
			l.MaxClusterSeriesPerHour, l.MaxClusterSeriesPerDay, l.MaxTrackedSeries)
	}
	if c := l.maxRequestCost(); c > l.MemoryBudgetBytes {
		return fmt.Errorf("observability write memory budget (%d) must be at least the cost of the largest allowed request (%d)",
			l.MemoryBudgetBytes, c)
	}
	return nil
}

// requestOverhead 是一个请求在几块大缓冲之外的内存：snappy 编码用的哈希表（s2 从池里取，至多约
// 600 KiB）、改写用的标签切片、结果与错误。
const requestOverhead = 1 << 20

// maxSeriesGrowth 是集群 ID 最长（DNS 标签 63 个字符）时一条序列至多变长的字节数。
var maxSeriesGrowth = seriesGrowth(strings.Repeat("x", validation.DNS1123LabelMaxLength))

// decodeCost 是解压这一步要预留的字节数：请求体的缓冲（已经读进来，解压时还在用）、解压结果与固定
// 开销。
func decodeCost(bodyCap, decodedLen int) int64 {
	return int64(bodyCap) + int64(decodedLen) + requestOverhead
}

// rewriteCost 是改写与编码要预留的字节数：outCap 是改写输出的上限（outputBound），改写只分配这一次；
// snappy 按最坏长度分配编码缓冲，压得小时再复制一份恰好大小的（不到最坏长度的一半，见 encode）。
func rewriteCost(outCap int) int64 {
	enc := int64(snappy.MaxEncodedLen(outCap))
	if enc < 0 {
		// 超出 snappy 块的长度上限（4 GiB）：当作放不进任何预算。
		return math.MaxInt64
	}
	return int64(outCap) + enc + enc/2
}

// maxGrowable 是解压后 n 字节的报文里至多有几条可能留下的序列：每条至少占 minKeptSeriesBytes 加两
// 字节的字段头，总数又不超过 maxSeries。
func maxGrowable(n int64, maxSeries int) int {
	return int(min(int64(maxSeries), n/int64(minKeptSeriesBytes+2)))
}

// maxRequestCost 是这些上限之内一个请求至多预留的字节数（请求体缓冲的容量不超过 MaxBodyBytes+1，
// 见 readBody）。
func (l Limits) maxRequestCost() int64 {
	outCap := l.MaxDecodedBytes + int64(maxGrowable(l.MaxDecodedBytes, l.MaxSeries))*int64(maxSeriesGrowth)
	rc := rewriteCost(int(outCap))
	if rc == math.MaxInt64 {
		return rc
	}
	return decodeCost(int(l.MaxBodyBytes)+1, int(l.MaxDecodedBytes)) + rc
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
	// admitWait 是等本集群的位置与等内存预算各自的上限。
	admitWait = time.Second
	// bodyReadTimeout 是机器端点从收到请求头起读完请求体的时限。vmagent 的块至多几 MiB，经长连接
	// 送到网关用不了这么久；慢于它的连接占着本集群的位置，要尽快放掉。
	bodyReadTimeout = 15 * time.Second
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
	// series 是按序列预算筛的结果（只写进日志）。
	series cardinalityResult
	// reservedPeak 是这个请求从内存预算里预留的最大字节数，reservedCost 是数出序列之后降到的确切
	// 成本（测试用）。
	reservedPeak, reservedCost int64
}

// Proxy 是写入代理，可并发使用。
type Proxy struct {
	backend  Backend
	clusters ClusterState
	limits   Limits
	log      logr.Logger
	now      func() time.Time
	// budget 是内存预算（Limits.MemoryBudgetBytes），按字节加权。
	budget *semaphore.Weighted
	// reserved 是所有请求当前从预算里预留的字节数合计；onReserve 不为空时每次变化后收到它（测试用）。
	reserved  atomic.Int64
	onReserve func(total int64)
	// admitWait 与 bodyReadTimeout 是同名常量（测试里改短）。
	admitWait       time.Duration
	bodyReadTimeout time.Duration
	// noDeadline 保证“读请求体没法定时限”的日志只写一次。
	noDeadline sync.Once
	// policy 是改写时另加的筛选（白名单与标签字节数），series 是各集群的序列预算（S15，cardinality.go）。
	policy *proxyPolicy
	series *seriesLimiter

	mu        sync.Mutex
	buckets   map[assertion.ClusterID]*bucket
	warned    map[warnKey]time.Time
	slots     map[assertion.ClusterID]*clusterSlots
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
		backend:         b,
		clusters:        clusters,
		limits:          l,
		log:             log,
		now:             time.Now,
		budget:          semaphore.NewWeighted(l.MemoryBudgetBytes),
		admitWait:       admitWait,
		bodyReadTimeout: bodyReadTimeout,
		policy:          writeProxyPolicy,
		series:          newSeriesLimiter(l.MaxClusterSeriesPerHour, l.MaxClusterSeriesPerDay, l.MaxTrackedSeries),
		buckets:         map[assertion.ClusterID]*bucket{},
		warned:          map[warnKey]time.Time{},
		slots:           map[assertion.ClusterID]*clusterSlots{},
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
		bodyRead := p.bodyDeadline(w)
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
		respond(w, p.serve(ctx, request{id: id, header: r.Header, body: r.Body, size: r.ContentLength, bodyRead: bodyRead}))
	})
}

// bodyDeadline 给这个请求的读取定时限，返回读完请求体之后清掉时限的函数。
//
// 网关的 http.Server 只设了 ReadHeaderTimeout，请求体读多久没人管；本集群的位置挡住了慢慢送请求体
// 的连接去占别的集群的份额，时限再让它尽快放掉自己的位置。到时限还没读完的，读请求体失败（HTTP/1
// 随后关掉连接，HTTP/2 只关这个流）。时限从请求一进来就定：不读请求体就回应的请求（415、413 等），
// 服务端回应前也要读掉剩下的请求体，有时限它才不会被挂住。读完请求体之后清掉：HTTP/1 的服务端读完
// 请求体就在后台读连接，那里读超时会取消请求的 context，后端写入还要用它。读失败时不清，剩下的读取
// 照样到时限失败，连接随之关掉。
func (p *Proxy) bodyDeadline(w http.ResponseWriter) (clear func()) {
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(p.bodyReadTimeout)); err != nil {
		p.noDeadline.Do(func() {
			p.log.Info("observability.write: cannot set a read deadline on metrics write requests; only the per-cluster in-flight limit bounds slow bodies",
				"error", err.Error())
		})
		return nil
	}
	return func() { _ = rc.SetReadDeadline(time.Time{}) }
}

// Write 处理一个远程写入请求：h 是请求头（只看 Content-Encoding 与 Content-Type，一个也不转发），
// body 是请求体。id 是认证得到的集群 ID，盖到每条序列上。每个请求写一条审计日志。
//
// Write 不给读 body 定时限（它只拿到 io.Reader）：调用方要自己限住，否则送得慢的请求体会一直占着
// 这个集群的位置。MachineHandler 用 http.ResponseController 定了读超时；hub 中继（规格 §4.3 的
// FuncForwarder）所在的 HTTP 服务要设 ReadTimeout 或同样定读超时。
func (p *Proxy) Write(ctx context.Context, id assertion.ClusterID, h http.Header, body io.Reader) Result {
	return p.serve(ctx, request{id: id, header: h, body: body, size: -1})
}

// request 是一个写入请求的输入。
type request struct {
	id     assertion.ClusterID
	header http.Header
	body   io.Reader
	// size 是 Content-Length，不知道时为负。
	size int64
	// bodyRead 不为空时在完整读完请求体之后调用（清掉读超时）。
	bodyRead func()
}

func (p *Proxy) serve(ctx context.Context, req request) Result {
	start := p.now()
	res := p.write(ctx, req)
	p.record(ctx, req.id, start, res)
	return res
}

func (p *Proxy) write(ctx context.Context, req request) Result {
	id := req.id
	if err := validClusterID(string(id)); err != nil {
		// 集群 ID 来自认证（agent 的机器证书，或 hub 中继接线时给的 hub 集群 ID），不来自请求体。它不
		// 合法是服务端的状态问题（例如 hub 的集群 ID 还没解析出来、接线错了），不是客户端的错：回 503
		// 让采集器在磁盘上缓冲、稍后重试，不回 400（vmagent 收到 400 就丢掉这块数据）；也不先扣令牌桶、
		// 不为这个 ID 建表项。
		return Result{Code: http.StatusServiceUnavailable, RetryAfter: retryAfterUnavailable,
			Reason: "the writer's cluster identity is not resolved", cause: err}
	}
	if !snappyEncoded(req.header) {
		return Result{Code: http.StatusUnsupportedMediaType,
			Reason: "Content-Encoding must be snappy (Prometheus remote write 1.0; run vmagent with -remoteWrite.forcePromProto=true)"}
	}
	if !remoteWrite1(req.header) {
		return Result{Code: http.StatusUnsupportedMediaType,
			Reason: "Content-Type must be application/x-protobuf (Prometheus remote write 1.0)"}
	}
	if req.size > p.limits.MaxBodyBytes {
		return Result{Code: http.StatusRequestEntityTooLarge,
			Reason: fmt.Sprintf("request body exceeds %d bytes", p.limits.MaxBodyBytes)}
	}
	release, ok := p.acquireCluster(ctx, id)
	if !ok {
		return Result{Code: http.StatusTooManyRequests, RetryAfter: retryAfterRateLimited,
			Reason: "too many concurrent metrics writes from this cluster"}
	}
	defer release()
	raw, err := readBody(req.body, p.limits.MaxBodyBytes, req.size)
	switch {
	case errors.Is(err, errBodyTooLarge):
		return Result{Code: http.StatusRequestEntityTooLarge,
			Reason: fmt.Sprintf("request body exceeds %d bytes", p.limits.MaxBodyBytes)}
	case isTimeout(err):
		return Result{Code: http.StatusRequestTimeout, Reason: "request body was not received in time", cause: err}
	case err != nil:
		return Result{Code: http.StatusBadRequest, Reason: "cannot read request body", cause: err}
	}
	if req.bodyRead != nil {
		req.bodyRead()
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

	// 从这里起按要分配的字节数预留内存。一次预留整个上限（序列数还不知道，按解压后的长度能装下的
	// 最多序列算），数出序列之后再降到确切的成本：分两次预留会让几个请求各占着第一份、一起等第二份，
	// 谁也拿不到。
	admitCtx, cancel := context.WithTimeout(ctx, p.admitWait)
	defer cancel()
	resv := &reservation{p: p}
	defer func() { resv.shrinkTo(0) }()
	bodyCap := cap(raw) // 之后不再引用 raw，解压之后它就可以回收
	err = resv.grow(admitCtx, decodeCost(bodyCap, n)+
		rewriteCost(outputBound(n, maxGrowable(int64(n), p.limits.MaxSeries), string(id))))
	res.reservedPeak = resv.peak
	if err != nil {
		return overBudget(res, err)
	}
	decoded, err := snappy.Decode(nil, raw)
	if err != nil {
		res.Code, res.Reason, res.cause = http.StatusBadRequest, "body is not a snappy block", err
		return res
	}
	in, growable, err := countSeries(decoded, p.limits.MaxSeries)
	res.In = in
	switch {
	case errors.Is(err, ErrTooManySeries):
		res.Code, res.Reason = http.StatusRequestEntityTooLarge, fmt.Sprintf("more than %d series in one request", p.limits.MaxSeries)
		return res
	case err != nil:
		res.Code, res.Reason, res.cause = http.StatusBadRequest, "body is not a remote-write 1.0 WriteRequest", err
		return res
	}
	outCap := outputBound(len(decoded), growable, string(id))
	resv.shrinkTo(decodeCost(bodyCap, n) + rewriteCost(outCap))
	res.reservedCost = resv.n
	out, st, err := rewrite(decoded, string(id), make([]byte, 0, outCap), p.policy)
	res.Stats = st
	if err != nil {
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
	// 序列预算（S15）：放在集群可写的检查之后，被拒的请求不占本集群的预算，不能写的集群 ID 也不在
	// 网关里留下记录。筛的时候就地删掉，不另分配。
	out, res.series, err = p.series.admit(id, p.now(), out)
	if err != nil {
		res.Code, res.RetryAfter, res.Reason, res.cause = http.StatusServiceUnavailable, retryAfterUnavailable,
			"metrics write proxy internal error", err
		return res
	}
	if n := res.series.dropped; n > 0 {
		st.Series -= n
		st.Dropped[DropCardinality] += n
		res.Stats = st
	}
	if st.Series == 0 {
		res.Code = http.StatusNoContent
		return res
	}
	enc := encode(out)
	// 解压结果与改写输出从此不再用；后端写入（至多 10 秒）期间只占压缩后的这一份。
	resv.shrinkTo(int64(cap(enc)))
	code, err := p.backend.Write(ctx, enc)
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

// encode 压缩改写后的报文。snappy 按最坏长度分配编码缓冲（比输入还长一点）；压得小（不到一半）时
// 复制一份恰好大小的，大缓冲随即成为垃圾，后端写入期间只占压缩后的大小。
func encode(out []byte) []byte {
	enc := snappy.Encode(nil, out)
	if len(enc) > cap(enc)/2 {
		return enc
	}
	small := make([]byte, len(enc))
	copy(small, enc)
	return small
}

// overBudget 把预留失败映射成结果：等不到预留是 429；成本超过整个预算（Validate 之后不该出现）
// 是 413，免得客户端无休止地重试一个永远放不进去的请求。
func overBudget(res Result, err error) Result {
	if errors.Is(err, errOverBudget) {
		res.Code, res.Reason, res.cause = http.StatusRequestEntityTooLarge, "request needs more memory than the metrics write budget", err
		return res
	}
	res.Code, res.RetryAfter, res.Reason, res.cause = http.StatusTooManyRequests, retryAfterRateLimited, "metrics write memory budget exhausted", err
	return res
}

// clusterSlots 是一个集群同时在处理的写入请求的位置。refs 是占着位置与正在等位置的请求数，归零时
// 从表里删掉：表的大小随正在写入的集群数变化，不随历史上出现过的集群 ID 增长。
type clusterSlots struct {
	sem  chan struct{}
	refs int // 由 Proxy.mu 保护
}

// acquireCluster 占 id 的一个位置，至多等 admitWait。
func (p *Proxy) acquireCluster(ctx context.Context, id assertion.ClusterID) (release func(), ok bool) {
	p.mu.Lock()
	s := p.slots[id]
	if s == nil {
		s = &clusterSlots{sem: make(chan struct{}, p.limits.MaxInFlightPerCluster)}
		p.slots[id] = s
	}
	s.refs++
	p.mu.Unlock()
	unref := func() {
		p.mu.Lock()
		if s.refs--; s.refs == 0 {
			delete(p.slots, id)
		}
		p.mu.Unlock()
	}
	if !p.take(ctx, s.sem) {
		unref()
		return nil, false
	}
	return func() {
		<-s.sem
		unref()
	}, true
}

// take 往 sem 里放一个，至多等 admitWait。
func (p *Proxy) take(ctx context.Context, sem chan struct{}) bool {
	select {
	case sem <- struct{}{}:
		return true
	default:
	}
	t := time.NewTimer(p.admitWait)
	defer t.Stop()
	select {
	case sem <- struct{}{}:
		return true
	case <-t.C:
	case <-ctx.Done():
	}
	return false
}

// errOverBudget 表示一个请求的成本超过整个内存预算。
var errOverBudget = errors.New("request cost exceeds the memory budget")

// reservation 是一个请求从内存预算里预留的字节数，只在处理这个请求的 goroutine 里用。
type reservation struct {
	p    *Proxy
	n    int64
	peak int64
}

// grow 再预留 n 字节，等到 ctx 结束为止。
func (r *reservation) grow(ctx context.Context, n int64) error {
	if n > r.p.limits.MemoryBudgetBytes-r.n {
		// semaphore 对超过总量的请求会一直等到 ctx 结束；直接拒掉。
		return errOverBudget
	}
	if err := r.p.budget.Acquire(ctx, n); err != nil {
		return err
	}
	r.n += n
	r.peak = max(r.peak, r.n)
	r.p.noteReserved(n)
	return nil
}

// shrinkTo 把预留降到 n 字节，归还多出的部分。
//
// 先减计数、再还给 semaphore（grow 反过来：先拿到、再加计数），计数（reserved）因此任何时候都不超过
// semaphore 里实际占着的字节数，也就不超过预算。反过来的顺序下，还掉的字节可能先被别的请求拿走、
// 加进计数，计数一时会多出这一份（-race 下 TestBudgetBoundsConcurrentRequests 偶尔量到超出预算）。
func (r *reservation) shrinkTo(n int64) {
	if d := r.n - n; d > 0 {
		r.p.noteReserved(-d)
		r.n = n
		r.p.budget.Release(d)
	}
}

func (p *Proxy) noteReserved(delta int64) {
	total := p.reserved.Add(delta)
	if p.onReserve != nil {
		p.onReserve(total)
	}
}

// isTimeout 报告读请求体的错误是不是读超时（HTTP/1 的连接超时，或 HTTP/2 的流超时）。
func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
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

// readBody 读请求体，超过 maxBytes（或外层的 http.MaxBytesReader 先拦下）时返回 errBodyTooLarge。
// size 是 Content-Length（不知道时为负）：知道时一次分配 size+1 字节（多一个字节好读到 EOF，不必为它
// 扩容），否则从 64 KiB 起翻倍。缓冲的容量不超过 maxBytes+1，内存预算按它算（decodeCost）。
func readBody(body io.Reader, maxBytes, size int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	limit := maxBytes + 1
	initial := min(limit, 64<<10)
	if size >= 0 {
		initial = min(limit, size+1)
	}
	buf := make([]byte, 0, initial)
	for {
		if len(buf) == cap(buf) {
			if int64(len(buf)) >= limit {
				return nil, errBodyTooLarge
			}
			grown := make([]byte, len(buf), min(limit, 2*int64(cap(buf))))
			copy(grown, buf)
			buf = grown
		}
		n, err := body.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
				return nil, errBodyTooLarge
			}
			return nil, err
		}
	}
	if int64(len(buf)) > maxBytes {
		return nil, errBodyTooLarge
	}
	return buf, nil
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

	if res.Relabeled > 0 && p.shouldWarn(warnRelabeled, id) {
		// 冒充的迹象：客户端在写别的集群或租户的标签（也可能是采集配置写错了）。每集群每分钟至多一条。
		p.log.Info("observability.write.reservedLabelsOverwritten",
			"principal", principal, "via", viaFrom(ctx), "relabeled", res.Relabeled, "series", res.In)
	}
	if res.series.dropped > 0 && p.shouldWarn(warnSeriesLimited, id) {
		// 序列预算用完（S15）：这个集群在造大量新序列（也可能是集群确实大到超出了预算，要同时调大
		// --observability-write-cluster-max-series-per-{hour,day} 与后端的上限），或者所有集群合计到了上限。
		// 每集群每分钟至多一条。
		p.log.Info("observability.write.seriesLimited",
			"principal", principal, "via", viaFrom(ctx), "dropped", res.series.dropped,
			"hourlyLimitReached", res.series.hourLimit, "dailyLimitReached", res.series.dayLimit,
			"globalLimitReached", res.series.globalLimit,
			"hourlySeries", res.series.hourSeries, "hourlySeriesLimit", p.limits.MaxClusterSeriesPerHour,
			"dailySeries", res.series.daySeries, "dailySeriesLimit", p.limits.MaxClusterSeriesPerDay,
			"trackedSeriesLimit", p.limits.MaxTrackedSeries)
	}
	if n := res.Dropped[DropSeriesTooLarge]; n > 0 && p.shouldWarn(warnSeriesTooLarge, id) {
		// 标签部分超过 MaxSeriesLabelBytes 的序列（S15）：目录用到的序列远小于这个上限，出现它多半是
		// 有人在用大标签撑后端的索引；也可能是采集配置给序列加了多余的标签。不记标签的内容。每集群每
		// 分钟至多一条。
		p.log.Info("observability.write.seriesTooLarge",
			"principal", principal, "via", viaFrom(ctx), "dropped", n, "maxSeriesLabelBytes", MaxSeriesLabelBytes)
	}
}

// warnKind 是限频的告警日志的种类。
type warnKind uint8

const (
	warnRelabeled warnKind = iota
	warnSeriesLimited
	warnSeriesTooLarge
)

// warnKey 是告警日志限频的键：同一集群的同一种告警每 warnInterval 至多一条。
type warnKey struct {
	kind warnKind
	id   assertion.ClusterID
}

func (p *Proxy) shouldWarn(kind warnKind, id assertion.ClusterID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	k := warnKey{kind: kind, id: id}
	if last, ok := p.warned[k]; ok && now.Sub(last) < warnInterval {
		return false
	}
	p.warned[k] = now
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
	case http.StatusRequestTimeout:
		return metav1.StatusReasonTimeout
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
