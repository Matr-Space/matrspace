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

// Package all 引入 matr-controller-manager 的全部控制器包。各包在自己的 setup.go 里、于 init() 中
// 用 controllers.Register 登记；internal/controllers 自己不引用它们（否则各包登记时会循环引用），
// 所以由进程入口引入本包。
//
// 新的控制器包在这里加一行；已有包里新增控制器只改那个包的 setup.go。
package all

import (
	_ "matrspace.com/matrspace/internal/controllers/cluster"
	_ "matrspace.com/matrspace/internal/controllers/crds"
	_ "matrspace.com/matrspace/internal/controllers/delivery"
	_ "matrspace.com/matrspace/internal/controllers/extension"
	_ "matrspace.com/matrspace/internal/controllers/iam"
	_ "matrspace.com/matrspace/internal/controllers/ops"
	_ "matrspace.com/matrspace/internal/controllers/registration"
	_ "matrspace.com/matrspace/internal/controllers/tenant"
)
