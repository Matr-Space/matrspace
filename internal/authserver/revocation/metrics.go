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

package revocation

import (
	"errors"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// 写入方的指标。没有标签：撤销的主体、用户都不进指标（高基数，也是身份信息）。
const (
	metricListFull    = "matr_identity_revocation_list_full"
	metricEscalations = "matr_identity_revocation_escalations_total"
	metricCompacted   = "matr_identity_revocation_compacted_total"
)

type writerMetrics struct {
	full        prometheus.Gauge
	escalations prometheus.Counter
	compacted   prometheus.Counter
}

var (
	writerMetricsMu    sync.Mutex
	writerMetricsCache = map[prometheus.Registerer]*writerMetrics{}
)

// writerMetricsFor 返回注册在 reg 上的指标；reg 为空时用 controller-runtime 的 metrics.Registry。同一注册
// 处只注册一次。
func writerMetricsFor(reg prometheus.Registerer) *writerMetrics {
	if reg == nil {
		reg = metrics.Registry
	}
	writerMetricsMu.Lock()
	defer writerMetricsMu.Unlock()
	if m, ok := writerMetricsCache[reg]; ok {
		return m
	}
	m := &writerMetrics{
		full: register(reg, prometheus.NewGauge(prometheus.GaugeOpts{
			Name: metricListFull,
			Help: "1 when the revocation list could not take a revocation even after escalating it to a User revocation; new tokens are not issued while it is 1. It returns to 0 after a later write succeeds or once the list has shrunk.",
		})),
		escalations: register(reg, prometheus.NewCounter(prometheus.CounterOpts{
			Name: metricEscalations,
			Help: "Total number of single revocations (session, grant, token) written as a User revocation because the revocation list was near or at its quota.",
		})),
		compacted: register(reg, prometheus.NewCounter(prometheus.CounterOpts{
			Name: metricCompacted,
			Help: "Total number of revocations (single ones and older User revocations) deleted because a newer User revocation for the same user covers them.",
		})),
	}
	writerMetricsCache[reg] = m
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
