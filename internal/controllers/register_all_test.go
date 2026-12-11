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

// 本包的测试（manager_test.go）要登记表里有全部控制器，但包内测试不能引入 internal/controllers/all
// （它经各控制器包引用本包，构成循环）。外部测试包可以：它与包内测试编进同一个测试二进制，各控制器
// 包的 init() 在测试开始前登记到同一张表。
package controllers_test

import (
	_ "matrspace.com/matrspace/internal/controllers/all"
)
