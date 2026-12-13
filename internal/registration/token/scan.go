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

package token

import "regexp"

// Pattern 是一种平台凭据的前缀与供密钥扫描用的正则（决定 K-3；登记表与说明见包文档）。
type Pattern struct {
	// Name 是扫描规则名（gitleaks 的 id、GitHub 自定义模式的名字都可以直接用）。
	Name string
	// Prefix 是凭据的固定前缀，全平台唯一。
	Prefix string
	// Regexp 是 RE2 语法的扫描正则。
	Regexp string
	// Credential 是凭据名，给人看。
	Credential string
}

// Patterns 是平台全部不透明凭据的前缀与扫描正则，与包文档里的表一一对应（测试核对两者一致、前缀互不为前缀）。
// 新加凭据时两处一起改。
var Patterns = []Pattern{
	{Name: "matrspace-personal-access-token", Prefix: "matr_pat_",
		Regexp: `\bmatr_pat_[a-z2-7]{26}_[a-z2-7]{52}\b`, Credential: "personal access token"},
	{Name: "matrspace-cluster-join-token", Prefix: JoinPrefix,
		Regexp: `\bmjt1\.[a-z0-9-]{1,50}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b`, Credential: "cluster join token"},
	{Name: "matrspace-cluster-recovery-token", Prefix: RecoveryPrefix,
		Regexp: `\bmrc1\.[a-z0-9-]{1,50}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b`, Credential: "cluster recovery token"},
	{Name: "matrspace-host-enrollment-token", Prefix: "mht1.",
		Regexp: `\bmht1\.[a-z0-9-]{1,63}\.[a-z0-9]{10}\.[A-Za-z0-9_-]{43}\b`, Credential: "host enrollment token"},
	{Name: "matrspace-mcp-refresh-token", Prefix: "mrt1.",
		Regexp: `\bmrt1\.[a-z]+-[0-9a-f]{12}\.[A-Za-z0-9_-]{40,}`, Credential: "MCP refresh token"},
}

// CompiledPatterns 返回 Patterns 编译后的正则，顺序相同。正则写错是编程错误，直接 panic。
func CompiledPatterns() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(Patterns))
	for i, p := range Patterns {
		out[i] = regexp.MustCompile(p.Regexp)
	}
	return out
}
