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

// Package tenant 放租户与 RBAC 编译的控制器：企业空间、项目、配额，以及把四级角色编译成
// 成员集群上按平台组绑定的 RBAC，经租户类 BundleDeployment 下发。
//
// 设计依据：总体设计 3.2（“租户与 RBAC 编译”）、4.3；RFC 0001 §10（RBAC 编译：§10.2 组名规则、
// §10.3 编译产物与绑定预算、§10.5 命名空间归属、§10.6 配额切分）；RFC 0002 §6.5（租户内容）。
package tenant

import (
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

// ControllerName 是本控制器在 Manager 里的名字，也用于日志与指标。
const ControllerName = "tenant-workspace"

// WorkspaceReconciler 调谐 tenant.matrspace.com 的 Workspace。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type WorkspaceReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=workspaces,verbs=get;list;watch
// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=workspaces/status,verbs=get;update;patch

// Reconcile 读取 Workspace；对象不存在时直接返回。
func (r *WorkspaceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj tenantv1alpha1.Workspace
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0001 §10.3)：把企业空间内的角色绑定编译成成员集群上的 RBAC（只绑定平台组，
	// 组名按 §10.2），产物经租户类 BundleDeployment 下发（RFC 0002 §6.5），按 RFC 定稿文本实现。
	// TODO(RFC 0001 §10.5、§10.6)：命名空间归属校验与配额切分，按 RFC 定稿文本实现。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *WorkspaceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&tenantv1alpha1.Workspace{}).
		Named(ControllerName).
		Complete(r)
}
