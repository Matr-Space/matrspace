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

package backend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueryForm(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	start := time.Unix(1765353600, 0)
	end := start.Add(time.Hour)
	expr := `sum by (node) (rate(container_cpu_usage_seconds_total{cluster_id="c-1"}[5m]))`

	h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	})
	if _, err := h.c.QueryRange(ctx, expr, start, end, 30*time.Second, "c-1"); err != nil {
		t.Fatal(err)
	}
	h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	})
	if _, err := h.c.Query(ctx, expr, start.Add(1500*time.Millisecond), "c-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.Query(ctx, expr, time.Time{}, "c-1"); err != nil {
		t.Fatal(err)
	}

	reqs := h.fb.requests()
	if len(reqs) != 3 {
		t.Fatalf("got %d requests", len(reqs))
	}
	want := []url.Values{
		{"query": {expr}, "start": {"1765353600"}, "end": {"1765357200"}, "step": {"30"},
			"extra_label": {"cluster_id=c-1"}, "timeout": {"30s"}},
		{"query": {expr}, "time": {"1765353601.500"}, "extra_label": {"cluster_id=c-1"}, "timeout": {"30s"}},
		{"query": {expr}, "extra_label": {"cluster_id=c-1"}, "timeout": {"30s"}},
	}
	for i, r := range reqs {
		if !reflect.DeepEqual(r.Form, want[i]) {
			t.Errorf("request %d form = %v, want %v", i, r.Form, want[i])
		}
		wantHeaders := map[string]string{
			"Content-Type":   "application/x-www-form-urlencoded",
			"Accept":         "application/json",
			"Authorization":  wantBasic("matr-gateway", "s3cr3t-Pa55"),
			"Content-Length": "",
		}
		for k := range r.Header {
			if _, ok := wantHeaders[k]; !ok {
				t.Errorf("request %d: unexpected header %s", i, k)
			}
		}
		for k, v := range wantHeaders {
			if v != "" && r.Header.Get(k) != v {
				t.Errorf("request %d: header %s = %q, want %q", i, k, r.Header.Get(k), v)
			}
		}
	}
}

// TestQueryTimeoutParam：后端的 timeout 参数不超过调用方的截止时间（取整到秒，至少 1 秒）。
func TestQueryTimeoutParam(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	if _, err := h.c.Query(ctx, "up", time.Time{}, "c-1"); err != nil {
		t.Fatal(err)
	}
	if got := h.fb.requests()[0].Form.Get("timeout"); got != "3s" && got != "2s" {
		t.Fatalf("timeout = %q, want the caller's 2.5s deadline rounded up", got)
	}

	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	if _, err := h.c.Query(expired, "up", time.Time{}, "c-1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Query with an expired deadline = %v", err)
	}
	if n := len(h.fb.requests()); n != 1 {
		t.Fatalf("an expired query reached the backend (%d requests)", n)
	}
}

// TestQueryRejectsBadArguments：集群 ID 不合法（含空值）、表达式为空或时间参数不对时不发请求。
func TestQueryRejectsBadArguments(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	t0 := time.Unix(1765353600, 0)
	for _, id := range []string{"", "C-1", "c-1,cluster_id=c-2", "c-1}", `c-1"`, "c 1", "c-1=", "-c", strings.Repeat("a", 64)} {
		if _, err := h.c.Query(ctx, "up", t0, id); err == nil {
			t.Errorf("Query accepted cluster ID %q", id)
		}
		if _, err := h.c.QueryRange(ctx, "up", t0, t0.Add(time.Minute), time.Second, id); err == nil {
			t.Errorf("QueryRange accepted cluster ID %q", id)
		}
	}
	if _, err := h.c.Query(ctx, "", t0, "c-1"); err == nil {
		t.Error("Query accepted an empty expression")
	}
	if _, err := h.c.Query(ctx, strings.Repeat("x", maxExprBytes+1), t0, "c-1"); err == nil {
		t.Error("Query accepted an oversized expression")
	}
	if _, err := h.c.QueryRange(ctx, "up", t0, t0.Add(time.Minute), 0, "c-1"); err == nil {
		t.Error("QueryRange accepted a zero step")
	}
	if _, err := h.c.QueryRange(ctx, "up", t0, t0.Add(-time.Minute), time.Second, "c-1"); err == nil {
		t.Error("QueryRange accepted end before start")
	}
	if n := len(h.fb.requests()); n != 0 {
		t.Fatalf("backend got %d requests for invalid arguments", n)
	}
	if n := h.secrets.count(); n != 0 {
		t.Fatalf("read the secret %d times for invalid arguments", n)
	}
}

func TestQueryResponseTooLarge(t *testing.T) {
	h := newHarness(t)
	h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) {
		// 合法 JSON 的开头，后面拖一个超过 8 MiB 的标签值。
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"x":"`)
		chunk := strings.Repeat("a", 64<<10)
		for range (MaxResponseBytes / len(chunk)) + 1 {
			_, _ = io.WriteString(w, chunk)
		}
		_, _ = io.WriteString(w, `"},"value":[1,"1"]}]}}`)
	})
	_, err := h.c.Query(context.Background(), "up", time.Time{}, "c-1")
	if !errors.Is(err, ErrResponseTooLarge) || !errors.Is(err, ErrBadResponse) {
		t.Fatalf("Query error = %v, want ErrResponseTooLarge", err)
	}
}

