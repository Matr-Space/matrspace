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

package authorigin

import (
	"net/url"
	"strings"
)

// maxThenLen 是 then 的长度上限：授权请求的查询串（客户端 ID、回调地址、state、PKCE 挑战、resource、
// scope）远小于它；再长的不是正常的授权请求。
const maxThenLen = 8 << 10

// SafeAuthThen 只接受认证源上授权端点的相对地址（MCP 规格第 8 节“新 SafeAuthThen”），挡住开放重定向：
// 等于 /oauth/authorize，或以 /oauth/authorize? 开头（前缀精确匹配）；整串没有 //、反斜杠、#，只有可见的
// ASCII 字符（没有空白与控制字符）；解析后没有 scheme、主机、用户信息，路径恰好是 /oauth/authorize、
// 没有转义。不合要求的返回空串，调用方改为留在登录页，不回退到别的地址。
//
// 合法的授权请求查询串经 url.Values.Encode 编码后不会有 //（回调地址里的 :// 编成 %3A%2F%2F），
// RedirectToLogin 就是这样生成 then 的。
func SafeAuthThen(then string) string {
	if then == "" || len(then) > maxThenLen {
		return ""
	}
	if then != AuthorizePath && !strings.HasPrefix(then, AuthorizePath+"?") {
		return ""
	}
	if strings.Contains(then, "//") || strings.ContainsAny(then, "\\#") {
		return ""
	}
	for i := 0; i < len(then); i++ {
		if c := then[i]; c <= 0x20 || c >= 0x7f {
			return ""
		}
	}
	u, err := url.Parse(then)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" ||
		u.Path != AuthorizePath || u.RawPath != "" || u.Fragment != "" {
		return ""
	}
	return then
}

// authorizeThen 从一个授权请求生成 then：路径固定，查询串按 url.Values.Encode 重新编码（键排序、值全部
// 转义），结果总能通过 SafeAuthThen；查询串太长时返回空串。
func authorizeThen(q url.Values) string {
	then := AuthorizePath
	if enc := q.Encode(); enc != "" {
		then += "?" + enc
	}
	return SafeAuthThen(then)
}
