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
	"regexp"
	"strconv"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"
)

var (
	// backendChartDir 是后端的 chart（charts/observability）。
	backendChartDir = filepath.Join("..", "..", "..", "charts", "observability")
	// kernelChartDir 是内核的 chart（charts/matrspace），网关的副本数在这里。
	kernelChartDir = filepath.Join("..", "..", "..", "charts", "matrspace")
)

func readChartFile(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func readBackendChartFile(t *testing.T, rel string) string {
	t.Helper()
	return readChartFile(t, backendChartDir, rel)
}

// indexCopies 是一个标签对在 VictoriaMetrics 索引里大约写几遍：序列 ID 到名字、全局的标签索引、按天的
// 标签索引（检查点 1 复审的估计，未在后端实测；压测时随 OB-11 的容量一起确认）。
const indexCopies = 3

// retentionDays 把 VictoriaMetrics 的 -retentionPeriod（数字加 h、d、w、y，只写数字表示月）换算成天数，
// 不足一天按一天算，一个月按 31 天算。
func retentionDays(t *testing.T, s string) int64 {
	t.Helper()
	m := regexp.MustCompile(`^([0-9]+)([hdwy]?)$`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("retentionPeriod %q is not in a form this test understands", s)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	switch m[2] {
	case "h":
		return (n + 23) / 24
	case "d":
		return n
	case "w":
		return 7 * n
	case "y":
		return 365 * n
	}
	return 31 * n
}

// TestBackendChartMatchesLimits：写入代理的上限与后端 chart 的默认取值相互配合（S15）。
//   - 一个集群每小时、每天的序列预算各至多是后端每小时、每天上限的四分之一：窗口与后端的轮换不对齐，
//     最坏时一个集群在后端的一个周期里写进两个窗口的量，也只占一半，挤不掉别的集群
//     （Limits.MaxClusterSeriesPerHour、MaxClusterSeriesPerDay 的说明）。预算在每个网关副本里各记各的，
//     所以按内核 chart 默认的 apiserver.replicas 乘上去核对：默认副本数改大时，这里提醒要按副本数
//     调小网关的标志（X2.5 接线时）。
//   - 网关合计记着的序列上限不小于后端两个上限之和：平常先起作用的是后端的上限，网关这一层只是内存的
//     兜底，不会比后端先把所有集群的新序列挡掉。
//   - 每天的上限不小于每小时的。
//   - 磁盘：后端每天至多收 maxDailySeries 条不同的序列，每条的标签部分至多 MaxSeriesLabelBytes（网关
//     不记状态地筛，与副本数、集群数无关），每个标签对在索引里写约 indexCopies 遍、留到保留期满。最坏
//     时索引在保留期里的总量不超过卷（storage.size，决定 OB-11 的 20 GiB）的三分之二，余下的留给样本。
//     没有这一条，大标签的序列在条数预算之内也能写满卷，后端对所有集群只读（检查点 1 复审）。
//   - 后端写死的 -maxLabelsPerTimeseries 等于写入代理的 MaxLabelsPerSeries（批次 1 的待办：两边不一致时
//     后端可能按自己的规则处理代理放行的序列）。
func TestBackendChartMatchesLimits(t *testing.T) {
	var values struct {
		RetentionPeriod string `json:"retentionPeriod"`
		Storage         struct {
			Size string `json:"size"`
		} `json:"storage"`
		Cardinality struct {
			MaxHourlySeries int `json:"maxHourlySeries"`
			MaxDailySeries  int `json:"maxDailySeries"`
		} `json:"cardinality"`
	}
	if err := yaml.Unmarshal([]byte(readBackendChartFile(t, "values.yaml")), &values); err != nil {
		t.Fatal(err)
	}
	var kernel struct {
		APIServer struct {
			Replicas int `json:"replicas"`
		} `json:"apiserver"`
	}
	if err := yaml.Unmarshal([]byte(readChartFile(t, kernelChartDir, "values.yaml")), &kernel); err != nil {
		t.Fatal(err)
	}
	hourly, daily := values.Cardinality.MaxHourlySeries, values.Cardinality.MaxDailySeries
	l := DefaultLimits()
	if hourly <= 0 || daily < hourly {
		t.Fatalf("values.yaml cardinality: maxHourlySeries %d, maxDailySeries %d", hourly, daily)
	}
	replicas := kernel.APIServer.Replicas
	if replicas <= 0 {
		t.Fatalf("kernel chart apiserver.replicas = %d", replicas)
	}
	if replicas*l.MaxClusterSeriesPerHour*4 > hourly {
		t.Errorf("per-cluster hourly series budget %d on %d gateway replicas is more than a quarter of the backend's hourly limit %d",
			l.MaxClusterSeriesPerHour, replicas, hourly)
	}
	if replicas*l.MaxClusterSeriesPerDay*4 > daily {
		t.Errorf("per-cluster daily series budget %d on %d gateway replicas is more than a quarter of the backend's daily limit %d",
			l.MaxClusterSeriesPerDay, replicas, daily)
	}
	if l.MaxTrackedSeries < hourly+daily {
		t.Errorf("gateway tracked series limit %d is below the backend's hourly plus daily limits %d", l.MaxTrackedSeries, hourly+daily)
	}

	size, err := resource.ParseQuantity(values.Storage.Size)
	if err != nil {
		t.Fatalf("storage.size: %v", err)
	}
	days := retentionDays(t, values.RetentionPeriod)
	index := int64(daily) * MaxSeriesLabelBytes * indexCopies * days
	t.Logf("worst-case index over %d days: %.1f GiB of a %s volume", days, float64(index)/(1<<30), values.Storage.Size)
	if index*3 > size.Value()*2 {
		t.Errorf("maxDailySeries %d x %d label bytes x %d index copies x %d days = %d bytes, over two thirds of storage.size %s",
			daily, MaxSeriesLabelBytes, indexCopies, days, index, values.Storage.Size)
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
