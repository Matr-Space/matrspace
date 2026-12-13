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

package cluster

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 集群命名空间与其中的脚手架（多集群规格 MC-04 第 4、5 步；决定 K-15、K-36）。
//
// 全部对象带 app.kubernetes.io/managed-by=matrspace 与 cluster.matrspace.com/id。RoleBinding、ServiceAccount 与
// ResourceQuota 以 server-side apply 写（字段管理者 FieldManager），形状随版本变化时下次调谐就改过来；身份 Secret、
// 心跳 Lease 与 ClusterReport 只在不存在时建：它们的内容分别归注册控制器与 agent。
//
// 先建 RoleBinding matr:controller-manager：matr-controller-manager 在集群命名空间里的写权限全靠它（RBAC 只给了
// 集群级的 rolebindings 与对三个脚手架角色的 bind），所以它之后的对象才建得出来。ResourceQuota 最后建：配额控制器
// 算出用量之前，配额管着的几类对象一律建不出来（kube-apiserver 的配额准入报 status unknown）。

// namespaceLabels 返回集群命名空间应有的标签。tenant.matrspace.com/scope=cluster 供租户的准入策略识别集群级
// 绑定的落点（租户规格 §3、准入 13.2）。
func namespaceLabels(c *clusterv1alpha1.Cluster) map[string]string {
	return map[string]string{
		clusterv1alpha1.LabelClusterName: c.Name,
		clusterv1alpha1.LabelClusterID:   c.Spec.ClusterID,
		LabelClusterType:                 string(c.Spec.Type),
		LabelManagedBy:                   ManagedByMatrSpace,
		LabelPodSecurityEnforce:          "restricted",
		names.LabelScope:                 string(names.LevelCluster),
	}
}

// objectLabels 返回脚手架对象的标签。
func objectLabels(c *clusterv1alpha1.Cluster) map[string]string {
	return map[string]string{LabelManagedBy: ManagedByMatrSpace, clusterv1alpha1.LabelClusterID: c.Spec.ClusterID}
}

// ensureNamespace 建立或认领 c 的命名空间。返回的 residual 非空时命名空间不能用：同名的命名空间属于别的集群
// （同名重建时旧的还没清完，RFC 0001 §10.2）、或不是平台建的、或正在删除。v0.3.0-alpha.1 建的命名空间只有名字
// 标签、没有 ID 标签，名字对得上就认领，补上其余标签。
func (r *ClusterReconciler) ensureNamespace(ctx context.Context, c *clusterv1alpha1.Cluster) (ns *corev1.Namespace, residual string, err error) {
	name := clusterNamespace(c)
	ns = &corev1.Namespace{}
	err = r.Get(ctx, client.ObjectKey{Name: name}, ns)
	if apierrors.IsNotFound(err) {
		ns = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: namespaceLabels(c)}}
		if err := r.Create(ctx, ns); err != nil {
			return nil, "", fmt.Errorf("create namespace %s: %w", name, err)
		}
		return ns, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("get namespace %s: %w", name, err)
	}
	if ns.DeletionTimestamp != nil {
		return nil, fmt.Sprintf("namespace %s is being deleted; it is recreated for this Cluster once it is gone", name), nil
	}
	id, hasID := ns.Labels[clusterv1alpha1.LabelClusterID]
	switch {
	case hasID && id == c.Spec.ClusterID:
	case !hasID && ns.Labels[clusterv1alpha1.LabelClusterName] == c.Name && ns.Labels[LabelManagedBy] == ManagedByMatrSpace:
		// v0.3.0-alpha.1 的命名空间：认领。
	case hasID:
		return nil, fmt.Sprintf("namespace %s belongs to cluster ID %s, left over from an earlier Cluster named %s; "+
			"this Cluster registers once it is deleted", name, id, c.Name), nil
	default:
		return nil, fmt.Sprintf("namespace %s was not created by MatrSpace; delete or rename it before this Cluster can register", name), nil
	}
	want := namespaceLabels(c)
	if hasAll(ns.Labels, want) {
		return ns, "", nil
	}
	patch := client.MergeFrom(ns.DeepCopy())
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	maps.Copy(ns.Labels, want)
	if err := r.Patch(ctx, ns, patch); err != nil {
		return nil, "", fmt.Errorf("label namespace %s: %w", name, err)
	}
	return ns, "", nil
}