func TestQueryStatusErrors(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantType  string
		wantInMsg string
	}{
		{"prometheus error", 422, `{"status":"error","errorType":"execution","error":"cannot execute query: too many series"}`, "execution", "too many series"},
		{"bad data", 400, `{"status":"error","errorType":"bad_data","error":"unknown function"}`, "bad_data", "unknown function"},
		{"plain text", 503, "service unavailable: too many concurrent requests\n", "", "too many concurrent requests"},
		{"html", 502, "<html><script>alert(1)</script></html>", "", "<html>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.fb.setHandler(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			_, err := h.c.Query(context.Background(), "up", time.Time{}, "c-1")
			var se *StatusError
			if !errors.As(err, &se) {
				t.Fatalf("error = %v, want a StatusError", err)
			}
			if se.Code != tc.status || se.ErrorType != tc.wantType || !strings.Contains(se.Message, tc.wantInMsg) {
				t.Fatalf("StatusError = %+v", se)
			}
		})
	}
}

func TestDecodeResult(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    *Result
		wantErr bool
	}{
		{
			name: "matrix",
			body: `{"status":"success","isPartial":false,"stats":{"seriesFetched":"2"},"data":{"resultType":"matrix","result":[
				{"metric":{"node":"n1","cluster_id":"c-1"},"values":[[1765353600,"0.531"],[1765353630.5,"0.498"]]},
				{"metric":{"node":"n2"},"values":[[1765353600,"NaN"],[1765353630,"+Inf"],[1765353660,"-Inf"]]}]}}`,
			want: &Result{Type: ResultMatrix, Series: []Series{
				{Metric: map[string]string{"node": "n1", "cluster_id": "c-1"}, Points: []Point{{1765353600000, "0.531"}, {1765353630500, "0.498"}}},
				{Metric: map[string]string{"node": "n2"}, Points: []Point{{1765353600000, "NaN"}, {1765353630000, "+Inf"}, {1765353660000, "-Inf"}}},
			}},
		},
		{
			name: "vector with warnings",
			body: `{"status":"success","warnings":["result truncated"],"data":{"resultType":"vector","result":[{"metric":{},"value":[1765353600.123,"2"]}]}}`,
			want: &Result{Type: ResultVector, Warnings: []string{"result truncated"}, Series: []Series{
				{Metric: map[string]string{}, Points: []Point{{1765353600123, "2"}}},
			}},
		},
		{
			name: "vector without metric",
			body: `{"status":"success","data":{"resultType":"vector","result":[{"value":[1,"1e400"]}]}}`,
			want: &Result{Type: ResultVector, Series: []Series{{Metric: map[string]string{}, Points: []Point{{1000, "1e400"}}}}},
		},
		{
			name: "scalar",
			body: `{"status":"success","data":{"resultType":"scalar","result":[1765353600,"3"]}}`,
			want: &Result{Type: ResultScalar, Series: []Series{{Metric: map[string]string{}, Points: []Point{{1765353600000, "3"}}}}},
		},
		{
			name: "empty matrix",
			body: `{"status":"success","data":{"resultType":"matrix","result":[]}}`,
			want: &Result{Type: ResultMatrix, Series: []Series{}},
		},
		{name: "string result", body: `{"status":"success","data":{"resultType":"string","result":[1,"x"]}}`, wantErr: true},
		{name: "unknown result type", body: `{"status":"success","data":{"resultType":"streams","result":[]}}`, wantErr: true},
		{name: "status error", body: `{"status":"error","errorType":"timeout","error":"query timed out"}`, wantErr: true},
		{name: "no status", body: `{"data":{"resultType":"vector","result":[]}}`, wantErr: true},
		{name: "no data", body: `{"status":"success"}`, wantErr: true},
		{name: "null result", body: `{"status":"success","data":{"resultType":"vector","result":null}}`, wantErr: true},
		{name: "not json", body: `<html>oops</html>`, wantErr: true},
		{name: "vector series with values", body: `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"values":[[1,"1"]]}]}}`, wantErr: true},
		{name: "matrix series with value", body: `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"value":[1,"1"]}]}}`, wantErr: true},
		{name: "point with three elements", body: `{"status":"success","data":{"resultType":"vector","result":[{"value":[1,"1","x"]}]}}`, wantErr: true},
		{name: "point value not a string", body: `{"status":"success","data":{"resultType":"vector","result":[{"value":[1,1]}]}}`, wantErr: true},
		{name: "point value not a number", body: `{"status":"success","data":{"resultType":"vector","result":[{"value":[1,"<script>"]}]}}`, wantErr: true},
		{name: "point timestamp not a number", body: `{"status":"success","data":{"resultType":"vector","result":[{"value":["now","1"]}]}}`, wantErr: true},
		{name: "point timestamp too large", body: `{"status":"success","data":{"resultType":"vector","result":[{"value":[1e300,"1"]}]}}`, wantErr: true},
		{name: "label value not a string", body: `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"a":1},"value":[1,"1"]}]}}`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeResult([]byte(tc.body))
			if tc.wantErr {
				if err == nil || !errors.Is(err, ErrBadResponse) {
					t.Fatalf("decodeResult = %+v, %v; want ErrBadResponse", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeResult: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decodeResult =\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}

func TestPointTime(t *testing.T) {
	p := Point{TimestampMillis: 1765353600123}
	if got := p.Time(); !got.Equal(time.UnixMilli(1765353600123)) {
		t.Fatalf("Time() = %v", got)
	}
	if !slices.Equal([]string{formatTime(time.Unix(5, 0)), formatTime(time.UnixMilli(5250))}, []string{"5", "5.250"}) {
		t.Fatal("formatTime")
	}
}
