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

package longconn

import (
	"context"
	"errors"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// 指标（长连接规格 W3）。标签只有 kind（Kind 的几个值）与 reason（取消原因的标签、completed、canceled；
// 拒绝时 limit、取消原因的标签如 shutdown、session_revoked，以及 canceled、error，见 rejectReason），不带
// 集群与用户：集群数与用户数不设上限，带上它们指标就成了高基数。按集群排查看 longconn start / end 日志。
const (
	metricActive   = "matr_gateway_long_connections"
	metricClosed   = "matr_gateway_long_connections_closed_total"
	metricRejected = "matr_gateway_long_connections_rejected_total"

	rejectLimit    = "limit"
	rejectShutdown = "shutdown" // 与 ErrShutdown 的标签相同
	rejectError    = "error"
)

// rejectReason 返回准入拒绝的 reason 标签（低基数）：每集群上限为 limit；本包的取消原因（退出、Revalidate
// 发现的撤销、登记期间被关闭）取原因的标签；登记期间 parent 结束为 canceled；Revalidate 的其他错误
// （状态读不到等）为 error。
func rejectReason(err error) string {
	var c *Cause
	switch {
	case errors.Is(err, ErrTooManyConnections):
		return rejectLimit
	case errors.As(err, &c) && c != nil:
		return c.label
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return reasonCanceled
	}
	return rejectError
}

type metricSet struct {
	active   *prometheus.GaugeVec
	closed   *prometheus.CounterVec
	rejected *prometheus.CounterVec
}

var (
	metricsMu    sync.Mutex
	metricsCache = map[prometheus.Registerer]*metricSet{}
)

// metricsFor 返回注册在 reg 上的指标；reg 为空时用 controller-runtime 的 metrics.Registry。同一注册处
// 只注册一次，之后的登记表共用（测试里会建多个登记表）。
func metricsFor(reg prometheus.Registerer) *metricSet {
	if reg == nil {
		reg = metrics.Registry
	}
	metricsMu.Lock()
	defer metricsMu.Unlock()
	if m, ok := metricsCache[reg]; ok {
		return m
	}
	m := &metricSet{
		active: register(reg, prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: metricActive,
			Help: "Number of long connections (exec, attach, port-forward, watch, follow logs, MCP streams) currently registered by the gateway.",
		}, []string{"kind"})),
		closed: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: metricClosed,
			Help: "Total number of long connections that ended, by kind and close reason.",
		}, []string{"kind", "reason"})),
		rejected: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: metricRejected,
			Help: "Total number of long connections rejected at admission (per-cluster limit, shutdown, or credential or user revoked during admission).",
		}, []string{"reason"})),
	}
	metricsCache[reg] = m
	return m
}

// register 注册 c；同名同定义的指标已注册（例如别的代码先注册了）时沿用已有的那个。
func register[C prometheus.Collector](reg prometheus.Registerer, c C) C {
	if err := reg.Register(c); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			if existing, ok := are.ExistingCollector.(C); ok {
				return existing
			}
		}
		panic(err)
	}
	return c
}
