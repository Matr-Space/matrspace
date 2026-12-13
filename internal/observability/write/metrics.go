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
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// 写入代理自身的指标，注册到 controller-runtime 的 metrics.Registry（internal/health 输出的就是它）。
// 标签低基数：不带集群与用户（与长连接的指标同一约定）；按集群看写入量用审计日志。
var (
	requestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "matr_observability_write_requests_total",
		Help: "Remote-write requests handled by the gateway write proxy, by response code.",
	}, []string{"code"})
	bytesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "matr_observability_write_bytes_total",
		Help: "Compressed remote-write bytes received within the body size limit.",
	})
	seriesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "matr_observability_write_series_total",
		Help: "Series kept after rewriting (each stamped with cluster_id).",
	})
	relabeledTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "matr_observability_write_relabeled_total",
		Help: "Series that carried reserved labels (cluster or tenant identity) which the proxy removed.",
	})
	droppedTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "matr_observability_write_dropped_total",
		Help: "Series dropped by the write proxy, by reason.",
	}, []string{"reason"})
	// trackedSeries 是各集群序列预算的小时窗口与天窗口里合计记着的序列数（一条序列在两个窗口里各算
	// 一次；S15，规格之外加的一项）：接近 Limits.MaxTrackedSeries 时所有集群的新序列都会被丢掉，告警
	// 规则可以提前看到。每个网关副本各报各的。
	trackedSeries = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "matr_observability_write_tracked_series",
		Help: "Series tracked in the per-cluster hourly and daily series budgets of this gateway, summed over windows and clusters.",
	})
)

func init() {
	metrics.Registry.MustRegister(requestsTotal, bytesTotal, seriesTotal, relabeledTotal, droppedTotal, trackedSeries)
	// 每个原因先建一条 0 值的序列，告警规则不必处理“序列不存在”。
	for r := range NumDropReasons {
		droppedTotal.WithLabelValues(r.String())
	}
}

func observe(res Result) {
	requestsTotal.WithLabelValues(strconv.Itoa(res.Code)).Inc()
	bytesTotal.Add(float64(res.Bytes))
	seriesTotal.Add(float64(res.Series))
	relabeledTotal.Add(float64(res.Relabeled))
	for r, n := range res.Dropped {
		if n > 0 {
			droppedTotal.WithLabelValues(DropReason(r).String()).Add(float64(n))
		}
	}
}
