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
	"fmt"
	"os"
	"strconv"
	"time"
)

// Enabled 报告本构建是否压缩协议时长；测试构建为 true。
const Enabled = true

// minScaled 是压缩结果的下限，免得误把秒级的周期交给 Scale 时压成毫秒级的忙等。
const minScaled = time.Second

// testScale 是本进程的压缩系数，进程启动时从 TestFactorEnv 读取。
// hack/verify-binaries.sh 按符号名 timescale.testScale 识别测试构建，改名时同步修改那里。
var testScale = mustFactor(os.LookupEnv(TestFactorEnv))

// Scale 返回协议时长 d 在本构建里的取值：除以压缩系数，结果不低于 1 秒；
// 本来就不超过 1 秒的（含零与负值）原样返回。
func Scale(d time.Duration) time.Duration { return scale(d, testScale) }

// Factor 返回本进程的压缩系数。
func Factor() int64 { return testScale }

func scale(d time.Duration, factor int64) time.Duration {
	if d <= minScaled {
		return d
	}
	return max(d/time.Duration(factor), minScaled)
}

// parseFactor 解析环境变量的取值：没设或为空时取默认值，否则必须是不小于 1 的十进制整数。
func parseFactor(v string, set bool) (int64, error) {
	if !set || v == "" {
		return DefaultTestFactor, nil
	}
	f, err := strconv.ParseInt(v, 10, 64)
	if err != nil || f < 1 {
		return 0, fmt.Errorf("timescale: 环境变量 %s=%q 无效：要求不小于 1 的十进制整数（1 表示不压缩）", TestFactorEnv, v)
	}
	return f, nil
}

func mustFactor(v string, set bool) int64 {
	f, err := parseFactor(v, set)
	if err != nil {
		panic(err)
	}
	return f
}
