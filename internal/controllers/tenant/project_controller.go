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

package tenant

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

// ProjectControllerName 是项目控制器的名字。
const ProjectControllerName = "tenant-project"

// ProjectFinalizer 保证项目的环境命名空间先删完，Project 才消失。
const ProjectFinalizer = "tenant.matrspace.com/project"

const requeueOnConflict = 30 * time.Second

// 环境命名空间里由控制器维护的 RoleBinding（v0.3.0-alpha.1 的 RBAC 编译产物）。
const (
	// BindingAdmins 把内置 admin 角色授给平台管理员组（以后加上项目管理员组）。
	BindingAdmins = "matr:project-admins"
	// BindingViewers 把内置 view 角色授给平台只读组。
	BindingViewers = "matr:project-viewers"
	// BindingImpersonator 让成员侧 console impersonator 在本命名空间里可模拟写操作（RFC 0001 §9.5：
	// Hub 类型的成员角色 impersonator 只在环境命名空间里可写）。
	BindingImpersonator = "matr:impersonator-console"
	// ImpersonatorEnvironmentRole 是 chart 安装的 ClusterRole：本命名空间内全部动词的 impersonate-on。
	ImpersonatorEnvironmentRole = "matr:impersonator:console:environment"
)

// ProjectReconciler 调谐 tenant.matrspace.com 的 Project：为每个环境建命名空间并写入 RBAC。
type ProjectReconciler struct {
	client.Client
	// AgentNamespace 是成员角色的 impersonator 所在的命名空间（RFC 0002 §13.2），默认 matr-system。
	AgentNamespace string
	// MemberImpersonator 是成员侧 console 通道的 impersonator，默认 matr-impersonator-console。
	MemberImpersonator string
}

// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=projects,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=projects/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=tenant.matrspace.com,resources=projects/finalizers,verbs=update
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=rolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=bind,resourceNames=admin;view;matr:impersonator:console:environment

// Reconcile 建环境命名空间与其中的 RoleBinding；删掉不再需要的环境；删除项目时删全部环境。
func (r *ProjectReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj tenantv1alpha1.Project
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	ws, ok := strings.CutPrefix(obj.Namespace, tenantv1alpha1.WorkspaceNamespacePrefix)

	if obj.DeletionTimestamp != nil {
		if !controllerutil.ContainsFinalizer(&obj, ProjectFinalizer) {
			return ctrl.Result{}, nil
		}
		remaining, err := r.deleteEnvironments(ctx, &obj, nil)
		if err != nil {
			return ctrl.Result{}, err
		}
		if remaining > 0 {
			log.Info("waiting for environment namespaces to be deleted", "remaining", remaining)
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}
		controllerutil.RemoveFinalizer(&obj, ProjectFinalizer)
		return ctrl.Result{}, r.Update(ctx, &obj)
	}

	if controllerutil.AddFinalizer(&obj, ProjectFinalizer) {
		if err := r.Update(ctx, &obj); err != nil {
			return ctrl.Result{}, err
		}
	}

	before := obj.Status.DeepCopy()
	obj.Status.ObservedGeneration = obj.Generation
	ready := metav1.Condition{Type: ReadyCondition, Status: metav1.ConditionTrue, Reason: "EnvironmentsReady", ObservedGeneration: obj.Generation}
	var statuses []tenantv1alpha1.ProjectEnvironmentStatus
	retry := false

	if !ok {
		ready.Status, ready.Reason = metav1.ConditionFalse, "NotInWorkspace"
		ready.Message = "projects must be created in a workspace namespace matr-ws-<workspace>"
	} else {
		var wsObj tenantv1alpha1.Workspace
		if err := r.Get(ctx, client.ObjectKey{Name: ws}, &wsObj); err != nil {
			if !apierrors.IsNotFound(err) {
				return ctrl.Result{}, err
			}
			ready.Status, ready.Reason = metav1.ConditionFalse, "WorkspaceNotFound"
			ready.Message = "workspace " + ws + " not found"
		} else {
			for _, env := range obj.Spec.Environments {
				st := r.reconcileEnvironment(ctx, ws, &obj, env)
				statuses = append(statuses, st)
				if st.Phase != "Ready" {
					retry = true
					ready.Status, ready.Reason = metav1.ConditionFalse, "EnvironmentsNotReady"
					ready.Message = fmt.Sprintf("environment %s: %s", st.Name, st.Message)
				}
			}
			// 删掉已从 spec 里去掉的环境。
			keep := map[string]bool{}
			for _, st := range statuses {
				if st.Phase == "Ready" || st.Phase == "Pending" {
					keep[st.Namespace] = true
				}
			}
			if _, err := r.deleteEnvironments(ctx, &obj, keep); err != nil {
				return ctrl.Result{}, err
			}
		}
	}

	obj.Status.Environments = statuses
	meta.SetStatusCondition(&obj.Status.Conditions, ready)
	if before.ObservedGeneration != obj.Status.ObservedGeneration ||
		!conditionEqual(before.Conditions, obj.Status.Conditions) || !envStatusEqual(before.Environments, statuses) {
		if err := r.Status().Update(ctx, &obj); err != nil {
			if apierrors.IsConflict(err) {
				return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
			}
			return ctrl.Result{}, err
		}
	}
	if retry || ready.Status != metav1.ConditionTrue {
		return ctrl.Result{RequeueAfter: requeueOnConflict}, nil
	}
	return ctrl.Result{}, nil
}

