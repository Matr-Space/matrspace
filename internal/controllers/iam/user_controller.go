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

// Package iam 放 IAM 控制器：撤销列表到期条目的回收、上游刷新令牌 Secret 的回收、平台服务账号的
// 生命周期，以及 MCP 路径权限上限（MCPAccessPolicy）的编译与下发。
//
// 不在这里的：按（身份源, 签发方, 上游主体）找或建 User、写 spec.identities 的组快照、LDAP 的定期
// 重查、禁用或强制下线时写 User 类撤销条目。这些只有网关自己的身份能写（RFC 0001 §8.4 第 2 条、
// §9.1 网关权限表、§14 命名空间表 matr-identity 一行），由网关内嵌的授权服务器做，接口见
// internal/authserver 的 IdentitySync 与 RevocationWriter。网关以外的身份不能决定权限。
//
// 设计依据：总体设计 3.2（matr-controller-manager 的“IAM”）、4.2、4.9 A；RFC 0001 §6.3（API 令牌与
// 平台服务账号）、§8.3（撤销列表）、§8.4（上游身份源）、§12.1（MCP 路径的权限上限）、§14。
package iam

import (
	"context"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

// ControllerName 是本控制器在 Manager 里的名字，也用于日志与指标。
const ControllerName = "iam-user"

// UserReconciler 调谐 iam.matrspace.com 的 User：写 Ready 条件（禁用的用户为 False）。
//
// v0.3.0-alpha.1 只有本地用户：用户与口令由 hub 本地的 matrctl（管理员 kubeconfig）创建，登录由网关
// 内嵌的授权服务器校验（决定 R-2）。
type UserReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=iam.matrspace.com,resources=users,verbs=get;list;watch
// +kubebuilder:rbac:groups=iam.matrspace.com,resources=users/status,verbs=get;update;patch

// Reconcile 写 User 的 Ready 条件。
func (r *UserReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj iamv1alpha1.User
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	// TODO(RFC 0001 §8.3)：只回收 matr-identity 里已到期（spec.expiresAt）的 Revocation，不新建；
	// 新建撤销条目只由网关做（internal/authserver 的 RevocationWriter）。
	// TODO(RFC 0001 §8.4)：用户或身份源删除时，回收 matr-identity 里对应的上游刷新令牌 Secret。
	// TODO(RFC 0001 §6.3)：PlatformServiceAccount 的生命周期另起一个 reconciler。
	cond := metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Active", ObservedGeneration: obj.Generation}
	if obj.Spec.Disabled {
		cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, "Disabled", "the user is disabled and cannot log in"
	}
	old := meta.FindStatusCondition(obj.Status.Conditions, cond.Type)
	if old != nil && old.Status == cond.Status && old.Reason == cond.Reason && obj.Status.ObservedGeneration == obj.Generation {
		return ctrl.Result{}, nil
	}
	obj.Status.ObservedGeneration = obj.Generation
	meta.SetStatusCondition(&obj.Status.Conditions, cond)
	log.V(1).Info("update user status", "ready", cond.Status)
	return ctrl.Result{}, r.Status().Update(ctx, &obj)
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *UserReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&iamv1alpha1.User{}).
		Named(ControllerName).
		Complete(r)
}
