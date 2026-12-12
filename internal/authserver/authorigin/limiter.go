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

package authorigin

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// 登录失败限速（RFC 0001 §4.2 第 6 步“认证失败限速”的最小形态），与主入口 authserver.Local 同一组取值：
// 同一来源地址或同一用户名在 5 分钟内失败 10 次后，拒绝到窗口过去。只在进程内存里。
//
// 与主入口各计各的（authserver.Local 的计数器不导出）：同一个用户名在两处合计每 5 分钟至多 20 次。合成
// 一个计数器要改 authserver.Local，留作跟进。
const (
	failureWindow = 5 * time.Minute
	failureLimit  = 10
	// maxLimiterKeys 是计数表的大小：超过时先清掉窗口外的项，防止被大量不同的用户名撑大。
	maxLimiterKeys = 10000
)

type failureLimiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func (f *failureLimiter) keys(ip, name string) []string {
	return []string{"ip:" + ip, "user:" + strings.ToLower(name)}
}

func (f *failureLimiter) allow(ip, name string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys(ip, name) {
		if len(f.recent(k, now)) >= failureLimit {
			return false
		}
	}
	return true
}

// recent 返回 k 在窗口内的失败时刻，顺带清掉窗口外的。调用方持锁。
func (f *failureLimiter) recent(k string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range f.m[k] {
		if now.Sub(t) < failureWindow {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(f.m, k)
	} else {
		f.m[k] = keep
	}
	return keep
}

func (f *failureLimiter) fail(ip, name string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string][]time.Time{}
	}
	if len(f.m) > maxLimiterKeys {
		for k := range f.m {
			f.recent(k, now)
		}
	}
	for _, k := range f.keys(ip, name) {
		f.m[k] = append(f.recent(k, now), now)
	}
}

// reset 在登录成功后清掉该用户名的计数（来源地址的不清：同一地址上的猜测不因猜中一个而归零）。
func (f *failureLimiter) reset(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.m, "user:"+strings.ToLower(name))
}

// clientIP 取直连的对端地址。不信任 X-Forwarded-For：网关直接对外监听（总体设计 4.1），前面没有可信的代理。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
