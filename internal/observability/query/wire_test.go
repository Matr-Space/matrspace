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

package query

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"matrspace.com/matrspace/internal/observability/catalog"
)

// 目录响应：形状与 obs §4.5 的示例一致，即时查询不带区间字段，没有输出标签时是 []。
func TestCatalogResponse(t *testing.T) {
	e := newEnv(t)
	rec := e.do(alice, Prefix+"query")
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d", rec.Code)
	}
	checkSecureHeaders(t, rec)
	body := rec.Body.String()
	want := `{"apiVersion":"observability.matrspace.com/v1alpha1","kind":"QueryCatalog","items":[` +
		`{"id":"cluster.cpu.usage","kind":"range","unit":"cores","labels":[],"defaultRange":"1h","maxRange":"168h","minStep":"30s"},` +
		`{"id":"cluster.cpu.capacity","kind":"instant","unit":"cores","labels":[]},`
	if !strings.HasPrefix(body, want) {
		t.Fatalf("目录响应的开头不对：\n%s", clip(body, 400))
	}
	cat := mustDecode[QueryCatalog](t, rec)
	all := catalog.All()
	if len(cat.Items) != len(all) {
		t.Fatalf("目录有 %d 条，响应里 %d 条", len(all), len(cat.Items))
	}
	for i, it := range cat.Items {
		q := all[i]
		if it.ID != q.ID || it.Kind != string(q.Kind) || it.Unit != string(q.Unit) || len(it.Labels) != len(q.Labels) {
			t.Fatalf("第 %d 条不对：%+v", i, it)
		}
		if (q.Kind == catalog.KindInstant) != (it.DefaultRange == "" && it.MaxRange == "" && it.MinStep == "") {
			t.Fatalf("%s 的区间字段不对：%+v", q.ID, it)
		}
	}
	// 表达式不出现在响应里：客户端只需要 ID。
	if strings.Contains(body, "cluster_id") || strings.Contains(body, "rate(") {
		t.Fatal("目录响应不应带表达式")
	}
}

// resultView 是 QueryResult 的解码形式（点是 [数, 字符串]）。
type resultView struct {
	APIVersion string   `json:"apiVersion"`
	Kind       string   `json:"kind"`
	Query      string   `json:"query"`
	Cluster    string   `json:"cluster"`
	Unit       string   `json:"unit"`
	ResultType string   `json:"resultType"`
	Start      *int64   `json:"start"`
	End        *int64   `json:"end"`
	Step       *int64   `json:"step"`
	Time       *int64   `json:"time"`
	Truncated  bool     `json:"truncated"`
	Warnings   []string `json:"warnings"`
	Series     []struct {
		Labels map[string]string `json:"labels"`
		Points [][2]any          `json:"points"`
	} `json:"series"`
}

// 区间查询的响应：示例里的形状，标签只留目录列出的，cluster_id 不出现，数值重新格式化。
func TestRangeResponse(t *testing.T) {
	e := newEnv(t)
	t0 := testNow.Add(-time.Hour)
	e.backend.result = &Result{Type: ResultMatrix, Series: []Series{
		{
			Metric: map[string]string{"__name__": "node_cpu_usage_seconds_total", "cluster_id": prod1ID, "node": "n1",
				"instance": "10.0.0.1:10250", "job": "kubelet-resource"},
			Points: []Point{
				{TimestampMillis: t0.UnixMilli(), Value: "0.531"},
				{TimestampMillis: t0.Add(30 * time.Second).UnixMilli(), Value: "0.4980"},
				{TimestampMillis: t0.Add(60*time.Second).UnixMilli() + 250, Value: "1e3"},
				{TimestampMillis: t0.Add(90 * time.Second).UnixMilli(), Value: "NaN"},
				{TimestampMillis: t0.Add(120 * time.Second).UnixMilli(), Value: "+Inf"},
				{TimestampMillis: t0.Add(150 * time.Second).UnixMilli(), Value: "-Inf"},
				{TimestampMillis: t0.Add(180 * time.Second).UnixMilli(), Value: "1e400"},
			},
		},
		{Metric: map[string]string{"cluster_id": prod1ID}, Points: []Point{}},
	}}
	rec := e.do(admin, queryPath("node.cpu.usage", "cluster=prod-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d：%s", rec.Code, rec.Body.String())
	}
	checkSecureHeaders(t, rec)
	body := rec.Body.String()
	wantSeries := fmt.Sprintf(`"series":[{"labels":{"node":"n1"},"points":[[%d,"0.531"],[%d,"0.498"],[%d.25,"1000"],[%d,"NaN"],[%d,"+Inf"],[%d,"-Inf"],[%d,"+Inf"]]},{"labels":{},"points":[]}]`,
		t0.Unix(), t0.Unix()+30, t0.Unix()+60, t0.Unix()+90, t0.Unix()+120, t0.Unix()+150, t0.Unix()+180)
	if !strings.Contains(body, wantSeries) {
		t.Fatalf("series 不对：\n得到 %s\n期望含 %s", body, wantSeries)
	}
	head := fmt.Sprintf(`{"apiVersion":"observability.matrspace.com/v1alpha1","kind":"QueryResult","query":"node.cpu.usage","cluster":"prod-1","unit":"cores","resultType":"matrix","start":%d,"end":%d,"step":30,`,
		testNow.Unix()-3600, testNow.Unix())
	if !strings.HasPrefix(body, head) {
		t.Fatalf("响应的开头不对：\n%s", body)
	}
	if !strings.HasSuffix(body, `"truncated":false,"warnings":[]}`+"\n") {
		t.Fatalf("响应的结尾不对：\n%s", body)
	}
	for _, leak := range []string{"cluster_id", prod1ID, "instance", "kubelet-resource", "__name__"} {
		if strings.Contains(body, leak) {
			t.Fatalf("响应带出了 %q：%s", leak, body)
		}
	}
	var v resultView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if v.Time != nil || v.Start == nil || v.Step == nil || *v.Step != 30 {
		t.Fatalf("区间查询的时间字段不对：%+v", v)
	}
}

