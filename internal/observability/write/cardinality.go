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

package write

// 按集群限制写进后端的序列基数与索引的字节数（S15）。
//
// 后端是所有集群共用的一个 VictoriaMetrics 单节点（决定 OB-1）。令牌桶只限压缩后的字节数，挡不住一个
// 集群用很小的请求不停地造新序列（比如 up{x="<随机值>"}），也挡不住把每条序列做得很大：每条新序列的
// 标签都写进后端的索引、留到保留期满（决定 OB-11，15 天），内存与磁盘随之涨到撑不住，重启后照样
// 撑不住，所有集群的写入与查询一起失败。写入代理在盖上 cluster_id 之后、送给后端之前加三层：
//
//  1. 指标名的白名单：只留固定查询目录引用的指标（catalog.MetricNames）与 up，其余计入
//     dropped_total{reason="not_in_catalog"}。阶段一只有固定查询（决定 OB-4），别的指标写进去没有
//     查询会读到，只占后端的序列预算。
//  2. 每条序列标签部分的字节数上限 MaxSeriesLabelBytes，超过的计入
//     dropped_total{reason="series_too_large"}。序列预算只限条数，有了这一层，条数乘上它才是索引
//     字节数的上限。
//  3. 每集群的序列预算，与后端 -storage.maxHourlySeries、-storage.maxDailySeries 的口径相同：一个集群
//     在一个小时窗口里写进后端的不同序列（按改写后的标签集合计）至多 Limits.MaxClusterSeriesPerHour 条，
//     在一个天窗口里至多 Limits.MaxClusterSeriesPerDay 条。窗口里已有的序列照常写入；预算用完之后的
//     新序列丢掉，计入 dropped_total{reason="cardinality"}。所有集群的窗口合计记着的序列另有上限
//     Limits.MaxTrackedSeries，它限住这一层在网关里占的内存。
//
// 两个窗口都按“写过的不同序列”计，长期存在的序列每个小时窗口记一次、每个天窗口记一次，与后端两个
// 上限的过滤器一样（它们对每条写进来的序列都记，不只记新建的）。只有天窗口不够：天窗口里已有的序列
// 每小时照写，一个集群攒满天预算之后每小时都会把这么多条写进后端的小时过滤器，超过小时上限的四分之一。
// 只有小时窗口也不够：窗口每小时从零开始，一个集群一天能造 24 倍的新序列，一个集群就能占满后端的天
// 上限（检查点 1 复审）。
//
// 只筛掉序列，不改返回码：请求照常 204（其余序列照常写入）。回 429 或 5xx 会让采集器把整块数据缓冲
// 下来反复重发，同一个窗口里重发的结果不会变，反而挤掉本集群正常的数据。
//
// 后端另以 -storage.maxHourlySeries 与 -storage.maxDailySeries 兜底（charts/observability 的
// cardinality.maxHourlySeries、cardinality.maxDailySeries）：它们管所有集群合计，这里管一个集群不能占满
// 它们。窗口从各集群的第一次写入算起，与后端过滤器的轮换不对齐，最坏时一个集群在后端的一个轮换周期里
// 写进两个窗口的量；每集群的预算取后端上限的四分之一，这时也只占一半（chart_test.go 核对默认值）。
//
// 序列预算与合计的上限记在每个网关进程的内存里：内核 chart 的 apiserver.replicas 为 N 时，一个集群的
// 写入可能落到任何副本，它实际的预算是 N 倍（见 Limits.MaxClusterSeriesPerHour）。标签字节数的上限
// 不记状态，与副本数无关。

import (
	"errors"
	"hash/maphash"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/observability/catalog"
)

