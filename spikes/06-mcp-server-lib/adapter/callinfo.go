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

package adapter

import (
	"context"
)

// 附加信息的键（RFC 0001 §3.3）。
const (
	ExtraChannel    = "matrspace.com/channel"
	ExtraCredential = "matrspace.com/credential"
	ExtraScope      = "matrspace.com/scope"
	ExtraPath       = "matrspace.com/path"
	ExtraMCPClient  = "matrspace.com/mcp-client"
	ExtraMCPTool    = "matrspace.com/mcp-tool"
)

// CallInfo 是一次 tools/call 的标识，由适配层写进上下文，Provider 据此填 mcp-tool。
type CallInfo struct {
	Tool string
	// Target 是适配层从参数里读到的 cluster（不是字符串或没有时为空，表示默认目标，与上游的
	// GetString 同一规则）。Bound 为 true 时 Provider 核对上游要取的目标与它一致。
	Target string
	Bound  bool
}

type callInfoKey struct{}

// WithCallInfo 把本次调用的标识写进上下文。
func WithCallInfo(ctx context.Context, ci CallInfo) context.Context {
	return context.WithValue(ctx, callInfoKey{}, ci)
}

func callInfoFrom(ctx context.Context) (CallInfo, bool) {
	ci, ok := ctx.Value(callInfoKey{}).(CallInfo)
	return ci, ok
}

// confirmation 是适配层对一次写调用的确认标记。只有 confirm.go 在核对了确认结果之后才写入；
// writeGate 只认它。
type confirmation struct {
	Tool   string
	Digest string
}

type confirmedKey struct{}

func withConfirmed(ctx context.Context, c confirmation) context.Context {
	return context.WithValue(ctx, confirmedKey{}, c)
}

func confirmedFrom(ctx context.Context) (confirmation, bool) {
	c, ok := ctx.Value(confirmedKey{}).(confirmation)
	return c, ok
}
