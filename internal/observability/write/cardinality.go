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

// 按集群限制写进后端的序列基数（S15）。
//
// 后端是所有集群共用的一个 VictoriaMetrics 单节点（决定 OB-1）。令牌桶只限压缩后的字节数，挡不住一个
// 集群用很小的请求不停地造新序列（比如 up{x="<随机值>"}）：每条新序列都在后端的索引里留到保留期满
// （决定 OB-11，15 天），内存与磁盘随之涨到撑不住，重启后照样撑不住，所有集群的写入与查询一起失败。
// 写入代理在盖上 cluster_id 之后、送给后端之前加两层：
//
//  1. 指标名的白名单：只留固定查询目录引用的指标（catalog.MetricNames）与 up，其余计入
//     dropped_total{reason="not_in_catalog"}。阶段一只有固定查询（决定 OB-4），别的指标写进去没有
//     查询会读到，只占后端的序列预算。
//  2. 每集群每小时的序列预算：一个集群在一个窗口（一小时）里写进后端的不同序列（按改写后的标签集合
//     计）至多 Limits.MaxClusterSeriesPerHour 条。窗口里已有的序列照常写入；预算用完之后的新序列丢掉，
//     计入 dropped_total{reason="cardinality"}。所有集群合计记着的序列另有上限 Limits.MaxTrackedSeries，
//     它限住这一层在网关里占的内存。
//
// 只筛掉序列，不改返回码：请求照常 204（其余序列照常写入）。回 429 或 5xx 会让采集器把整块数据缓冲
// 下来反复重发，同一个窗口里重发的结果不会变，反而挤掉本集群正常的数据。
//
// 后端另以 -storage.maxHourlySeries 与 -storage.maxDailySeries 兜底（charts/observability 的
// cardinality.maxHourlySeries、cardinality.maxDailySeries）：它们管所有集群合计，这里管一个集群不能占满
// 它们。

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

// seriesWindow 是序列预算的窗口，与后端 -storage.maxHourlySeries 的口径相同。
const seriesWindow = time.Hour

// maxTrackedSeriesLimit 是 Limits.MaxTrackedSeries 的最大可设值（4194304）：哈希表每条至多约 22 字节，
// 到这里约 90 MiB，已经是网关容器内存上限（512 MiB）里能拿出来的极限；再大的规模要先扩后端。
const maxTrackedSeriesLimit = 1 << 22

// seriesLimiter 是各集群的序列预算，可并发使用。
type seriesLimiter struct {
	perCluster int
	global     int64
	// seed 是哈希的随机密钥，每个写入代理启动时随机生成：客户端算不出两条标签集合不同、哈希却相同的
	// 序列，没法让新序列冒充窗口里已有的序列绕过预算。
	seed maphash.Seed
	// tracked 是所有集群的窗口里记着的序列数合计，不超过 global。
	tracked atomic.Int64
	// allocated 是各集群的哈希表累计分配的字节数（测试用）。这块内存跨请求存在、由 global 限住，
	// 不在请求的内存预算（Limits.MemoryBudgetBytes）里。
	allocated atomic.Int64

	mu        sync.Mutex
	clusters  map[assertion.ClusterID]*clusterSeries
	lastSweep time.Time
}

// clusterSeries 是一个集群当前窗口里写过的序列。
type clusterSeries struct {
	mu sync.Mutex
	// start 是窗口的起点：上一个窗口过期之后的第一次写入。
	start time.Time
	set   seriesSet
	// removed 表示窗口过期、已从表里删掉（计数已从 tracked 减去）；拿着它的请求要重新取。
	removed bool
}

func newSeriesLimiter(perCluster, global int) *seriesLimiter {
	return &seriesLimiter{
		perCluster: perCluster,
		global:     int64(global),
		seed:       maphash.MakeSeed(),
		clusters:   map[assertion.ClusterID]*clusterSeries{},
	}
}

// cardinalityResult 是按预算筛一个请求的结果。
type cardinalityResult struct {
	// dropped 是因预算丢掉的新序列数。
	dropped int
	// clusterLimit 与 globalLimit 记下新序列是被本集群的预算还是被合计的上限挡住的（可以都有）。
	clusterLimit, globalLimit bool
	// clusterSeries 是筛完之后本集群这个窗口记着的序列数。
	clusterSeries int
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
	res.clusterSeries = cs.set.n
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

// admitOne 决定一条序列能不能写：窗口里已有的照写；新序列在本集群的预算与合计的上限都还有余量时
// 记下并写，否则丢掉。
func (l *seriesLimiter) admitOne(cs *clusterSeries, h uint64, res *cardinalityResult) bool {
	i, found := cs.set.find(h)
	if found {
		return true
	}
	if cs.set.n >= l.perCluster {
		res.clusterLimit = true
		return false
	}
	if l.tracked.Add(1) > l.global {
		l.tracked.Add(-1)
		res.globalLimit = true
		return false
	}
	l.allocated.Add(cs.set.insert(i, h))
	return true
}

// lockCluster 取 id 当前窗口的记录并锁住它；窗口过期了就从零开一个新窗口（上一个窗口记着的序列数从
// 合计里减去）。
func (l *seriesLimiter) lockCluster(id assertion.ClusterID, now time.Time) *clusterSeries {
	for {
		l.mu.Lock()
		l.sweepLocked(now)
		cs := l.clusters[id]
		if cs == nil {
			cs = &clusterSeries{start: now}
			l.clusters[id] = cs
		}
		l.mu.Unlock()
		cs.mu.Lock()
		if cs.removed {
			// 在两把锁之间被清理删掉了：重新取，表里已经没有它，下一轮新建。
			cs.mu.Unlock()
			continue
		}
		if now.Sub(cs.start) >= seriesWindow {
			l.tracked.Add(-int64(cs.set.n))
			cs.set.reset()
			cs.start = now
		}
		return cs
	}
}

// sweepLocked 每分钟清一次窗口已过期的集群：它们在窗口过期之后没再写，记着的序列没用了，内存随之
// 放掉。所以表的大小随最近一小时里写过的集群变化，不随历史上出现过的集群 ID 增长。正被请求用着的
// （锁不到的）留到下一次。锁的顺序总是先 l.mu 后 cs.mu，lockCluster 拿 cs.mu 时不拿 l.mu。
func (l *seriesLimiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < sweepInterval {
		return
	}
	l.lastSweep = now
	for id, cs := range l.clusters {
		if !cs.mu.TryLock() {
			continue
		}
		if now.Sub(cs.start) >= seriesWindow {
			l.tracked.Add(-int64(cs.set.n))
			cs.set.reset()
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

// seriesSet 是一个集群当前窗口里写过的序列：标签部分的 64 位带密钥哈希，开放寻址、线性探测，0 是
// 空槽。装填率超过 3/4 时翻倍，所以每条序列占 8/0.75 到 8/0.375 字节（约 11 到 22 字节）。只存哈希、
// 不存标签：一条序列的标签可以长到几十 KiB。两条不同序列的 64 位哈希偶然相同的概率可以忽略；相同时
// 后一条照常写入，不会被误丢。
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
