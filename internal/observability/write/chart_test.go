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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// backendChartDir 是后端的 chart（charts/observability）。
var backendChartDir = filepath.Join("..", "..", "..", "charts", "observability")

func readBackendChartFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(backendChartDir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestBackendChartMatchesLimits：写入代理的上限与后端 chart 的默认取值相互配合（S15）。
//   - 一个集群每小时的序列预算至多是后端每小时上限的四分之一：一个集群用完自己的预算，挤不掉别的集群
//     （Limits.MaxClusterSeriesPerHour 的说明）。
//   - 网关合计记着的序列上限不小于后端每小时的上限：平常先起作用的是后端的上限，网关这一层只是内存的
//     兜底，不会比后端先把所有集群的新序列挡掉。
//   - 每天的上限不小于每小时的。
//   - 后端写死的 -maxLabelsPerTimeseries 等于写入代理的 MaxLabelsPerSeries（批次 1 的待办：两边不一致时
//     后端可能按自己的规则处理代理放行的序列）。
func TestBackendChartMatchesLimits(t *testing.T) {
	var values struct {
		Cardinality struct {
			MaxHourlySeries int `json:"maxHourlySeries"`
			MaxDailySeries  int `json:"maxDailySeries"`
		} `json:"cardinality"`
	}
	if err := yaml.Unmarshal([]byte(readBackendChartFile(t, "values.yaml")), &values); err != nil {
		t.Fatal(err)
	}
	hourly, daily := values.Cardinality.MaxHourlySeries, values.Cardinality.MaxDailySeries
	l := DefaultLimits()
	if hourly <= 0 || daily < hourly {
		t.Fatalf("values.yaml cardinality: maxHourlySeries %d, maxDailySeries %d", hourly, daily)
	}
	if l.MaxClusterSeriesPerHour*4 > hourly {
		t.Errorf("per-cluster series budget %d is more than a quarter of the backend's hourly limit %d", l.MaxClusterSeriesPerHour, hourly)
	}
	if l.MaxTrackedSeries < hourly {
		t.Errorf("gateway tracked series limit %d is below the backend's hourly limit %d", l.MaxTrackedSeries, hourly)
	}

	sts := readBackendChartFile(t, filepath.Join("templates", "statefulset.yaml"))
	for _, want := range []string{
		fmt.Sprintf(`- "-maxLabelsPerTimeseries=%d"`, MaxLabelsPerSeries),
		`printf "-storage.maxHourlySeries=%d" (int64 $card.maxHourlySeries)`,
		`printf "-storage.maxDailySeries=%d" (int64 $card.maxDailySeries)`,
	} {
		if !strings.Contains(sts, want) {
			t.Errorf("templates/statefulset.yaml lacks %s", want)
		}
	}
}