// EnvironmentNamespace 返回环境的命名空间：spec 里给了就用它，否则取 <企业空间>-<项目>-<环境名>。
func EnvironmentNamespace(ws, project string, env tenantv1alpha1.ProjectEnvironment) string {
	if env.Namespace != "" {
		return env.Namespace
	}
	return ws + "-" + project + "-" + env.Name
}

// ReservedNamespace 判断命名空间是否保留，不能被 Project 引用（总体设计 4.3）。
func ReservedNamespace(ns string) bool {
	switch ns {
	case "default", "kube-system", "kube-public", "kube-node-lease":
		return true
	}
	return strings.HasPrefix(ns, "matr-") || strings.HasPrefix(ns, "kube-") || strings.HasPrefix(ns, "cilium")
}

func (r *ProjectReconciler) reconcileEnvironment(ctx context.Context, ws string, p *tenantv1alpha1.Project, env tenantv1alpha1.ProjectEnvironment) tenantv1alpha1.ProjectEnvironmentStatus {
	nsName := EnvironmentNamespace(ws, p.Name, env)
	st := tenantv1alpha1.ProjectEnvironmentStatus{Name: env.Name, Cluster: env.Cluster, Namespace: nsName, Phase: "Pending"}
	fail := func(format string, args ...any) tenantv1alpha1.ProjectEnvironmentStatus {
		st.Phase, st.Message = "Failed", fmt.Sprintf(format, args...)
		return st
	}
	if errs := validation.IsDNS1123Label(nsName); len(errs) > 0 {
		return fail("invalid namespace %q: %s", nsName, strings.Join(errs, "; "))
	}
	if ReservedNamespace(nsName) {
		return fail("namespace %q is reserved", nsName)
	}
	var c clusterv1alpha1.Cluster
	if err := r.Get(ctx, client.ObjectKey{Name: env.Cluster}, &c); err != nil {
		if apierrors.IsNotFound(err) {
			return fail("cluster %q not found", env.Cluster)
		}
		return fail("get cluster: %v", err)
	}
	if c.Spec.Type != clusterv1alpha1.ClusterTypeHub {
		// TODO(RFC 0001 §10.3；RFC 0002 §6.5)：成员集群上的环境经租户类 BundleDeployment 下发。
		return fail("cluster %q is not supported in v0.3.0-alpha.1 (only the Hub cluster)", env.Cluster)
	}
	st.ClusterUID = string(c.UID)

	var ns corev1.Namespace
	err := r.Get(ctx, client.ObjectKey{Name: nsName}, &ns)
	switch {
	case apierrors.IsNotFound(err):
		ns = corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: nsName,
			Labels: map[string]string{
				tenantv1alpha1.LabelProjectEnvironment: "true",
				tenantv1alpha1.LabelWorkspace:          ws,
				tenantv1alpha1.LabelProject:            p.Name,
				tenantv1alpha1.LabelEnvironment:        env.Name,
				"app.kubernetes.io/managed-by":         "matrspace",
				// Hub 类型按受限档的编译规则（RFC 0001 §9.5），受限档下 Pod 安全级别不高于 baseline（总体设计 7.1）。
				"pod-security.kubernetes.io/enforce": "baseline",
				"pod-security.kubernetes.io/warn":    "restricted",
			},
			Annotations: map[string]string{tenantv1alpha1.AnnotationProjectUID: string(p.UID)},
		}}
		if err := r.Create(ctx, &ns); err != nil && !apierrors.IsAlreadyExists(err) {
			return fail("create namespace: %v", err)
		}
	case err != nil:
		return fail("get namespace: %v", err)
	case ns.Annotations[tenantv1alpha1.AnnotationProjectUID] != string(p.UID):
		// 名字不复用（RFC 0001 §10.2）：别的项目（或非平台）建的同名命名空间不认领。
		return fail("namespace %q already exists and is not owned by this project", nsName)
	case ns.DeletionTimestamp != nil:
		st.Message = "namespace is terminating"
		return st
	}

	if err := r.ensureBindings(ctx, nsName); err != nil {
		return fail("write role bindings: %v", err)
	}
	st.Phase = "Ready"
	return st
}

