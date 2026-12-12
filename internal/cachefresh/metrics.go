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

package cachefresh

import (
	"errors"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// MetricStale 是落后指标的名字（MCP 规格 §18；决定 K-40）。标签只有 kind（Kind 的几个固定值）。
const MetricStale = "matr_identity_cache_stale"

var (
	gaugesMu sync.Mutex
	gauges   = map[prometheus.Registerer]*prometheus.GaugeVec{}
)

// staleGauge 返回注册在 reg 上的落后指标；reg 为空时用 controller-runtime 的 metrics.Registry。同一注册处
// 只注册一次，之后的 Tracker 共用。
func staleGauge(reg prometheus.Registerer) *prometheus.GaugeVec {
	if reg == nil {
		reg = metrics.Registry
	}
	gaugesMu.Lock()
	defer gaugesMu.Unlock()
	if g, ok := gauges[reg]; ok {
		return g
	}
	g := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: MetricStale,
		Help: "Whether an identity cache the gateway authenticates against is stale (1) or fresh (0); stale caches make dependent requests fail with 503.",
	}, []string{"kind"})
	if err := reg.Register(g); err != nil {
		// 别的代码已经注册了同名同定义的指标：沿用那一个。
		var are prometheus.AlreadyRegisteredError
		if !errors.As(err, &are) {
			panic(err)
		}
		existing, ok := are.ExistingCollector.(*prometheus.GaugeVec)
		if !ok {
			panic(err)
		}
		g = existing
	}
	gauges[reg] = g
	return g
}