// MaxSeriesLabelBytes 是写入代理收下的一条序列标签部分的字节数上限，1 KiB（S15，规格之外加的一层）。
// 按改写后的远程写入报文计：全部标签（含 cluster_id）连同各自的字段头与长度，也就是 nextSeries 取出的
// 那一段。超过的整条丢掉，计入 dropped_total{reason="series_too_large"}。只有写入代理这样筛，导出的
// Rewrite 与规格 §4.2 每个标签 4 KiB 的规则不变。
//
// 为什么要它：序列预算限的是条数，后端索引占的磁盘却随标签的字节数涨。每个标签对要在 VictoriaMetrics
// 的索引里写几遍（序列 ID 到名字、全局的标签索引、按天的标签索引，约 3 遍，估计值、未在后端实测），
// 一直留到保留期满。没有这个上限，一条序列可以带近 40 个各 4 KiB 的标签，预算之内的条数也能在几小时里
// 写满后端的卷（检查点 1 复审的复现：一个集群在令牌桶的速率下每小时约 7.5 GiB 压不动的标签数据）。有了
// 它，后端每天的上限乘上它就是索引一天里至多新增的量，charts/observability 的卷按这个量核对
// （TestBackendChartMatchesLimits）。它不记状态，网关有几个副本都一样。
//
// 为什么是 1 KiB：目录用到的序列都在它之内。kubelet 的 pod_*、node_* 与 cadvisor 的 machine_* 不到
// 0.5 KiB；最长的是 dcgm-exporter 的序列（gpu、UUID、pci_bus_id、device、modelName、Hostname、驱动版本、
// 被改名的 exported_namespace、exported_pod、exported_container，加上 job、instance、namespace、pod、
// node、cluster_id），Pod 名、节点名、命名空间、容器名与集群 ID 都取到 63 个字符时约 0.85 KiB
// （TestCatalogSeriesFitLabelBytes 要求留出一成余量）。再大就要把天上限调小或把卷调大，见
// charts/observability 的 values.yaml。
const MaxSeriesLabelBytes = 1 << 10

// proxyPolicy 是写入代理在改写时另加的筛选（S15）。导出的 Rewrite 不用它（传 nil），只改写标签。
type proxyPolicy struct {
	// allow 是指标名的白名单，不在其中的序列计入 DropNotInCatalog。
	allow metricAllowlist
	// maxLabelBytes 是一条序列标签部分的字节数上限，超过的计入 DropSeriesTooLarge。
	maxLabelBytes int
}

// writeProxyPolicy 是写入代理的筛选：目录的白名单与 MaxSeriesLabelBytes。
var writeProxyPolicy = &proxyPolicy{allow: catalogAllowlist, maxLabelBytes: MaxSeriesLabelBytes}

// metricAllowlist 是指标名的白名单。
type metricAllowlist map[string]struct{}

// allows 报告 name 在不在白名单里。以 string(name) 作键查表不分配内存。
func (a metricAllowlist) allows(name []byte) bool {
	_, ok := a[string(name)]
	return ok
}

// catalogAllowlist 是写入代理的白名单：目录引用的指标名，加上 up。up 由采集器为每个抓取目标生成，
// 目录里采集器的新鲜度与目标状态两条查询读它；即使目录以后不再引用它也要留着，它是判断采集器还在
// 不在工作的依据。
var catalogAllowlist = func() metricAllowlist {
	a := metricAllowlist{"up": {}}
	for _, n := range catalog.MetricNames() {
		a[n] = struct{}{}
	}
	return a
}()

// AllowedMetricNames 返回写入代理写进后端的全部指标名（按字典序）：固定查询目录引用的指标名与 up。
// 不在其中的序列在网关被丢掉；采集器那一侧可以按同一份清单先筛，不必把注定被丢的序列送过长连接。
func AllowedMetricNames() []string {
	return slices.Sorted(maps.Keys(catalogAllowlist))
}

const (
	// hourWindow 与 dayWindow 是序列预算的两个窗口，与后端 -storage.maxHourlySeries、
	// -storage.maxDailySeries 的口径相同。
	hourWindow = time.Hour
	dayWindow  = 24 * time.Hour
)