// 即时查询：resultType 是 vector，给出 time；scalar 当作一条没有标签的序列。
func TestInstantResponse(t *testing.T) {
	e := newEnv(t)
	rec := e.do(admin, queryPath("namespace.cpu.top", "cluster=prod-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d：%s", rec.Code, rec.Body.String())
	}
	var v resultView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.ResultType != ResultVector || v.Time == nil || *v.Time != testNow.Unix() || v.Start != nil || v.Step != nil {
		t.Fatalf("即时查询的字段不对：%+v", v)
	}
	if len(v.Series) != 1 || v.Series[0].Labels["namespace"] != "kube-system" || len(v.Series[0].Labels) != 1 {
		t.Fatalf("即时查询的序列不对：%+v", v.Series)
	}

	e.backend.result = &Result{Type: ResultScalar, Series: []Series{{Points: []Point{{TimestampMillis: testNow.UnixMilli(), Value: "12.5"}}}}}
	rec = e.do(admin, queryPath("collector.freshness", fmt.Sprintf("cluster=prod-1&time=%d", testNow.Unix()-60)))
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d：%s", rec.Code, rec.Body.String())
	}
	if want := fmt.Sprintf(`"resultType":"vector","time":%d,"series":[{"labels":{},"points":[[%d,"12.5"]]}]`, testNow.Unix()-60, testNow.Unix()); !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("scalar 的转换不对：%s", rec.Body.String())
	}
}

