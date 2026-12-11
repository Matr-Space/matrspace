//go:build !matrtesttime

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
	"testing"
	"time"
)

// 生产构建不压缩：任何时长原样返回，环境变量也不起作用。
func TestScaleProductionIsIdentity(t *testing.T) {
	t.Setenv(TestFactorEnv, "60")

	if Enabled {
		t.Fatal("生产构建的 Enabled 应为 false")
	}
	if got := Factor(); got != 1 {
		t.Fatalf("Factor() = %d，生产构建应为 1", got)
	}
	for _, d := range []time.Duration{
		0,
		-time.Second,
		time.Nanosecond,
		30 * time.Second,
		time.Hour,
		15 * 24 * time.Hour,
		30 * 24 * time.Hour,
		(30 + 60) * 24 * time.Hour,
		math.MaxInt64,
	} {
		if got := Scale(d); got != d {
			t.Errorf("Scale(%v) = %v，生产构建应原样返回", d, got)
		}
	}
}
