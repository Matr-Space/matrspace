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

// Package ops 放 ops.matrspace.com 里归内核控制器的部分：支持包（SupportBundle）展开为逐集群的
// 采集任务（CollectionTask），汇总结果、到期回收产物与任务。
//
// UpgradePlan、NodeMaintenance、EtcdBackupPolicy、EtcdRestore 的 CRD 虽由内核安装，控制器在集群
// 生命周期系统扩展里（RFC 0004 §17.7、§21），不在本包。
//
// 设计依据：总体设计 10.3“支持包”；RFC 0002 §14（支持包的采集与上传）。
package ops

import (
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

// ControllerName 是本控制器在 Manager 里的名字，也用于日志与指标。
const ControllerName = "ops-supportbundle"

// SupportBundleReconciler 调谐 ops.matrspace.com 的 SupportBundle。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type SupportBundleReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=ops.matrspace.com,resources=supportbundles,verbs=get;list;watch
// +kubebuilder:rbac:groups=ops.matrspace.com,resources=supportbundles/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ops.matrspace.com,resources=collectiontasks,verbs=get;list;watch

// Reconcile 读取 SupportBundle；对象不存在时直接返回。
func (r *SupportBundleReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj opsv1alpha1.SupportBundle
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0002 §14)：按选中的集群在各集群命名空间 matr-cluster-<名> 里展开 CollectionTask，
	// agent 经连接 (2) 领取、采集后上传（不经隧道）；汇总各任务的状态，按 RFC 定稿文本实现。
	// TODO(RFC 0002 §14)：hub 一侧的采集；到期后删除产物与任务。产物是文件，不落 CRD（总体设计 10.3）。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *SupportBundleReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&opsv1alpha1.SupportBundle{}).
		Named(ControllerName).
		Complete(r)
}
