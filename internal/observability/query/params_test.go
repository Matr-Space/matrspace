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
	"errors"
	"strconv"
	"testing"
	"time"
	"unicode/utf8"

	"matrspace.com/matrspace/internal/observability/catalog"
)

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

// 区间查询的时间参数与步长（obs §4.5 第 8 步）。
func TestRangeWindow(t *testing.T) {
	q, _ := catalog.Get("cluster.cpu.usage")
	now := testNow
	ret := DefaultRetention
	oldest := now.Add(-ret)
	cases := []struct {
		name               string
		p                  map[string]string
		wantStart, wantEnd time.Time
		wantStep           time.Duration
		wantErr            bool
	}{
		{name: "缺省：最近一小时", p: map[string]string{}, wantStart: now.Add(-time.Hour), wantEnd: now, wantStep: 30 * time.Second},
		{name: "七天", p: map[string]string{"start": unix(now.Add(-168 * time.Hour))}, wantStart: now.Add(-168 * time.Hour), wantEnd: now, wantStep: 2520 * time.Second},
		{name: "一天", p: map[string]string{"start": unix(now.Add(-24 * time.Hour))}, wantStart: now.Add(-24 * time.Hour), wantEnd: now, wantStep: 360 * time.Second},
		{name: "两小时：恰好 30 秒", p: map[string]string{"start": unix(now.Add(-2 * time.Hour))}, wantStart: now.Add(-2 * time.Hour), wantEnd: now, wantStep: 30 * time.Second},
		{name: "两小时零一秒：向上取整到 60 秒", p: map[string]string{"start": unix(now.Add(-2*time.Hour - time.Second))}, wantStart: now.Add(-2*time.Hour - time.Second), wantEnd: now, wantStep: 60 * time.Second},
		{name: "调用者的步长更大时取它", p: map[string]string{"step": "60"}, wantStart: now.Add(-time.Hour), wantEnd: now, wantStep: time.Minute},
		{name: "调用者的步长小于下限时取下限", p: map[string]string{"step": "10"}, wantStart: now.Add(-time.Hour), wantEnd: now, wantStep: 30 * time.Second},
		{name: "步长一小时", p: map[string]string{"step": "3600"}, wantStart: now.Add(-time.Hour), wantEnd: now, wantStep: time.Hour},
		{name: "end 在 60 秒的容忍之内", p: map[string]string{"end": unix(now.Add(60 * time.Second))}, wantStart: now.Add(-time.Hour + time.Minute), wantEnd: now.Add(time.Minute), wantStep: 30 * time.Second},
		{name: "缺省的 start 截到保留期", p: map[string]string{"end": unix(oldest.Add(30 * time.Minute))}, wantStart: oldest.Add(time.Second), wantEnd: oldest.Add(30 * time.Minute), wantStep: 30 * time.Second},
		{name: "end 超出容忍", p: map[string]string{"end": unix(now.Add(61 * time.Second))}, wantErr: true},
		{name: "end 早于保留期", p: map[string]string{"end": unix(oldest)}, wantErr: true},
		{name: "start 早于保留期", p: map[string]string{"start": unix(oldest.Add(-time.Second)), "end": unix(oldest.Add(time.Hour))}, wantErr: true},
		{name: "start 等于 end", p: map[string]string{"start": unix(now.Add(-time.Minute)), "end": unix(now.Add(-time.Minute))}, wantErr: true},
		{name: "start 晚于 end", p: map[string]string{"start": unix(now), "end": unix(now.Add(-time.Minute))}, wantErr: true},
		{name: "跨度超过七天", p: map[string]string{"start": unix(now.Add(-168*time.Hour - time.Second))}, wantErr: true},
		{name: "步长超过一小时", p: map[string]string{"step": "3601"}, wantErr: true},
		{name: "步长为零", p: map[string]string{"step": "0"}, wantErr: true},
		{name: "步长带单位", p: map[string]string{"step": "30s"}, wantErr: true},
		{name: "步长是负数", p: map[string]string{"step": "-30"}, wantErr: true},
		{name: "步长太长", p: map[string]string{"step": "123456"}, wantErr: true},
		{name: "start 是小数", p: map[string]string{"start": "1765350000.5"}, wantErr: true},
		{name: "start 带符号", p: map[string]string{"start": "+1765350000"}, wantErr: true},
		{name: "start 是 RFC 3339", p: map[string]string{"start": "2026-12-12T00:00:00Z"}, wantErr: true},
		{name: "start 为空", p: map[string]string{"start": ""}, wantErr: true},
		{name: "end 位数过多", p: map[string]string{"end": "999999999999"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, err := rangeWindow(q, tc.p, now, ret)
			if tc.wantErr {
				var pe *paramError
				if !errors.As(err, &pe) {
					t.Fatalf("应以 paramError 拒绝，得到 %+v、%v", w, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外的错误：%v", err)
			}
			if !w.start.Equal(tc.wantStart) || !w.end.Equal(tc.wantEnd) || w.step != tc.wantStep {
				t.Fatalf("得到 %v..%v 步长 %v，期望 %v..%v 步长 %v", w.start, w.end, w.step, tc.wantStart, tc.wantEnd, tc.wantStep)
			}
			// 任何被接受的窗口都满足规格的约束。
			if !w.start.Before(w.end) || w.end.Sub(w.start) > q.MaxRange || w.step < q.MinStep || w.step > maxStep ||
				w.start.Before(oldest) || w.end.After(now.Add(maxFutureSkew)) || int(w.end.Sub(w.start)/w.step) > targetPoints {
				t.Fatalf("窗口违反约束：%+v", w)
			}
		})
	}
}

func TestInstantWindow(t *testing.T) {
	now := testNow
	ret := DefaultRetention
	if w, err := instantWindow(map[string]string{}, now, ret); err != nil || !w.at.Equal(now) {
		t.Fatalf("缺省应为当前时间：%v %v", w.at, err)
	}
	if w, err := instantWindow(map[string]string{"time": unix(now.Add(-time.Hour))}, now, ret); err != nil || !w.at.Equal(now.Add(-time.Hour)) {
		t.Fatalf("给出的时间应原样使用：%v %v", w.at, err)
	}
	if _, err := instantWindow(map[string]string{"time": unix(now.Add(60 * time.Second))}, now, ret); err != nil {
		t.Fatalf("60 秒的容忍之内应接受：%v", err)
	}
	for _, s := range []string{unix(now.Add(61 * time.Second)), unix(now.Add(-ret - time.Second)), "-1", "1.5", "x", ""} {
		if _, err := instantWindow(map[string]string{"time": s}, now, ret); err == nil {
			t.Errorf("time=%q 应被拒绝", s)
		}
	}
}

func TestParseParams(t *testing.T) {
	p, err := parseParams("cluster=prod-1&start=1&end=2", queryParams)
	if err != nil || len(p) != 3 || p["cluster"] != "prod-1" {
		t.Fatalf("合法的参数应解析：%v %v", p, err)
	}
	if p, err := parseParams("", nil); err != nil || len(p) != 0 {
		t.Fatalf("空查询串应接受：%v %v", p, err)
	}
	// 多处不合要求时，报的是按名字排序后的第一处。
	_, err = parseParams("zeta=1&alpha=2", queryParams)
	if err == nil || err.Error() != `unsupported parameter "alpha"` {
		t.Fatalf("错误应确定地指向 alpha：%v", err)
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour: "1h", 168 * time.Hour: "168h", 30 * time.Second: "30s", 15 * 24 * time.Hour: "360h",
		90 * time.Second: "90s", 2 * time.Minute: "2m",
	} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q，期望 %q", d, got, want)
		}
	}
}

func TestClip(t *testing.T) {
	s := "ab界c" // 界 占 3 字节，位于 2..4
	for n, want := range map[int]string{0: "", 2: "ab", 3: "ab", 4: "ab", 5: "ab界", 6: "ab界c", 100: "ab界c"} {
		if got := clip(s, n); got != want || !utf8.ValidString(got) {
			t.Errorf("clip(%q, %d) = %q，期望 %q", s, n, got, want)
		}
	}
}
