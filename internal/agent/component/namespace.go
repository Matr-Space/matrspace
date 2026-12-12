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

package component

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/delivery/helmx"
)

// ensureNamespace 是实现规格 X3 §7.3 第 7 步：release 命名空间由平台以 matr-extension 建，带
// extension.matrspace.com/name 与 values 给的 Pod 安全级别（决定 X3-D6）；pullSecret 非空时在其中写
// matr-registry-pull，chart 经 matrspace.imagePullSecrets 引用它。没有凭据时不建这个 Secret：注入的引用
// 指向不存在的 Secret，kubelet 记一条告警事件后匿名拉取（适用于允许匿名读的仓库）。
//
// 命名空间不设默认拒绝的 NetworkPolicy：组件后端（如 vmagent）要接受入站连接（决定 X3-D6）。
func (e *Engine) ensureNamespace(ctx context.Context, c client.Client, rel helmx.Release, pullSecret []byte) error {
	if err := helmx.EnsureNamespace(ctx, c, rel, pullSecret); err != nil {
		return failDefault(ReasonNamespaceFailed, err)
	}
	return nil
}