// maxTrackedSeriesLimit 是 Limits.MaxTrackedSeries 的最大可设值（4194304）：哈希表每条至多约 22 字节，
// 到这里约 90 MiB，已经是网关容器内存上限（512 MiB）里能拿出来的极限；再大的规模要先扩后端。
const maxTrackedSeriesLimit = 1 << 22

// seriesLimiter 是各集群的序列预算，可并发使用。
type seriesLimiter struct {
	perHour, perDay int
	global          int64
	// seed 是哈希的随机密钥，每个写入代理启动时随机生成：客户端算不出两条标签集合不同、哈希却相同的
	// 序列，没法让新序列冒充窗口里已有的序列绕过预算。
	seed maphash.Seed
	// tracked 是所有集群的小时窗口与天窗口里记着的序列数合计（一条序列在两个窗口里各算一次），
	// 不超过 global。
	tracked atomic.Int64
	// allocated 是各集群的哈希表累计分配的字节数（测试用）。这块内存跨请求存在、由 global 限住，
	// 不在请求的内存预算（Limits.MemoryBudgetBytes）里。
	allocated atomic.Int64

	mu        sync.Mutex
	clusters  map[assertion.ClusterID]*clusterSeries
	lastSweep time.Time
}

// clusterSeries 是一个集群当前两个窗口里写过的序列。小时窗口里的序列总在天窗口里：新序列两边都记，
// 天窗口过期时小时窗口跟着清空。
type clusterSeries struct {
	mu   sync.Mutex
	hour budgetWindow
	day  budgetWindow
	// removed 表示两个窗口都已清空、记录已从表里删掉；拿着它的请求要重新取。
	removed bool
}

// budgetWindow 是一个窗口里写过的序列。
type budgetWindow struct {
	// start 是窗口的起点：上一个窗口过期之后的第一次写入。为零表示窗口还没开始，或已过期清空、
	// 等下一次写入再开始（清理时不提前开窗，窗口不会因此变短）。
	start time.Time
	set   seriesSet
}

// expired 报告窗口在 now 是否已过期（长 d）。
func (w *budgetWindow) expired(now time.Time, d time.Duration) bool {
	return !w.start.IsZero() && now.Sub(w.start) >= d
}

// clear 清空窗口，返回清掉的序列数。
func (w *budgetWindow) clear() int {
	n := w.set.n
	w.set.reset()
	w.start = time.Time{}
	return n
}

func newSeriesLimiter(perHour, perDay, global int) *seriesLimiter {
	return &seriesLimiter{
		perHour:  perHour,
		perDay:   perDay,
		global:   int64(global),
		seed:     maphash.MakeSeed(),
		clusters: map[assertion.ClusterID]*clusterSeries{},
	}
}

// cardinalityResult 是按预算筛一个请求的结果。
type cardinalityResult struct {
	// dropped 是因预算丢掉的新序列数。
	dropped int
	// hourLimit、dayLimit 与 globalLimit 记下新序列是被本集群的小时预算、天预算还是被合计的上限
	// 挡住的（可以不止一项）。
	hourLimit, dayLimit, globalLimit bool
	// hourSeries 与 daySeries 是筛完之后本集群两个窗口记着的序列数。
	hourSeries, daySeries int
}

// errNotRewritten 表示要筛的报文不是 rewrite 的输出（不该出现）。
var errNotRewritten = errors.New("observability write: series budget got a request that was not rewritten")

// admit 按 id 的预算筛改写后的报文 out，就地删掉预算之外的新序列，返回剩下的报文（与 out 共用底层
// 数组，不分配）。now 决定窗口。
func (l *seriesLimiter) admit(id assertion.ClusterID, now time.Time, out []byte) ([]byte, cardinalityResult, error) {
	cs := l.lockCluster(id, now)
	defer cs.mu.Unlock()
	var res cardinalityResult
	w := 0
	for r := 0; r < len(out); {
		labels, n, err := nextSeries(out[r:])
		if err != nil {
			return nil, res, err
		}
		if l.admitOne(cs, l.hash(labels), &res) {
			if w != r {
				copy(out[w:], out[r:r+n])
			}
			w += n
		} else {
			res.dropped++
		}
		r += n
	}
	res.hourSeries, res.daySeries = cs.hour.set.n, cs.day.set.n
	trackedSeries.Set(float64(l.tracked.Load()))
	return out[:w], res, nil
}

