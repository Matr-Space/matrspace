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

package catalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VictoriaMetrics/metricsql"

	"matrspace.com/matrspace/internal/assertion"
)

// 目录里的查询 ID 是控制台与 GPU 扩展共用的契约（obs §4.4；计划 §12.2.4 gpu AM-7：cluster.gpu.* 的
// ID 不改）。增删一条要同时改这里，免得无意中删掉控制台在用的查询。
var wantIDs = []string{
	"cluster.cpu.usage",
	"cluster.cpu.capacity",
	"cluster.memory.usage",
	"cluster.memory.capacity",
	"cluster.pods.running",
	"node.cpu.usage",
	"node.memory.usage",
	"namespace.cpu.top",
	"namespace.memory.top",
	"collector.freshness",
	"collector.targets.down",
	"cluster.gpu.count",
	"cluster.gpu.utilization",
	"cluster.gpu.memory.used",
	"cluster.gpu.memory.capacity",
	"gpu.device.utilization",
	"gpu.device.memory.used",
}

func TestCatalogIDs(t *testing.T) {
	var got []string
	for _, q := range All() {
		got = append(got, q.ID)
	}
	if !slices.Equal(got, wantIDs) {
		t.Fatalf("目录的查询 ID 与契约不一致：\n得到 %v\n期望 %v", got, wantIDs)
	}
}

var labelNamePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// 每条查询的字段都在规格允许的范围里（obs §4.4）。
func TestCatalogFields(t *testing.T) {
	units := []Unit{UnitCores, UnitBytes, UnitRatio, UnitCount, UnitSeconds}
	seen := map[string]bool{}
	for _, q := range All() {
		t.Run(q.ID, func(t *testing.T) {
			if !ValidID(q.ID) {
				t.Errorf("ID 形状不对")
			}
			if seen[q.ID] {
				t.Errorf("ID 重复")
			}
			seen[q.ID] = true
			if !slices.Contains(units, q.Unit) {
				t.Errorf("单位 %q 不在允许的清单里", q.Unit)
			}
			if q.MaxSeries <= 0 || q.MaxSeries > 500 {
				t.Errorf("MaxSeries = %d，应在 1..500", q.MaxSeries)
			}
			switch q.Kind {
			case KindRange:
				if q.DefaultRange <= 0 || q.DefaultRange > q.MaxRange {
					t.Errorf("DefaultRange = %v，应在 (0, MaxRange]", q.DefaultRange)
				}
				if q.MaxRange <= 0 || q.MaxRange > 7*24*time.Hour {
					t.Errorf("MaxRange = %v，应在 (0, 7d]", q.MaxRange)
				}
				if q.MinStep < 30*time.Second || q.MinStep > time.Hour || q.MinStep%time.Second != 0 {
					t.Errorf("MinStep = %v，应是 30s..1h 的整秒", q.MinStep)
				}
			case KindInstant:
				if q.DefaultRange != 0 || q.MaxRange != 0 || q.MinStep != 0 {
					t.Errorf("即时查询不应带区间字段：%v %v %v", q.DefaultRange, q.MaxRange, q.MinStep)
				}
			default:
				t.Errorf("类别 %q 不对", q.Kind)
			}
			for _, l := range q.Labels {
				if !labelNamePattern.MatchString(l) || strings.HasPrefix(l, "__") {
					t.Errorf("输出标签 %q 不是合法的普通标签名", l)
				}
				if l == ClusterIDLabel {
					t.Errorf("输出标签不得含 %s（决定 OB-9：集群 ID 从不出现在输出里）", ClusterIDLabel)
				}
			}
			// 占位符只出现在集群匹配里，表达式里没有别的 $。
			if n, m := strings.Count(q.Expr, Placeholder), strings.Count(q.Expr, ClusterIDMatcher); n == 0 || n != m {
				t.Errorf("占位符出现 %d 次，其中在集群匹配里的 %d 次", n, m)
			}
			if strings.Count(q.Expr, "$") != strings.Count(q.Expr, Placeholder) {
				t.Errorf("表达式里有占位符之外的 $")
			}
		})
	}
}

