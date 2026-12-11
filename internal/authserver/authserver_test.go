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

package authserver

import (
	"strings"
	"testing"
)

func TestEndpoints(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Endpoints {
		if !strings.HasPrefix(p, "/") {
			t.Errorf("路径 %q 应以 / 开头", p)
		}
		if seen[p] {
			t.Errorf("路径 %q 重复", p)
		}
		seen[p] = true
		// 扩展身份凭据的签发方只在内部监听端口上提供（RFC 0001 §4.1），不得出现在对外的路径里。
		if strings.HasPrefix(p, "/oauth/ext/") {
			t.Errorf("路径 %q 只应在内部监听端口上提供", p)
		}
	}
}

// 硬约束 2 在签发一侧的用例（RFC 0001 §5.2“测试”）在 assertions_test.go：没有已认证主体、组不是由
// 这个主体算出时签发失败（TestIssueRejects），断言里的主体恒等于认证得到的主体（TestIssueVerifyCrossCheck）。
