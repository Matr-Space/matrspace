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

package filters

import (
	"net/http"
	"testing"
)

// net/http 按规范形式存取请求头。精确头名在检查时先做 CanonicalHeaderKey，所以只要求规范化之后不重复；
// 前缀要与规范化之后的头名逐字比较，所以前缀本身必须是规范形式。
func TestHeaderNames(t *testing.T) {
	seen := map[string]bool{}
	for _, h := range InboundIdentityHeaders {
		c := http.CanonicalHeaderKey(h)
		if seen[c] {
			t.Errorf("%q 规范化之后重复", h)
		}
		seen[c] = true
	}
	for _, p := range InboundIdentityHeaderPrefixes {
		if got := http.CanonicalHeaderKey(p); got != p {
			t.Errorf("前缀 %q 不是规范形式，应为 %q", p, got)
		}
	}
}

func TestHardConstraint1RejectsInboundImpersonationHeaders(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.1)：带 Impersonate-* 的请求以 400 拒绝、其余身份类头丢弃；表驱动覆盖大小写变体、" +
		"HTTP/1.1 与 HTTP/2、同名头重复、经 Connection 声明为逐跳头、走私类畸形请求；出站请求头恰好等于白名单，" +
		"待 IdentityHeaderGuard 实现")
}