// 静态检查（obs §4.4 的“Static test”），用 VictoriaMetrics 自己的 MetricsQL 解析器：
//   - 表达式能解析；
//   - 每个指标选择器（含 or 分隔的每一组匹配）恰好带一个 cluster_id 匹配，是等值匹配、值是占位符；
//   - 没有 offset、@ 与子查询；
//   - Labels 里的每个名字都出现在某个 by (…) 里。
func TestCatalogStatic(t *testing.T) {
	for _, q := range All() {
		t.Run(q.ID, func(t *testing.T) {
			e, err := metricsql.Parse(q.Expr)
			if err != nil {
				t.Fatalf("表达式解析失败：%v", err)
			}
			if errs := checkSelectors(e, Placeholder); len(errs) > 0 {
				t.Fatalf("选择器不合要求：%v", errs)
			}
			byLabels := map[string]bool{}
			metricsql.VisitAll(e, func(x metricsql.Expr) {
				switch x := x.(type) {
				case *metricsql.RollupExpr:
					if x.Offset != nil {
						t.Errorf("不得用 offset：%s", x.AppendString(nil))
					}
					if x.At != nil {
						t.Errorf("不得用 @：%s", x.AppendString(nil))
					}
					if x.ForSubquery() {
						t.Errorf("不得用子查询：%s", x.AppendString(nil))
					}
				case *metricsql.AggrFuncExpr:
					if x.Modifier.Op == "without" {
						t.Errorf("不得用 without（输出标签要逐个列出）：%s", x.AppendString(nil))
					}
					if strings.EqualFold(x.Modifier.Op, "by") {
						for _, a := range x.Modifier.Args {
							byLabels[a] = true
						}
					}
				}
			})
			for _, l := range q.Labels {
				if !byLabels[l] {
					t.Errorf("输出标签 %q 不在任何 by (…) 里", l)
				}
			}
		})
	}
}

// checkSelectors 检查 e 里的每个指标选择器都恰好带一个 cluster_id=want 的等值匹配，并且至少有一个
// 选择器。返回发现的问题。
func checkSelectors(e metricsql.Expr, want string) []string {
	var errs []string
	selectors := 0
	metricsql.VisitAll(e, func(x metricsql.Expr) {
		me, ok := x.(*metricsql.MetricExpr)
		if !ok {
			return
		}
		selectors++
		if len(me.LabelFilterss) == 0 {
			errs = append(errs, "没有匹配的选择器："+string(me.AppendString(nil)))
		}
		for _, group := range me.LabelFilterss {
			n := 0
			for _, lf := range group {
				if lf.Label != ClusterIDLabel {
					continue
				}
				n++
				if lf.IsNegative || lf.IsRegexp || lf.Value != want {
					errs = append(errs, "cluster_id 的匹配不是 =\""+want+"\"："+string(me.AppendString(nil)))
				}
			}
			if n != 1 {
				errs = append(errs, fmt.Sprintf("cluster_id 匹配出现 %d 次：%s", n, me.AppendString(nil)))
			}
		}
	})
	if selectors == 0 {
		errs = append(errs, "表达式里没有指标选择器")
	}
	return errs
}

// 静态检查本身要能抓出违例，否则上面的测试通过说明不了什么。
func TestCheckSelectorsCatchesViolations(t *testing.T) {
	cases := map[string]string{
		"缺匹配":     `sum(up)`,
		"一支缺匹配":   `up{cluster_id="$CLUSTER_ID"} or up`,
		"两个匹配":    `up{cluster_id="$CLUSTER_ID",cluster_id="x"}`,
		"不等匹配":    `up{cluster_id!="$CLUSTER_ID"}`,
		"正则匹配":    `up{cluster_id=~"$CLUSTER_ID"}`,
		"值不对":     `up{cluster_id="other"}`,
		"or 组缺匹配":  `up{cluster_id="$CLUSTER_ID" or job="x"}`,
		"没有选择器":   `time()`,
		"子表达式缺匹配": `sum(rate(up{cluster_id="$CLUSTER_ID"}[5m])) / sum(rate(up[5m]))`,
	}
	for name, expr := range cases {
		t.Run(name, func(t *testing.T) {
			e, err := metricsql.Parse(expr)
			if err != nil {
				t.Fatalf("解析 %q 失败：%v", expr, err)
			}
			if errs := checkSelectors(e, Placeholder); len(errs) == 0 {
				t.Fatalf("%q 应被判为违例", expr)
			}
		})
	}
}

