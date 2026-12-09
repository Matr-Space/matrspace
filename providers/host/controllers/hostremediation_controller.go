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

// HostRemediationControllerName 是 HostRemediation 控制器在 Manager 里的名字。
const HostRemediationControllerName = "hostremediation"

// HostRemediationReconciler 调谐 HostRemediation：MachineHealthCheck 的外部修复。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type HostRemediationReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hostremediations,verbs=get;list;watch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hostremediations/status,verbs=get;update;patch

// Reconcile 读取 HostRemediation；对象不存在时直接返回。
func (r *HostRemediationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj infrav1alpha1.HostRemediation
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0004 §14.1、§14.2)：外部修复的处置流程（重启、重置重入、报废），按 RFC 0004 定稿文本实现；
	// 人工决定带作出时的 hub 纪元，纪元不同即作废（RFC 0004 §17.5 第 3 道防线）。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *HostRemediationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&infrav1alpha1.HostRemediation{}).
		Named(HostRemediationControllerName).
		Complete(r)
}
