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

package iam

import (
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

// MCPAccessPolicyControllerName 是 MCP 策略控制器在 Manager 里的名字。
const MCPAccessPolicyControllerName = "iam-mcpaccesspolicy"

// MCPAccessPolicyReconciler 调谐 iam.matrspace.com 的 MCPAccessPolicy：mcp 通道的权限上限
// （总体设计 4.9 A；RFC 0001 §12.1）。
//
// 脚手架阶段只读取对象并返回，不做任何写入。
type MCPAccessPolicyReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=iam.matrspace.com,resources=mcpaccesspolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=iam.matrspace.com,resources=mcpaccesspolicies/status,verbs=get;update;patch

// Reconcile 读取 MCPAccessPolicy；对象不存在时直接返回。
func (r *MCPAccessPolicyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj iamv1alpha1.MCPAccessPolicy
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// TODO(RFC 0001 §12.1)：把策略与 Installation 已批准的 mcpRead 合并、按不变量校验，编译成平铺的
	// matr:impersonator:mcp:ceiling 规则与按客户端的准入参数；成员集群经 system.impersonation 与
	// system.guards 下发，hub 上直接写，按 RFC 定稿文本实现。
	// TODO(RFC 0001 §12.1、§14；RFC 0002 §8.2)：逐集群的结果写各平台 Cluster 的 MCPPolicyApplied 条件，
	// 本对象的 status 只留匹配与未下发的集群数和 Ready 条件。
	log.V(1).Info("reconcile skeleton, nothing to do", "generation", obj.Generation)
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *MCPAccessPolicyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&iamv1alpha1.MCPAccessPolicy{}).
		Named(MCPAccessPolicyControllerName).
		Complete(r)
}