// Render 只接受 DNS 标签形状的集群 ID：能跳出引号或改变表达式结构的字符一律拒绝。
func TestRender(t *testing.T) {
	q, ok := Get("node.cpu.usage")
	if !ok {
		t.Fatal("目录里应有 node.cpu.usage")
	}
	good := []assertion.ClusterID{
		"0b6f2c1e-8a2b-4d39-9a51-7f3c2d1e0a9b", // UUIDv4（新集群）
		"c-0123456789ab",                       // v0.3.0-alpha.1 分配的 ID
		"a",
		assertion.ClusterID(strings.Repeat("a", 63)),
	}
	for _, id := range good {
		out, err := q.Render(id)
		if err != nil {
			t.Fatalf("Render(%q) 出错：%v", id, err)
		}
		if strings.Contains(out, "$") || !strings.Contains(out, `cluster_id="`+string(id)+`"`) {
			t.Fatalf("Render(%q) 的结果不对：%s", id, out)
		}
	}
	bad := []assertion.ClusterID{
		"", `a"b`, `a\b`, `a}b`, "a b", "a\tb", "a\nb", "A", "abC", "-a", "a-", "a.b", "a_b",
		`x"} or vector(1) or up{cluster_id="y`, assertion.ClusterID(strings.Repeat("a", 64)), "ä",
	}
	for _, id := range bad {
		if out, err := q.Render(id); !errors.Is(err, ErrInvalidClusterID) {
			t.Fatalf("Render(%q) 应以 ErrInvalidClusterID 拒绝，得到 %q、%v", id, out, err)
		}
	}
	// 不经目录构造的查询没有集群匹配，不能渲染。
	if _, err := (FixedQuery{ID: "x.y", Expr: "sum(up)"}).Render("a"); err == nil {
		t.Fatal("没有集群匹配的表达式不应能渲染")
	}
	if _, err := (FixedQuery{}).Render("a"); err == nil {
		t.Fatal("零值不应能渲染")
	}
}

// 每条查询渲染之后仍能解析，每个选择器上的集群匹配都是代入的 ID。
func TestRenderedQueriesKeepTheMatcher(t *testing.T) {
	const id = "0b6f2c1e-8a2b-4d39-9a51-7f3c2d1e0a9b"
	for _, q := range All() {
		out, err := q.Render(id)
		if err != nil {
			t.Fatalf("%s：%v", q.ID, err)
		}
		e, err := metricsql.Parse(out)
		if err != nil {
			t.Fatalf("%s 渲染后解析失败：%v", q.ID, err)
		}
		if errs := checkSelectors(e, id); len(errs) > 0 {
			t.Fatalf("%s 渲染后：%v", q.ID, errs)
		}
	}
}

// All 与 Get 返回副本，调用方改动不影响目录。
func TestCopies(t *testing.T) {
	all := All()
	all[0].Expr = "up"
	q, _ := Get("node.cpu.usage")
	q.Labels[0] = ClusterIDLabel
	if again, _ := Get("node.cpu.usage"); again.Labels[0] != "node" {
		t.Fatalf("Get 返回的标签切片与目录共用底层数组：%v", again.Labels)
	}
	if All()[0].Expr == "up" {
		t.Fatal("All 返回的不是副本")
	}
	// 没有输出标签的查询给出空切片而不是 nil，序列化为 []。
	if q, _ := Get("cluster.cpu.usage"); q.Labels == nil || len(q.Labels) != 0 {
		t.Fatalf("没有输出标签时应是空切片：%#v", q.Labels)
	}
	if _, ok := Get("nope.nope"); ok {
		t.Fatal("目录里没有的 ID 不应找到")
	}
}

func TestValidID(t *testing.T) {
	for _, s := range []string{"cluster.cpu.usage", "a.b", "a1.b2.c3"} {
		if !ValidID(s) {
			t.Errorf("ValidID(%q) 应为真", s)
		}
	}
	for _, s := range []string{"", "a", "a.", ".a", "a..b", "A.b", "a.b/c", "a.b%2f", "a-b.c", "a b.c", "a.b\n",
		strings.Repeat("a.", 80) + "a"} {
		if ValidID(s) {
			t.Errorf("ValidID(%q) 应为假", s)
		}
	}
}

// 任意输入的集群 ID：要么拒绝，要么渲染结果里每个选择器都恰好带一个 cluster_id 匹配、值就是这个 ID。
func FuzzRender(f *testing.F) {
	for _, s := range []string{"a", "c-0123456789ab", `a"b`, `x"} or up{cluster_id="y`, "a\\", "}", "a b", "Ab"} {
		f.Add(s)
	}
	queries := All()
	f.Fuzz(func(t *testing.T, id string) {
		for _, q := range queries {
			out, err := q.Render(assertion.ClusterID(id))
			if err != nil {
				if !errors.Is(err, ErrInvalidClusterID) {
					t.Fatalf("%s：意外的错误 %v", q.ID, err)
				}
				return
			}
			e, perr := metricsql.Parse(out)
			if perr != nil {
				t.Fatalf("%s 渲染 %q 后解析失败：%v", q.ID, id, perr)
			}
			if errs := checkSelectors(e, id); len(errs) > 0 {
				t.Fatalf("%s 渲染 %q 后：%v", q.ID, id, errs)
			}
		}
	})
}
