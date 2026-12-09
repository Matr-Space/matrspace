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

package controllers

import (
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	infrav1alpha1 "matrspace.com/matrspace/providers/host/api/v1alpha1"
)

// HostMachineControllerName 是 HostMachine 控制器在 Manager 里的名字。
const HostMachineControllerName = "hostmachine"

// HostMachineReconciler 调谐 HostMachine：本 provider 的 InfraMachine。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type HostMachineReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hostmachines,verbs=get;list;watch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hostmachines/status,verbs=get;update;patch

// Reconcile 读取 HostMachine；对象不存在时直接返回。
func (r *HostMachineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj infrav1alpha1.HostMachine
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0004 §4.4)：按 HostPool 的认领规则认领主机，写 providerID 与 hostRef，按 RFC 0004 定稿文本实现。
	// TODO(RFC 0004 §5.1、§5.6、§5.7)：按认领授予引导数据 Secret 的读权限，经 HostTask 下发引导操作。
	// TODO(RFC 0004 §11)：删除时的同机重置重入与白名单清理（HostMachine 的终结器）。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *HostMachineReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&infrav1alpha1.HostMachine{}).
		Named(HostMachineControllerName).
		Complete(r)
}