// hash 是标签部分的带密钥哈希；0 留作空槽，哈希值为 0 时记为 1。
func (l *seriesLimiter) hash(labels []byte) uint64 {
	if h := maphash.Bytes(l.seed, labels); h != 0 {
		return h
	}
	return 1
}

// admitOne 决定一条序列能不能写：这个小时窗口里已有的照写；否则要本集群的小时预算有余量，不在天窗口
// 里的还要天预算有余量，再加上合计的上限放得下（两个窗口各记一条），才记下并写，否则丢掉。
func (l *seriesLimiter) admitOne(cs *clusterSeries, h uint64, res *cardinalityResult) bool {
	hi, inHour := cs.hour.set.find(h)
	if inHour {
		return true
	}
	if cs.hour.set.n >= l.perHour {
		res.hourLimit = true
		return false
	}
	di, inDay := cs.day.set.find(h)
	need := int64(1)
	if !inDay {
		if cs.day.set.n >= l.perDay {
			res.dayLimit = true
			return false
		}
		need = 2
	}
	if l.tracked.Add(need) > l.global {
		l.tracked.Add(-need)
		res.globalLimit = true
		return false
	}
	if !inDay {
		l.allocated.Add(cs.day.set.insert(di, h))
	}
	l.allocated.Add(cs.hour.set.insert(hi, h))
	return true
}

// lockCluster 取 id 的记录并锁住它，过期的窗口先清空（记着的序列数从合计里减去），没开始的窗口从
// now 开始。
func (l *seriesLimiter) lockCluster(id assertion.ClusterID, now time.Time) *clusterSeries {
	for {
		l.mu.Lock()
		l.sweepLocked(now)
		cs := l.clusters[id]
		if cs == nil {
			cs = &clusterSeries{}
			l.clusters[id] = cs
		}
		l.mu.Unlock()
		cs.mu.Lock()
		if cs.removed {
			// 在两把锁之间被清理删掉了：重新取，表里已经没有它，下一轮新建。
			cs.mu.Unlock()
			continue
		}
		l.expireLocked(cs, now)
		if cs.hour.start.IsZero() {
			cs.hour.start = now
		}
		if cs.day.start.IsZero() {
			cs.day.start = now
		}
		return cs
	}
}

// expireLocked 清空 cs 已过期的窗口（cs.mu 已锁住）。天窗口过期时小时窗口一起清空：小时窗口里的
// 序列不在新的天窗口里，留着它们就能在新的一天里不计入天预算地写下去。
func (l *seriesLimiter) expireLocked(cs *clusterSeries, now time.Time) {
	freed := 0
	if cs.day.expired(now, dayWindow) {
		freed += cs.day.clear() + cs.hour.clear()
	} else if cs.hour.expired(now, hourWindow) {
		freed += cs.hour.clear()
	}
	if freed > 0 {
		l.tracked.Add(-int64(freed))
	}
}

// sweepLocked 每分钟清一次各集群已过期的窗口：不再写的集群记着的序列没用了，从合计里减去，内存随之
// 放掉；两个窗口都空了的集群从表里删掉。所以表的大小随最近一天里写过的集群变化，不随历史上出现过的
// 集群 ID 增长。正被请求用着的（锁不到的）留到下一次。锁的顺序总是先 l.mu 后 cs.mu，lockCluster 拿
// cs.mu 时不拿 l.mu。
func (l *seriesLimiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < sweepInterval {
		return
	}
	l.lastSweep = now
	for id, cs := range l.clusters {
		if !cs.mu.TryLock() {
			continue
		}
		l.expireLocked(cs, now)
		if cs.hour.set.n == 0 && cs.day.set.n == 0 {
			cs.removed = true
			delete(l.clusters, id)
		}
		cs.mu.Unlock()
	}
	trackedSeries.Set(float64(l.tracked.Load()))
}

