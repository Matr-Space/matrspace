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

// HostControllerName 是 Host 控制器在 Manager 里的名字。
const HostControllerName = "host"

// HostReconciler 调谐集群级的 Host：一台已入网的主机。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type HostReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hosts,verbs=get;list;watch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hosts/status,verbs=get;update;patch

// Reconcile 读取 Host；对象不存在时直接返回。
func (r *HostReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj infrav1alpha1.Host
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0004 §4.3、§5.2)：主机的身份、处置状态（disposition）与控制面资格，按 RFC 0004 定稿文本实现。
	// TODO(RFC 0004 §5.4；RFC 0002 §11.2)：SSH 引导与脚本入网（SSH 引导组件是单独的 Deployment，RFC 0004 §17.7）。
	// TODO(RFC 0004 §17.5)：hub 纪元变化后、主机放行之前只下发只读的 Preflight 与 CollectDiagnostics。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *HostReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&infrav1alpha1.Host{}).
		Named(HostControllerName).
		Complete(r)
}