func (r *ProjectReconciler) ensureBindings(ctx context.Context, ns string) error {
	agentNS := r.AgentNamespace
	if agentNS == "" {
		agentNS = "matr-system"
	}
	imp := r.MemberImpersonator
	if imp == "" {
		imp = "matr-impersonator-console"
	}
	labels := map[string]string{"app.kubernetes.io/managed-by": "matrspace"}
	want := []rbacv1.RoleBinding{
		{
			ObjectMeta: metav1.ObjectMeta{Name: BindingAdmins, Namespace: ns, Labels: labels},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "admin"},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName,
				Name: iamv1alpha1.GlobalRoleGroup(iamv1alpha1.GlobalRolePlatformAdmin)}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: BindingViewers, Namespace: ns, Labels: labels},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "view"},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName,
				Name: iamv1alpha1.GlobalRoleGroup(iamv1alpha1.GlobalRolePlatformViewer)}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: BindingImpersonator, Namespace: ns, Labels: labels},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: ImpersonatorEnvironmentRole},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: imp, Namespace: agentNS}},
		},
	}
	for i := range want {
		w := &want[i]
		var got rbacv1.RoleBinding
		err := r.Get(ctx, client.ObjectKeyFromObject(w), &got)
		switch {
		case apierrors.IsNotFound(err):
			if err := r.Create(ctx, w); err != nil && !apierrors.IsAlreadyExists(err) {
				return err
			}
		case err != nil:
			return err
		case got.RoleRef != w.RoleRef:
			// roleRef 不可改：删掉重建。
			if err := r.Delete(ctx, &got); client.IgnoreNotFound(err) != nil {
				return err
			}
			if err := r.Create(ctx, w); err != nil {
				return err
			}
		case !slices.Equal(got.Subjects, w.Subjects):
			got.Subjects = w.Subjects
			if err := r.Update(ctx, &got); err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteEnvironments 删除本项目建的、不在 keep 里的环境命名空间，返回仍存在的个数。keep 为 nil 时
// 全部删除。
func (r *ProjectReconciler) deleteEnvironments(ctx context.Context, p *tenantv1alpha1.Project, keep map[string]bool) (int, error) {
	ws := strings.TrimPrefix(p.Namespace, tenantv1alpha1.WorkspaceNamespacePrefix)
	var list corev1.NamespaceList
	if err := r.List(ctx, &list, client.MatchingLabels{
		tenantv1alpha1.LabelProjectEnvironment: "true",
		tenantv1alpha1.LabelWorkspace:          ws,
		tenantv1alpha1.LabelProject:            p.Name,
	}); err != nil {
		return 0, err
	}
	remaining := 0
	for i := range list.Items {
		ns := &list.Items[i]
		if ns.Annotations[tenantv1alpha1.AnnotationProjectUID] != string(p.UID) || keep[ns.Name] {
			continue
		}
		remaining++
		if ns.DeletionTimestamp == nil {
			logf.FromContext(ctx).Info("deleting environment namespace", "namespace", ns.Name)
			if err := r.Delete(ctx, ns); client.IgnoreNotFound(err) != nil {
				return remaining, err
			}
		}
	}
	return remaining, nil
}

func envStatusEqual(a, b []tenantv1alpha1.ProjectEnvironmentStatus) bool {
	return slices.Equal(a, b)
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *ProjectReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&tenantv1alpha1.Project{}).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(
			func(_ context.Context, o client.Object) []ctrl.Request {
				l := o.GetLabels()
				if l[tenantv1alpha1.LabelProjectEnvironment] != "true" || l[tenantv1alpha1.LabelProject] == "" {
					return nil
				}
				return []ctrl.Request{{NamespacedName: client.ObjectKey{
					Namespace: tenantv1alpha1.WorkspaceNamespace(l[tenantv1alpha1.LabelWorkspace]),
					Name:      l[tenantv1alpha1.LabelProject],
				}}}
			})).
		Named(ProjectControllerName).
		Complete(r)
}

// conflictRetryDelay 是写状态遇到资源版本冲突后重新调谐前的等待；冲突说明缓存稍旧，很快就会追上。
const conflictRetryDelay = 200 * time.Millisecond
