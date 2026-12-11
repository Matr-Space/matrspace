//go:build matrtesttime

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

package timescale

import (
	"math"
	"strings"
	"testing"
	"time"
)

const day = 24 * time.Hour

func TestScaleWithFactor(t *testing.T) {
	tests := []struct {
		name   string
		d      time.Duration
		factor int64
		want   time.Duration
	}{
		// 默认系数下 RFC 0002 §4.4 的几个时长（e2e 按这些值安排等待）。
		{"有效期 V", 30 * day, DefaultTestFactor, 10 * time.Minute},
		{"T = V/2", 15 * day, DefaultTestFactor, 5 * time.Minute},
		{"V/3 告警线", 10 * day, DefaultTestFactor, 200 * time.Second},
		{"严重告警 2 天", 2 * day, DefaultTestFactor, 40 * time.Second},
		{"路径一的过期上限 60 天", 60 * day, DefaultTestFactor, 20 * time.Minute},
		{"旧中间 CA 保留 V+60 天", 90 * day, DefaultTestFactor, 30 * time.Minute},
		{"续期退避上限 1 小时压到下限", time.Hour, DefaultTestFactor, time.Second},
		{"续期退避起点 1 分钟压到下限", time.Minute, DefaultTestFactor, time.Second},
		{"系数 1 不压缩", 30 * day, 1, 30 * day},
		{"系数 1 的秒级时长", 30 * time.Second, 1, 30 * time.Second},
		{"恰为下限", time.Second, DefaultTestFactor, time.Second},
		{"短于下限原样返回", 500 * time.Millisecond, DefaultTestFactor, 500 * time.Millisecond},
		{"零", 0, DefaultTestFactor, 0},
		{"负值", -day, DefaultTestFactor, -day},
		{"超大系数压到下限", 90 * day, math.MaxInt64, time.Second},
		{"最大时长", math.MaxInt64, 2, math.MaxInt64 / 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := scale(tc.d, tc.factor); got != tc.want {
				t.Errorf("scale(%v, %d) = %v，期望 %v", tc.d, tc.factor, got, tc.want)
			}
		})
	}
}

// 包文档里各自经过 Scale 的两个时长（续期退避的起点与上限、V 与 2 天的严重告警线等），压缩后大小关系
// 不能颠倒：Scale 对任何系数都单调不减。
func TestScaleMonotonic(t *testing.T) {
	durations := []time.Duration{
		-day, 0, 500 * time.Millisecond, time.Second, time.Second + 1, time.Minute, time.Hour,
		2 * day, 7 * day, 15 * day, 30 * day, 60 * day, 90 * day, math.MaxInt64,
	}
	for _, factor := range []int64{1, 2, 60, DefaultTestFactor, 1_000_000, math.MaxInt64} {
		for i, a := range durations {
			for _, b := range durations[i:] {
				if sa, sb := scale(a, factor), scale(b, factor); sa > sb {
					t.Errorf("系数 %d：scale(%v) = %v 大于 scale(%v) = %v", factor, a, sa, b, sb)
				}
			}
		}
	}
}

func TestParseFactor(t *testing.T) {
	tests := []struct {
		name    string
		v       string
		set     bool
		want    int64
		wantErr bool
	}{
		{name: "没设", set: false, want: DefaultTestFactor},
		{name: "空串", v: "", set: true, want: DefaultTestFactor},
		{name: "1 不压缩", v: "1", set: true, want: 1},
		{name: "默认值", v: "4320", set: true, want: 4320},
		{name: "其他整数", v: "60", set: true, want: 60},
		{name: "零", v: "0", set: true, wantErr: true},
		{name: "负数", v: "-5", set: true, wantErr: true},
		{name: "小数", v: "1.5", set: true, wantErr: true},
		{name: "带空格", v: " 60", set: true, wantErr: true},
		{name: "非数字", v: "fast", set: true, wantErr: true},
		{name: "溢出", v: "9223372036854775808", set: true, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseFactor(tc.v, tc.set)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseFactor(%q) = %d，期望报错", tc.v, got)
				}
				if !strings.Contains(err.Error(), TestFactorEnv) {
					t.Errorf("错误信息应指出环境变量 %s：%v", TestFactorEnv, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFactor(%q) 报错：%v", tc.v, err)
			}
			if got != tc.want {
				t.Errorf("parseFactor(%q) = %d，期望 %d", tc.v, got, tc.want)
			}
		})
	}
}

func TestMustFactorPanicsOnInvalid(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("无效取值应当 panic")
		}
	}()
	mustFactor("0", true)
}

// Scale、Factor 用的是进程启动时读到的系数（go test 进程可能带着环境变量运行，所以按 Factor 比较）。
func TestScaleUsesProcessFactor(t *testing.T) {
	if !Enabled {
		t.Fatal("测试构建的 Enabled 应为 true")
	}
	if Factor() < 1 {
		t.Fatalf("Factor() = %d，应不小于 1", Factor())
	}
	for _, d := range []time.Duration{0, time.Second, time.Minute, 15 * day, 30 * day} {
		if got, want := Scale(d), scale(d, Factor()); got != want {
			t.Errorf("Scale(%v) = %v，期望 %v", d, got, want)
		}
	}
}
