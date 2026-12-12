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

package cluster

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/envtestutil"
)

// 内核 chart 里多集群的两个模板（admission-multicluster.yaml、multicluster-rbac.yaml）在 envtest 里以渲染结果
// testdata/multicluster.yaml 为输入。改了模板之后重新渲染（要本机有 helm，或设 HELM 指向它）：
//
//	go test ./internal/controllers/cluster -run TestChartTestdata -update
//
// 渲染参数：release 名 matrspace，命名空间 matr-platform，ci/minimal-values.yaml；去掉随版本号变化的两个标签行，
// 免得每次改 chart 版本都要重新渲染。
//
// CI 的 Go job 里没有 helm，所以另有一项不需要 helm 的核对（TestChartTemplateLinesRendered）：模板里每一行不含
// 模板动作的文本（CEL 表达式、规则、YAML 注释）都必须原样出现在 testdata 里。改了 CEL 却忘了重新渲染，它就失败。

var update = flag.Bool("update", false, "rewrite testdata/multicluster.yaml from the chart (needs helm)")

const chartTestdata = "testdata/multicluster.yaml"

var chartTemplates = []string{"templates/admission-multicluster.yaml", "templates/multicluster-rbac.yaml"}

// versionLabel 匹配随 chart 与应用版本变化的标签行。
var versionLabel = regexp.MustCompile(`(?m)^\s*(helm\.sh/chart|app\.kubernetes\.io/version): .*\n`)

func renderChart(t *testing.T) []byte {
	t.Helper()
	helm := os.Getenv("HELM")
	root := envtestutil.RootDir(t)
	if helm == "" {
		if p := filepath.Join(root, "bin", "helm"); fileExists(p) {
			helm = p
		} else if p, err := exec.LookPath("helm"); err == nil {
			helm = p
		}
	}
	if helm == "" {
		if *update {
			t.Fatal("-update needs helm: install it or set HELM")
		}
		t.Skip("helm not found (set HELM or put it on PATH); TestChartTemplateLinesRendered still checks the template text")
	}
	chart := filepath.Join(root, "charts", "matrspace")
	args := []string{"template", "matrspace", chart, "--namespace", "matr-platform",
		"-f", filepath.Join(chart, "ci", "minimal-values.yaml")}
	for _, tpl := range chartTemplates {
		args = append(args, "--show-only", tpl)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(helm, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	return versionLabel.ReplaceAll(stdout.Bytes(), nil)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// TestChartTestdataUpToDate 重新渲染两个模板，与 testdata 比对；带 -update 时改写 testdata。
func TestChartTestdataUpToDate(t *testing.T) {
	got := renderChart(t)
	if *update {
		if err := os.WriteFile(chartTestdata, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(chartTestdata)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; re-render it with: go test ./internal/controllers/cluster -run TestChartTestdata -update", chartTestdata)
	}
}

// templateAction 匹配一个模板动作 {{ … }}（含注释 {{/* … */}}），可跨行。
var templateAction = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

// TestChartTemplateLinesRendered 不需要 helm：模板里不含模板动作的每一行，都要出现在 testdata 里。
func TestChartTemplateLinesRendered(t *testing.T) {
	rendered, err := os.ReadFile(chartTestdata)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(rendered), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	root := envtestutil.RootDir(t)
	for _, tpl := range chartTemplates {
		src, err := os.ReadFile(filepath.Join(root, "charts", "matrspace", tpl))
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for i, l := range strings.Split(templateAction.ReplaceAllStringFunc(string(src), markLines), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.Contains(l, actionMark) {
				continue
			}
			checked++
			if !have[l] {
				t.Errorf("%s:%d is not in %s (re-render it): %s", tpl, i+1, chartTestdata, l)
			}
		}
		if checked < 50 {
			t.Fatalf("%s: only %d literal lines checked; the comparison is broken", tpl, checked)
		}
	}
}

// actionMark 标出模板动作经过的行：这些行渲染后的文本取决于取值，不逐字核对。
const actionMark = "\x00"

// markLines 把一个模板动作换成它跨过的每一行上的标记，行号不变。
func markLines(s string) string {
	return strings.Repeat(actionMark+"\n", strings.Count(s, "\n")) + actionMark
}