func hasAll(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// scaffoldMemo 记下每个 Cluster 最近一次建好脚手架时的输入：输入没变、且不到 ScaffoldResync 时不再重写，免得每次
// 重排都对每个对象发一次 apply。命名空间的 UID 在输入里：命名空间被删了重建，脚手架就重建。只在内存里，进程
// 重启后第一次调谐照常全写一遍。
type scaffoldMemo struct {
	mu   sync.Mutex
	done map[types.UID]scaffoldInput
}

type scaffoldInput struct {
	namespace types.UID
	id        string
	typ       clusterv1alpha1.ClusterType
	at        time.Time
}

func (m *scaffoldMemo) fresh(c *clusterv1alpha1.Cluster, ns types.UID, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.done[c.UID]
	return ok && in.namespace == ns && in.id == c.Spec.ClusterID && in.typ == c.Spec.Type && now.Sub(in.at) < ScaffoldResync
}

func (m *scaffoldMemo) record(c *clusterv1alpha1.Cluster, ns types.UID, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done == nil {
		m.done = map[types.UID]scaffoldInput{}
	}
	m.done[c.UID] = scaffoldInput{namespace: ns, id: c.Spec.ClusterID, typ: c.Spec.Type, at: now}
}

func (m *scaffoldMemo) forget(uid types.UID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.done, uid)
}

// ensureScaffold 建集群命名空间里的脚手架。Hub 类型只建子集（决定 K-15）：RoleBinding matr:controller-manager、
// ServiceAccount matr-agent、RoleBinding matr:agent 与 matr:gateway-token:agent、Lease agent、ClusterReport report；
// 没有身份 Secret（hub 不签 agent 证书）与 ResourceQuota。
func (r *ClusterReconciler) ensureScaffold(ctx context.Context, c *clusterv1alpha1.Cluster, ns *corev1.Namespace) error {
	now := r.now()
	if r.memo.fresh(c, ns.UID, now) {
		return nil
	}
	hub := c.Spec.Type == clusterv1alpha1.ClusterTypeHub
	namespace := ns.Name
	labels := objectLabels(c)

	steps := []struct {
		what string
		do   func() error
	}{
		{"rolebinding " + ControllerManagerBinding, func() error {
			return r.applyRoleBinding(ctx, namespace, ControllerManagerBinding, names.RoleControllerManagerClusterNS, labels,
				r.PlatformNamespace, names.ServiceAccountControllerManager)
		}},
		{"serviceaccount " + clusterv1alpha1.AgentServiceAccount, func() error {
			sa := corev1ac.ServiceAccount(clusterv1alpha1.AgentServiceAccount, namespace).
				WithLabels(labels).WithAutomountServiceAccountToken(false)
			return r.Apply(ctx, sa, client.FieldOwner(FieldManager), client.ForceOwnership)
		}},
		{"secret " + clusterv1alpha1.AgentIdentitySecret, func() error {
			if hub {
				return nil
			}
			return r.createIfAbsent(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.AgentIdentitySecret, Namespace: namespace, Labels: labels},
				Type:       IdentitySecretType,
				Data:       map[string][]byte{IdentityRecordsKey: []byte("[]")},
			})
		}},
		{"rolebinding " + names.RoleAgent, func() error {
			return r.applyRoleBinding(ctx, namespace, names.RoleAgent, names.RoleAgent, labels, namespace, clusterv1alpha1.AgentServiceAccount)
		}},
		{"rolebinding " + names.RoleGatewayTokenAgent, func() error {
			return r.applyRoleBinding(ctx, namespace, names.RoleGatewayTokenAgent, names.RoleGatewayTokenAgent, labels,
				r.PlatformNamespace, names.ServiceAccountAPIServer)
		}},
		{"lease " + clusterv1alpha1.HeartbeatLeaseName, func() error {
			return r.createIfAbsent(ctx, &coordinationv1.Lease{
				ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.HeartbeatLeaseName, Namespace: namespace, Labels: labels},
				Spec: coordinationv1.LeaseSpec{
					HolderIdentity:       ptr.To(c.Spec.ClusterID),
					LeaseDurationSeconds: ptr.To[int32](HeartbeatLeaseDurationSeconds),
				},
			})
		}},
		{"clusterreport " + clusterv1alpha1.ReportName, func() error {
			return r.createIfAbsent(ctx, &clusterv1alpha1.ClusterReport{
				ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.ReportName, Namespace: namespace, Labels: labels},
			})
		}},
		{"resourcequota " + ResourceQuotaName, func() error {
			if hub {
				return nil
			}
			q := corev1ac.ResourceQuota(ResourceQuotaName, namespace).WithLabels(labels).
				WithSpec(corev1ac.ResourceQuotaSpec().WithHard(objectQuota()))
			return r.Apply(ctx, q, client.FieldOwner(FieldManager), client.ForceOwnership)
		}},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			return fmt.Errorf("scaffold %s/%s: %w", namespace, s.what, err)
		}
	}
	r.memo.record(c, ns.UID, now)
	return nil
}

