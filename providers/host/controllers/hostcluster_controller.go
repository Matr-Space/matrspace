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

// HostClusterControllerName 是 HostCluster 控制器在 Manager 里的名字。
const HostClusterControllerName = "hostcluster"

// HostClusterReconciler 调谐 HostCluster：本 provider 的 InfraCluster。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type HostClusterReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hostclusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=infrastructure.cluster.x-k8s.io,resources=hostclusters/status,verbs=get;update;patch

// Reconcile 读取 HostCluster；对象不存在时直接返回。
func (r *HostClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj infrav1alpha1.HostCluster
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0004 §4.2)：按 Cluster API v1beta2 的 InfraCluster 契约写 controlPlaneEndpoint 与
	// status.initialization.provisioned；脚手架不引入 sigs.k8s.io/cluster-api（总体设计 11.1 第 1 项待验证）。
	// TODO(RFC 0004 §9、§10)：控制面端点与高可用、默认 CNI 的安装（经连接 (1)），待 RFC 0004 评审。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *HostClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&infrav1alpha1.HostCluster{}).
		Named(HostClusterControllerName).
		Complete(r)
}