// nextSeries 解析 b 开头的一条序列（rewrite 的输出），返回它的标签部分与这条序列连同字段头的长度。
// rewrite 把标签按名字排好、放在每条序列的最前面，长度用最短的 varint，所以标签部分是连续的一段，
// 标签集合相同的序列这一段的字节也相同。
func nextSeries(b []byte) (labels []byte, n int, err error) {
	num, typ, tn := protowire.ConsumeTag(b)
	if tn < 0 || num != fieldWriteRequestTimeseries || typ != protowire.BytesType {
		return nil, 0, errNotRewritten
	}
	ts, m := protowire.ConsumeBytes(b[tn:])
	if m < 0 {
		return nil, 0, errNotRewritten
	}
	end := 0
	for end < len(ts) {
		num, typ, fn := protowire.ConsumeTag(ts[end:])
		if fn < 0 {
			return nil, 0, errNotRewritten
		}
		if num != fieldTimeSeriesLabels {
			break
		}
		if typ != protowire.BytesType {
			return nil, 0, errNotRewritten
		}
		_, vn := protowire.ConsumeBytes(ts[end+fn:])
		if vn < 0 {
			return nil, 0, errNotRewritten
		}
		end += fn + vn
	}
	if end == 0 {
		// 改写后的每条序列至少有 __name__ 与 cluster_id 两个标签。
		return nil, 0, errNotRewritten
	}
	return ts[:end], tn + m, nil
}

// seriesSet 是一个集群一个窗口里写过的序列：标签部分的 64 位带密钥哈希，开放寻址、线性探测，0 是
// 空槽。装填率超过 3/4 时翻倍，所以每条序列占 8/0.75 到 8/0.375 字节（约 11 到 22 字节）。只存哈希、
// 不存标签：标签部分可以长到 MaxSeriesLabelBytes，比哈希大两个数量级。两条不同序列的 64 位哈希偶然
// 相同的概率可以忽略；相同时后一条照常写入，不会被误丢。
type seriesSet struct {
	slots []uint64 // 长度是 2 的幂，或为空
	n     int
}

// minSeriesSlots 是哈希表起步的槽数（2 KiB）。
const minSeriesSlots = 256

// find 返回 h 所在的槽，或者它该放进去的空槽；还没有槽时返回 -1。
func (s *seriesSet) find(h uint64) (int, bool) {
	if len(s.slots) == 0 {
		return -1, false
	}
	mask := uint64(len(s.slots) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		switch s.slots[i] {
		case h:
			return int(i), true
		case 0:
			return int(i), false
		}
	}
}

// insert 把不在集合里的 h 放进 find 给出的槽 i；要扩容时先扩容再找槽。返回这次新分配的字节数。
func (s *seriesSet) insert(i int, h uint64) (allocated int64) {
	if i < 0 || (s.n+1)*4 > len(s.slots)*3 {
		allocated = s.grow()
		i, _ = s.find(h)
	}
	s.slots[i] = h
	s.n++
	return allocated
}

func (s *seriesSet) grow() int64 {
	old := s.slots
	s.slots = make([]uint64, max(minSeriesSlots, 2*len(old)))
	mask := uint64(len(s.slots) - 1)
	for _, h := range old {
		if h == 0 {
			continue
		}
		i := h & mask
		for s.slots[i] != 0 {
			i = (i + 1) & mask
		}
		s.slots[i] = h
	}
	return int64(8 * len(s.slots))
}

// reset 清空集合并放掉哈希表：新窗口按实际的序列数重新长，前一个窗口里一时的高峰不会一直占着内存。
func (s *seriesSet) reset() {
	s.slots, s.n = nil, 0
}
