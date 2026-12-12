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

import (
	"time"

	"matrspace.com/matrspace/internal/assertion"
)

// bucket 是一个集群的令牌桶，令牌是压缩后的请求体字节。
type bucket struct {
	tokens float64
	last   time.Time
}

// allow 从 id 的桶里取 n 个令牌；不够时不取、返回 false。新集群的桶是满的。
func (p *Proxy) allow(id assertion.ClusterID, n int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.sweepLocked(now)
	b := p.buckets[id]
	if b == nil {
		b = &bucket{tokens: float64(p.limits.Burst), last: now}
		p.buckets[id] = b
	}
	b.refill(now, p.limits)
	if b.tokens < float64(n) {
		return false
	}
	b.tokens -= float64(n)
	return true
}

func (b *bucket) refill(now time.Time, l Limits) {
	if elapsed := now.Sub(b.last); elapsed > 0 {
		b.tokens = min(float64(l.Burst), b.tokens+elapsed.Seconds()*float64(l.BytesPerSecond))
		b.last = now
	}
}

// sweepLocked 每分钟清一次：已经回满的桶与新建的桶等价，删掉；超过告警间隔的告警记录也删掉。
// 这样两张表的大小随“最近一分钟里写过的集群”变化，不随历史上出现过的集群 ID 增长。
func (p *Proxy) sweepLocked(now time.Time) {
	if now.Sub(p.lastSweep) < sweepInterval {
		return
	}
	p.lastSweep = now
	for id, b := range p.buckets {
		b.refill(now, p.limits)
		if b.tokens >= float64(p.limits.Burst) {
			delete(p.buckets, id)
		}
	}
	for id, t := range p.warned {
		if now.Sub(t) >= warnInterval {
			delete(p.warned, id)
		}
	}
}
