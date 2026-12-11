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
//
// v0.3.0-alpha.1（决定 R-2）：只有 hub 一个集群，项目环境直接建在 hub 上，RBAC 由控制器直接写进环境
// 命名空间，不经 BundleDeployment 下发；只编译内置全局角色（平台管理员、平台只读）。企业空间与项目
// 成员、配额、NamespaceClaim 随 RBAC 编译的完整实现补上。
package tenant

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

// ControllerName 是本控制器在 Manager 里的名字，也用于日志与指标。
const ControllerName = "tenant-workspace"

// WorkspaceFinalizer 保证企业空间的命名空间（连同其中的项目）先删完，Workspace 才消失。
const WorkspaceFinalizer = "tenant.matrspace.com/workspace"

// ReadyCondition 是 Workspace 与 Project 的 Ready 条件。
const ReadyCondition = "Ready"

// WorkspaceReconciler 调谐 tenant.matrspace.com 的 Workspace：在 hub 上建命名空间 matr-ws-<名>。
type WorkspaceReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=workspaces,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=workspaces/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=workspaces/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete

// Reconcile 建企业空间的命名空间并写状态；删除时先删命名空间。
func (r *WorkspaceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj tenantv1alpha1.Workspace
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	nsName := tenantv1alpha1.WorkspaceNamespace(obj.Name)

	if obj.DeletionTimestamp != nil {
		if !controllerutil.ContainsFinalizer(&obj, WorkspaceFinalizer) {
			return ctrl.Result{}, nil
		}
		var ns corev1.Namespace
		err := r.Get(ctx, client.ObjectKey{Name: nsName}, &ns)
		switch {
		case apierrors.IsNotFound(err):
			controllerutil.RemoveFinalizer(&obj, WorkspaceFinalizer)
			return ctrl.Result{}, r.Update(ctx, &obj)
		case err != nil:
			return ctrl.Result{}, err
		case ns.DeletionTimestamp == nil && ns.Labels[tenantv1alpha1.LabelWorkspace] == obj.Name:
			log.Info("deleting workspace namespace", "namespace", nsName)
			if err := r.Delete(ctx, &ns); client.IgnoreNotFound(err) != nil {
				return ctrl.Result{}, err
			}
		case ns.Labels[tenantv1alpha1.LabelWorkspace] != obj.Name:
			// 不是本企业空间建的命名空间：不删它。
			controllerutil.RemoveFinalizer(&obj, WorkspaceFinalizer)
			return ctrl.Result{}, r.Update(ctx, &obj)
		}
		// 命名空间删除完成后由 Owns 的事件再次触发。
		return ctrl.Result{}, nil
	}

	if controllerutil.AddFinalizer(&obj, WorkspaceFinalizer) {
		if err := r.Update(ctx, &obj); err != nil {
			return ctrl.Result{}, err
		}
	}

	cond := metav1.Condition{Type: ReadyCondition, Status: metav1.ConditionTrue, Reason: "NamespaceReady", ObservedGeneration: obj.Generation}
	var ns corev1.Namespace
	err := r.Get(ctx, client.ObjectKey{Name: nsName}, &ns)
	switch {
	case apierrors.IsNotFound(err):
		ns = corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: nsName,
			Labels: map[string]string{
				tenantv1alpha1.LabelWorkspace:  obj.Name,
				"app.kubernetes.io/managed-by": "matrspace",
			},
		}}
		if err := r.Create(ctx, &ns); err != nil && !apierrors.IsAlreadyExists(err) {
			return ctrl.Result{}, err
		}
		log.Info("created workspace namespace", "namespace", nsName)
	case err != nil:
		return ctrl.Result{}, err
	case ns.Labels[tenantv1alpha1.LabelWorkspace] != obj.Name:
		cond.Status, cond.Reason = metav1.ConditionFalse, "NamespaceConflict"
		cond.Message = "namespace " + nsName + " exists and does not belong to this workspace"
	case ns.DeletionTimestamp != nil:
		cond.Status, cond.Reason = metav1.ConditionFalse, "NamespaceTerminating"
		cond.Message = "namespace " + nsName + " is still terminating"
	}

	before := obj.Status.DeepCopy()
	obj.Status.ObservedGeneration = obj.Generation
	obj.Status.Namespace = nsName
	meta.SetStatusCondition(&obj.Status.Conditions, cond)
	if before.Namespace != obj.Status.Namespace || before.ObservedGeneration != obj.Status.ObservedGeneration ||
		!conditionEqual(before.Conditions, obj.Status.Conditions) {
		if err := r.Status().Update(ctx, &obj); err != nil {
			if apierrors.IsConflict(err) {
				return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
			}
			return ctrl.Result{}, err
		}
	}
	if cond.Status != metav1.ConditionTrue {
		return ctrl.Result{RequeueAfter: requeueOnConflict}, nil
	}
	return ctrl.Result{}, nil
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *WorkspaceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&tenantv1alpha1.Workspace{}).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(
			func(_ context.Context, o client.Object) []ctrl.Request {
				ws := o.GetLabels()[tenantv1alpha1.LabelWorkspace]
				if ws == "" || o.GetLabels()[tenantv1alpha1.LabelProjectEnvironment] != "" {
					return nil
				}
				return []ctrl.Request{{NamespacedName: client.ObjectKey{Name: ws}}}
			})).
		Named(ControllerName).
		Complete(r)
}

func conditionEqual(a, b []metav1.Condition) bool {
	if len(a) != len(b) {
		return false
	}
	for _, c := range b {
		o := meta.FindStatusCondition(a, c.Type)
		if o == nil || o.Status != c.Status || o.Reason != c.Reason || o.Message != c.Message ||
			o.ObservedGeneration != c.ObservedGeneration {
			return false
		}
	}
	return true
}