// objectQuota 是集群命名空间的对象数上限（RFC 0002 §5.5；数值待压测）。Enrollment 的上限取 API 包里的
// MaxEnrollmentsPerCluster：注册控制器与网关按同一个数给续期留余量（clusterv1alpha1.RenewalReservedEnrollments），
// 注册控制器的 envtest 也按它核对“不认识的请求塞不满续期的位置”。
func objectQuota() corev1.ResourceList {
	return corev1.ResourceList{
		"count/bundledeployments.delivery.matrspace.com": resource.MustParse("300"),
		corev1.ResourceConfigMaps:                        resource.MustParse("2000"),
		corev1.ResourceSecrets:                           resource.MustParse("250"),
		EnrollmentQuotaResource:                          *resource.NewQuantity(clusterv1alpha1.MaxEnrollmentsPerCluster, resource.DecimalSI),
		"count/leases.coordination.k8s.io":               resource.MustParse("2"),
	}
}

func (r *ClusterReconciler) applyRoleBinding(ctx context.Context, namespace, name, clusterRole string, labels map[string]string,
	saNamespace, saName string) error {
	rb := rbacv1ac.RoleBinding(name, namespace).WithLabels(labels).
		WithRoleRef(rbacv1ac.RoleRef().WithAPIGroup(rbacv1.GroupName).WithKind("ClusterRole").WithName(clusterRole)).
		WithSubjects(rbacv1ac.Subject().WithKind(rbacv1.ServiceAccountKind).WithNamespace(saNamespace).WithName(saName))
	return r.Apply(ctx, rb, client.FieldOwner(FieldManager), client.ForceOwnership)
}

func (r *ClusterReconciler) createIfAbsent(ctx context.Context, obj client.Object) error {
	return client.IgnoreAlreadyExists(r.Create(ctx, obj, client.FieldOwner(FieldManager)))
}

// --- 给注册控制器（计划 P1.1 的另一半）与网关用的小接口 ---

// ClusterNameForNamespace 由集群命名空间名 matr-cluster-<名> 取出集群名；不是集群命名空间时返回 false。
func ClusterNameForNamespace(namespace string) (string, bool) {
	name, ok := strings.CutPrefix(namespace, clusterv1alpha1.NamespacePrefix)
	if !ok || name == "" {
		return "", false
	}
	return name, true
}

