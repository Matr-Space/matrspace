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

import "time"

// Enabled 报告本构建是否压缩协议时长；生产构建为 false。
// 是常量，所以调用方 if timescale.Enabled 的两个分支在两种构建里都参与编译与类型检查。
const Enabled = false

// Scale 返回协议时长 d 在本构建里的取值；生产构建原样返回。
func Scale(d time.Duration) time.Duration { return d }

// Factor 返回本进程的压缩系数；生产构建为 1。
func Factor() int64 { return 1 }
