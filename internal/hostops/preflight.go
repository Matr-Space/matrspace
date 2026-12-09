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

package hostops

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
)

// Status 是一项预检的结果。
type Status string

const (
	// StatusPass 表示满足要求。
	StatusPass Status = "Pass"
	// StatusWarn 表示可以继续，但需要人留意。
	StatusWarn Status = "Warn"
	// StatusFail 表示不满足要求，阻断安装或升级。
	StatusFail Status = "Fail"
	// StatusInfo 表示只报告事实、不做判定。脚手架里的只读示例都是这一类。
	StatusInfo Status = "Info"
	// StatusUnsupported 表示当前系统不支持这项检查（例如在 macOS 上运行）。
	StatusUnsupported Status = "Unsupported"
)

// Result 是一项预检的结果。
type Result struct {
	// Name 是检查项的名字。
	Name string `json:"name"`
	// Status 是结果。
	Status Status `json:"status"`
	// Message 是给人读的一句话。
	Message string `json:"message"`
	// Details 是机器可读的细节，例如内核版本。
	Details map[string]string `json:"details,omitempty"`
}

// Check 是一项预检。检查只读，不修改主机。
//
// TODO(RFC 0004 §6.1、§6.2)：检查目录与判定表（按 Hub、控制面、工作节点等档位；Pass、Warn、Fail
// 的阈值；可授权修复的项），按 RFC 0004 定稿文本实现。
type Check interface {
	Name() string
	Run(ctx context.Context) Result
}

// Preflight 依次运行一组检查。主机 agent（由 HostTask 驱动）与 matrctl（由本地命令驱动）共用它
// （RFC 0004 §17.1）。
type Preflight struct {
	Checks []Check
}

// Run 运行全部检查并返回结果；ctx 取消后不再运行剩下的检查。
func (p Preflight) Run(ctx context.Context) []Result {
	results := make([]Result, 0, len(p.Checks))
	for _, c := range p.Checks {
		if ctx.Err() != nil {
			break
		}
		results = append(results, c.Run(ctx))
	}
	return results
}

// Blocked 报告结果里是否有阻断项。
func Blocked(results []Result) bool {
	for _, r := range results {
		if r.Status == StatusFail {
			return true
		}
	}
	return false
}

// Print 以人读的格式输出结果。
func Print(w io.Writer, results []Result) error {
	for _, r := range results {
		if _, err := fmt.Fprintf(w, "[%s] %s: %s\n", r.Status, r.Name, r.Message); err != nil {
			return err
		}
		for _, k := range slices.Sorted(maps.Keys(r.Details)) {
			if _, err := fmt.Fprintf(w, "    %s: %s\n", k, r.Details[k]); err != nil {
				return err
			}
		}
	}
	return nil
}