// AcceptsEnrollment 报告 c 现在能否受理入网与续期（只看 Cluster 对象本身）：删除中、Hub 类型、还没有集群 ID、
// 集群 ID 与别的 Cluster 冲突时不受理，第二个返回值是原因。注册控制器在签发前调用它，网关在认证机器证书时可以用
// 同一判断（RFC 0002 §4.1、§4.5、§8.3）。
func AcceptsEnrollment(c *clusterv1alpha1.Cluster) (bool, string) {
	switch {
	case c.DeletionTimestamp != nil:
		return false, "the Cluster is being deleted"
	case c.Spec.Type == clusterv1alpha1.ClusterTypeHub:
		return false, "the Hub cluster has no remote agent"
	case c.Spec.ClusterID == "":
		return false, "the Cluster has no clusterID yet"
	}
	for _, cond := range c.Status.Conditions {
		if cond.Type == clusterv1alpha1.ClusterIDConflict && cond.Status == metav1.ConditionTrue {
			return false, "another Cluster declares the same clusterID"
		}
	}
	return true, ""
}

// ScaffoldingReady 报告 c 的集群命名空间与脚手架是否已经建好：命名空间存在、不在删除、ID 标签等于
// c.Spec.ClusterID，并且 RoleBinding matr:controller-manager、matr:agent、matr:gateway-token:agent、
// ServiceAccount matr-agent、Lease agent、ClusterReport report 都在；非 Hub 类型另要身份 Secret。注册控制器在
// 写身份记录之前调用它；没好时第二个返回值说明缺什么。
//
// 只给 matr-controller-manager 里的控制器用：它要读 Namespace、RoleBinding、ServiceAccount、Lease 与 Secret，网关
// （matr-apiserver）的 RBAC 只有 cluster.matrspace.com 的读与为 matr-agent 取令牌，调用它会在第一次读时被拒。网关
// 要这个信号时，应由集群控制器写到 Cluster 的 status 上（例如一个条件）供它读，不为此放宽网关的 RBAC。
//
// r 读 Secret、ServiceAccount 与 Lease，要用不经缓存的读者（mgr.GetAPIReader()）：matr-controller-manager 只在集群
// 命名空间里有这几类的读权限，经缓存读会起一个全集群的 informer。
func ScaffoldingReady(ctx context.Context, r client.Reader, c *clusterv1alpha1.Cluster) (bool, string, error) {
	if c.Spec.ClusterID == "" {
		return false, "the Cluster has no clusterID yet", nil
	}
	namespace := clusterNamespace(c)
	var ns corev1.Namespace
	switch err := r.Get(ctx, client.ObjectKey{Name: namespace}, &ns); {
	case apierrors.IsNotFound(err):
		return false, "namespace " + namespace + " does not exist", nil
	case err != nil:
		return false, "", err
	case ns.DeletionTimestamp != nil:
		return false, "namespace " + namespace + " is being deleted", nil
	case ns.Labels[clusterv1alpha1.LabelClusterID] != c.Spec.ClusterID:
		return false, "namespace " + namespace + " does not carry this Cluster's ID", nil
	}
	type item struct {
		kind string
		obj  client.Object
	}
	want := []item{
		{"rolebinding", &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: ControllerManagerBinding}}},
		{"rolebinding", &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: names.RoleAgent}}},
		{"rolebinding", &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: names.RoleGatewayTokenAgent}}},
		{"serviceaccount", &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.AgentServiceAccount}}},
		{"lease", &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.HeartbeatLeaseName}}},
		{"clusterreport", &clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.ReportName}}},
	}
	if c.Spec.Type != clusterv1alpha1.ClusterTypeHub {
		want = append(want, item{"secret", &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.AgentIdentitySecret}}})
	}
	for _, w := range want {
		key := client.ObjectKey{Namespace: namespace, Name: w.obj.GetName()}
		switch err := r.Get(ctx, key, w.obj); {
		case apierrors.IsNotFound(err):
			return false, fmt.Sprintf("%s %s/%s does not exist", w.kind, namespace, key.Name), nil
		case err != nil:
			return false, "", err
		}
	}
	return true, "", nil
}
