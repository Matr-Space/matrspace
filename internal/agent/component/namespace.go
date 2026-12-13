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

// refreshNamespace 在不执行 Helm 时（输入不变的 Apply、漂移纠正）按当前的仓库配置与记录的 Pod 安全级别
// 重写命名空间的标签与 matr-registry-pull：凭据轮换后组件的新 Pod 用新凭据拉镜像，被删的拉取凭据与被改
// 的 Pod 安全标签补回来（复核修正）。只读本地的仓库配置（成员集群上是 matr-system/matr-registry），断连时
// 照样能做。
//
// 仓库配置读不到时不动拉取凭据（EnsureNamespace 收到空凭据会删掉它），只记日志：下一次完整的应用会报
// RegistryNotConfigured。psa 为空（记录里还没有）时什么也不做，免得按默认级别放宽命名空间。
func (e *Engine) refreshNamespace(ctx context.Context, c client.Client, rel helmx.Release, psa, bd string) error {
	if psa == "" {
		return nil
	}
	_, pullSecret, err := e.o.Registry(ctx)
	if err != nil {
		e.o.Log.Info("registry configuration unavailable; namespace and pull secret not refreshed", "bundleDeployment", bd, "error", err.Error())
		return nil
	}
	rel.PodSecurity = psa
	return e.ensureNamespace(ctx, c, rel, pullSecret)
}
