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

package trust

// 只给本包的外部测试（trust_test）用：外部测试要引用 sign，而 sign 引用本包。

// LoadRoots 读取 fsys 里 dir 下的 *.pub，与编进二进制的根走同一段代码。
var LoadRoots = loadRoots

// SetDevTrustRootsAllowed 模拟开发构建的 -ldflags -X，返回恢复函数。
func SetDevTrustRootsAllowed(v string) (restore func()) {
	old := devTrustRootsAllowed
	devTrustRootsAllowed = v
	return func() { devTrustRootsAllowed = old }
}