// 后端返回的 HTML 或脚本只会作为 JSON 字符串出现在白名单标签的值里（obs §10.2 A11）。
func TestHostileLabelValues(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("界", 120) // 360 字节
	e.backend.result = &Result{Type: ResultVector, Series: []Series{
		{Metric: map[string]string{"namespace": `<script>alert(1)</script>`, "evil": "<img src=x onerror=alert(1)>"},
			Points: []Point{{TimestampMillis: testNow.UnixMilli(), Value: "1"}}},
		{Metric: map[string]string{"namespace": long}, Points: []Point{{TimestampMillis: testNow.UnixMilli(), Value: "2"}}},
		{Metric: map[string]string{"namespace": "bad\xffutf8"}, Points: []Point{{TimestampMillis: testNow.UnixMilli(), Value: "3"}}},
	}}
	rec := e.do(admin, queryPath("namespace.cpu.top", "cluster=prod-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("得到 %d：%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.ContainsAny(body, "<>") || strings.Contains(body, "onerror") || strings.Contains(body, "evil") {
		t.Fatalf("响应里有未转义的 HTML 或非白名单标签：%s", body)
	}
	escaped, _ := json.Marshal("<script>alert(1)</script>") // encoding/json 把 <、> 写成 \u003c、\u003e
	if !strings.Contains(body, string(escaped)) {
		t.Fatalf("白名单标签的值应按 JSON 转义保留：%s", body)
	}
	var v resultView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	got := v.Series[1].Labels["namespace"]
	if len(got) > maxLabelValueBytes || !utf8.ValidString(got) || !strings.HasPrefix(long, got) || len(got) < maxLabelValueBytes-3 {
		t.Fatalf("长标签值应在字符边界上截到至多 %d 字节，得到 %d 字节", maxLabelValueBytes, len(got))
	}
	if !utf8.ValidString(v.Series[2].Labels["namespace"]) {
		t.Fatal("无效的 UTF-8 应被替换")
	}
}

// 截断：序列多于 MaxSeries、点多于按步长能有的个数时截掉，标 truncated 并给固定的警告；后端警告的原文
// 不转交。
func TestTruncationAndWarnings(t *testing.T) {
	q, _ := catalog.Get("node.cpu.usage")
	w := window{start: testNow.Add(-time.Hour), end: testNow, step: 30 * time.Second}
	many := make([]Series, q.MaxSeries+5)
	for i := range many {
		many[i] = Series{Metric: map[string]string{"node": fmt.Sprintf("n%d", i)}, Points: []Point{{TimestampMillis: 1, Value: "1"}}}
	}
	series, typ, truncated, warnings, err := convert(q, w, &Result{Type: ResultMatrix, Series: many})
	if err != nil || typ != ResultMatrix || !truncated || len(series) != q.MaxSeries {
		t.Fatalf("序列截断不对：%d 条，truncated=%v，%v", len(series), truncated, err)
	}
	if len(warnings) != 1 || warnings[0] != WarningTruncated {
		t.Fatalf("警告不对：%v", warnings)
	}

	pts := make([]Point, 200)
	for i := range pts {
		pts[i] = Point{TimestampMillis: int64(i) * 30000, Value: "1"}
	}
	series, _, truncated, _, err = convert(q, w, &Result{Type: ResultMatrix, Series: []Series{{Points: pts}}})
	if err != nil || !truncated || len(series[0].Points) != 122 {
		t.Fatalf("点的截断不对：%d 个点，truncated=%v，%v", len(series[0].Points), truncated, err)
	}

	_, _, truncated, warnings, err = convert(q, w, &Result{Type: ResultMatrix, Warnings: []string{"query took 31s: " + `node_cpu{cluster_id="x"}`}})
	if err != nil || truncated || len(warnings) != 1 || warnings[0] != WarningBackend {
		t.Fatalf("后端警告应换成固定文本：%v %v", warnings, err)
	}
}

func TestConvertRejects(t *testing.T) {
	rq, _ := catalog.Get("cluster.cpu.usage")
	iq, _ := catalog.Get("cluster.cpu.capacity")
	w := window{start: testNow.Add(-time.Hour), end: testNow, step: 30 * time.Second, at: testNow}
	cases := []struct {
		name string
		q    catalog.FixedQuery
		res  *Result
	}{
		{"nil", rq, nil},
		{"区间查询得到 vector", rq, &Result{Type: ResultVector}},
		{"即时查询得到 matrix", iq, &Result{Type: ResultMatrix}},
		{"即时查询的序列没有点", iq, &Result{Type: ResultVector, Series: []Series{{}}}},
		{"即时查询的序列有两个点", iq, &Result{Type: ResultVector, Series: []Series{{Points: []Point{{Value: "1"}, {Value: "2"}}}}}},
		{"数值不是数", rq, &Result{Type: ResultMatrix, Series: []Series{{Points: []Point{{Value: "one"}}}}}},
		{"数值为空", rq, &Result{Type: ResultMatrix, Series: []Series{{Points: []Point{{Value: ""}}}}}},
	}
	for _, tc := range cases {
		if _, _, _, _, err := convert(tc.q, w, tc.res); !errors.Is(err, ErrBadResponse) {
			t.Errorf("%s：应以 ErrBadResponse 拒绝，得到 %v", tc.name, err)
		}
	}
}

func TestQueryPointJSON(t *testing.T) {
	cases := map[QueryPoint]string{
		{TimestampMillis: 1765353600000, Value: "0.5"}:  `[1765353600,"0.5"]`,
		{TimestampMillis: 1765353600123, Value: "NaN"}:  `[1765353600.123,"NaN"]`,
		{TimestampMillis: 0, Value: "+Inf"}:             `[0,"+Inf"]`,
		{TimestampMillis: 1765353600500, Value: "-Inf"}: `[1765353600.5,"-Inf"]`,
	}
	for p, want := range cases {
		b, err := json.Marshal(p)
		if err != nil || string(b) != want {
			t.Errorf("%+v 序列化为 %s（%v），期望 %s", p, b, err, want)
		}
	}
}
