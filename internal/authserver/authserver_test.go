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

// TestAssertionIssuerRequiresAuthenticatedIdentity 是硬约束 2 在签发一侧的占位（RFC 0001 §5.2“测试”）。
func TestAssertionIssuerRequiresAuthenticatedIdentity(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.2、§6.6)：没有已认证身份时签发必然失败；断言里的主体恒等于认证得到的主体，" +
		"随授权服务器的实现（authelia.com/provider/oauth2，决定 C-1）补上")
}
