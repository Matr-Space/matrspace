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

// probe 是 verify_binaries_test.go 构建的小程序：像产品二进制一样导入 internal/timescale，
// 分别以生产构建与测试时间构建编译，用来核对 hack/verify-binaries.sh 认得出测试时间构建。
// 输出一行：Enabled、Factor() 与 Scale(30 天)。
package main

import (
	"fmt"
	"time"

	"matrspace.com/matrspace/internal/timescale"
)

func main() {
	fmt.Println(timescale.Enabled, timescale.Factor(), timescale.Scale(30*24*time.Hour))
}
