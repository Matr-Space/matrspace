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
	"errors"
	"strconv"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// 指标（注册到 controller-runtime 的 metrics.Registry，internal/health 输出的就是它）。标签取值都是固定的
// 几个，不带集群、ServiceAccount、Pod：一个进程只有一个中继，按调用方排查看日志。
const (
	metricRequests  = "matr_observability_relay_requests_total"
	metricAuth      = "matr_observability_relay_authentications_total"
	metricUpstream  = "matr_observability_relay_upstream_responses_total"
	metricBytes     = "matr_observability_relay_forwarded_bytes_total"
	metricInFlight  = "matr_observability_relay_in_flight_requests"
	upstreamError   = "error" // 没有拿到上游的回答
	upstreamOther   = "other" // 不在透传表里的状态码
	authAllowed     = "allowed"
	authDenied      = "denied"
	authUnavailable = "unavailable"
	authBusy        = "busy"
)

type metricSet struct {
	requests *prometheus.CounterVec
	auth     *prometheus.CounterVec
	upstream *prometheus.CounterVec
	bytes    prometheus.Counter
	inFlight prometheus.Gauge
}

var (
	metricsMu    sync.Mutex
	metricsCache = map[prometheus.Registerer]*metricSet{}
)

// metricsFor 返回注册在 reg 上的指标；reg 为空时用 controller-runtime 的 metrics.Registry。同一注册处只注册
// 一次（测试里会建多个 Server）。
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
		requests: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: metricRequests,
			Help: "Total number of requests answered by the metrics relay, by HTTP status code returned to the collector.",
		}, []string{"code"})),
		auth: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: metricAuth,
			Help: "Total number of bearer token authentications by the metrics relay, by result (allowed, denied, unavailable, busy).",
		}, []string{"result"})),
		upstream: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: metricUpstream,
			Help: "Total number of upstream responses to forwarded writes, by upstream status code (\"other\" for codes not passed through, \"error\" when no response was received).",
		}, []string{"code"})),
		bytes: register(reg, prometheus.NewCounter(prometheus.CounterOpts{
			Name: metricBytes,
			Help: "Total number of request body bytes forwarded upstream by the metrics relay.",
		})),
		inFlight: register(reg, prometheus.NewGauge(prometheus.GaugeOpts{
			Name: metricInFlight,
			Help: "Number of authenticated writes the metrics relay is currently forwarding.",
		})),
	}
	metricsCache[reg] = m
	return m
}

// register 注册 c；同名同定义的指标已注册时沿用已有的那个。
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

// upstreamLabel 是上游状态码的标签值：透传表里的照写，其余记作 other。
func upstreamLabel(code int) string {
	if passThrough(code) {
		return strconv.Itoa(code)
	}
	return upstreamOther
}
