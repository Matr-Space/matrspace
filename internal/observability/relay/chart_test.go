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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// chartDir 是 vmagent 的 chart（X2.4）。
var chartDir = filepath.Join("..", "..", "..", "charts", "observability-cluster")

func readChartFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(chartDir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestChartMatchesRelay 是批次 1 整合的跨项核对：中继（X2.3）认的受众、ServiceAccount、路径与端口，与
// vmagent 的 chart（X2.4）写死的取值逐字相同（计划 §12.2.3 的 X2 身份、端口表与受众）。任何一项对不上，
// vmagent 的每次写入都得 401 或连不上，两边的单元测试各自都发现不了。
func TestChartMatchesRelay(t *testing.T) {
	var values struct {
		Relay struct {
			Audience string `json:"audience"`
		} `json:"relay"`
	}
	if err := yaml.Unmarshal([]byte(readChartFile(t, "values.yaml")), &values); err != nil {
		t.Fatal(err)
	}
	if values.Relay.Audience != DefaultAudience {
		t.Errorf("values.yaml relay.audience = %q, relay default %q", values.Relay.Audience, DefaultAudience)
	}

	if sa := readChartFile(t, filepath.Join("templates", "serviceaccount.yaml")); !strings.Contains(sa, "\n  name: "+CollectorServiceAccountName+"\n") {
		t.Errorf("templates/serviceaccount.yaml does not name the ServiceAccount %q", CollectorServiceAccountName)
	}

	// 默认的写入地址：成员集群是 agent 里的中继，hub 这个集群是网关的 hub 内部中继，端口都是 DefaultBindAddress。
	helpers := readChartFile(t, filepath.Join("templates", "_helpers.tpl"))
	for _, host := range []string{"matr-agent-metrics.matr-system.svc", "matr-metrics-relay.matr-platform.svc"} {
		url := "http://" + host + DefaultBindAddress + WritePath
		if !strings.Contains(helpers, url) {
			t.Errorf("templates/_helpers.tpl has no default relay URL %s", url)
		}
	}

	// hub 这个集群上 vmagent 在成员侧的命名空间：hub 侧的 matr-ext-<名> 加 -cluster 后缀（RFC 0003 §5.12）。
	if HubCollectorNamespace != MemberCollectorNamespace+"-cluster" {
		t.Errorf("hub collector namespace %q is not %q + -cluster", HubCollectorNamespace, MemberCollectorNamespace)
	}
}
