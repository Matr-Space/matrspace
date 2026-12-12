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

// Package cluster 放集群控制器：分配不可变的集群 ID、按 ID 找冲突、建集群命名空间及其中的脚手架、汇总状态、
// 删除，以及 hub 注册为 Hub 类型的 Cluster、首次安装时建 hub 纪元。
//
// Enrollment 的核对与批准、agent 证书的签发、身份记录与公开 PKI 归注册控制器（RFC 0002 §4.2 第 8 步、§5.1 职责表），
// 在 internal/controllers/registration，不在本包；它要的几个判断由本包导出：AcceptsEnrollment、ScaffoldingReady、
// ClusterNameForNamespace。项目控制器放置新环境用 AllowsNewEnvironments。
//
// 设计依据：总体设计 3.2（“集群注册与 ClusterProfile 投影”）、4.4；RFC 0002 §4.1（集群 ID）、§4.2 第 1 步、
// §5.4（agent 在 hub 上的权限）、§5.5（对象数配额）、§8.2（状态）、§8.3（删除语义）、§12.1（hub 纪元）、§13.3
// （hub 注册为 Cluster）；v0.3.0 计划 P1.1（多集群规格 MC-04；决定 K-15、K-36、K-72、K-77）。
//
// 注册流程按自研薄 agent 写：验证 2 的结论是维持自研，不以 OCM 为内核（RFC 0002 §3、§6.2）。
//
// v0.3.0 不做的：接管（创建时带 clusterID，准入策略拒绝，v0.6）与 AdoptionBlocked；hub 恢复后的隔离
// （Quarantined，随恢复流程在 v0.6）；纳管集群删除时成员一侧的清理（按 Orphan 执行，决定 K-77）；ClusterProfile
// 投影；自建集群与 Cluster API Cluster 的关联（计划 P3.3，selfbuilt.go）。
package cluster

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// ControllerName 是本控制器在 Manager 里的名字，也用于日志与指标。
const ControllerName = "cluster"

// ProbeInterval 是探测 hub 的间隔。
const ProbeInterval = 30 * time.Second

// Probe 是一次探测的结果。
type Probe struct {
	Version   string
	Nodes     int32
	Ready     int32
	Minor     int
	MinorOkay bool
}

// Prober 探测 hub 自身。
type Prober interface {
	Probe(ctx context.Context) (Probe, error)
}

// ClusterReconciler 调谐 cluster.matrspace.com 的 Cluster。
type ClusterReconciler struct {
	client.Client
	// APIReader 是不经缓存的读者（mgr.GetAPIReader()）：读集群命名空间里的 Lease 与身份 Secret、列
	// matr-registration 里的令牌。matr-controller-manager 只在这些命名空间里有这几类的权限，经缓存读会起全集群的
	// informer。
	APIReader client.Reader
	// PlatformNamespace 是内核所在的命名空间：matr-controller-manager 与 matr-apiserver 的 ServiceAccount 在这里，
	// 脚手架里的 RoleBinding 绑定它们。
	PlatformNamespace string
	// Prober 探测 hub 自身；为空时不写探测结果。
	Prober Prober
	// Recorder 写 Warning 事件；为空时不写。
	Recorder events.EventRecorder
	// Now 供测试替换时钟。
	Now func() time.Time

	memo scaffoldMemo
}

// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusters,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusterreports;enrollments,verbs=get;list;watch
// +kubebuilder:rbac:groups=delivery.matrspace.com,resources=bundledeployments,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=rolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=bind,resourceNames=matr:agent;matr:gateway-token:agent;matr:controller-manager:cluster-ns
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
//
// 集群命名空间里的 Secret、ServiceAccount、ResourceQuota、Lease、BundleDeployment 的写与 Lease、Secret 的读经每个
// 命名空间里的 RoleBinding matr:controller-manager（chart 的 matr:controller-manager:cluster-ns），不在这里；
// matr-registration 里令牌的列出与删除经 chart 的 Role matr:controller-manager:registration。

// Reconcile 处理一个 Cluster：删除；加终结器与分配 ID；查 ID 冲突；建命名空间与脚手架；汇总状态。
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj clusterv1alpha1.Cluster
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if obj.DeletionTimestamp != nil {
		return r.reconcileDelete(ctx, &obj)
	}

	// Hub 不加终结器：它不能被删（准入策略），只随内核的卸载消失，卸载时控制器已经不在了。
	hub := obj.Spec.Type == clusterv1alpha1.ClusterTypeHub
	needFinalizer := !hub && !controllerutil.ContainsFinalizer(&obj, clusterv1alpha1.ClusterFinalizer)
	if needFinalizer || obj.Spec.ClusterID == "" {
		if needFinalizer {
			controllerutil.AddFinalizer(&obj, clusterv1alpha1.ClusterFinalizer)
		}
		assigned := obj.Spec.ClusterID == ""
		if assigned {
			// RFC 0002 §4.1：集群 ID 由平台分配，写入后不可变（CRD 校验）；从空写成非空只有本控制器能做（准入策略
			// matr-cluster-id）。用 Update 而不是补丁：并发写入时以资源版本冲突告终，不会覆盖别人的改动。
			id, err := NewClusterID()
			if err != nil {
				return ctrl.Result{}, err
			}
			obj.Spec.ClusterID = id
		}
		if err := r.Update(ctx, &obj); err != nil {
			if apierrors.IsConflict(err) {
				return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
			}
			return ctrl.Result{}, fmt.Errorf("add finalizer and cluster ID: %w", err)
		}
		if assigned {
			log.Info("assigned cluster ID", "cluster", obj.Name, "clusterID", obj.Spec.ClusterID)
		}
	}

	o := observation{now: r.now()}
	peers, err := clustersWithID(ctx, r.Client, obj.Spec.ClusterID)
	if err != nil {
		return ctrl.Result{}, err
	}
	o.conflictWith = slices.DeleteFunc(peers, func(n string) bool { return n == obj.Name })
	// 冲突时不再建或改脚手架（RFC 0002 §4.1）：两个 Cluster 都不能拿这个 ID 去签证书或连隧道，直到冲突消除。
	if len(o.conflictWith) == 0 {
		ns, residual, err := r.ensureNamespace(ctx, &obj)
		if err != nil {
			return ctrl.Result{}, err
		}
		o.residual = residual
		if ns != nil {
			if err := r.ensureScaffold(ctx, &obj, ns); err != nil {
				return ctrl.Result{}, err
			}
			if err := r.observe(ctx, &obj, ns.Name, &o); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	if hub && r.Prober != nil {
		p, err := r.Prober.Probe(ctx)
		o.probe = &hubProbe{result: p, err: err}
	}

	before := obj.Status.DeepCopy()
	warnings := applyStatus(&obj, o)
	if !statusEqual(before, &obj.Status) {
		if err := r.Status().Update(ctx, &obj); err != nil {
			if apierrors.IsConflict(err) {
				return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
			}
			return ctrl.Result{}, fmt.Errorf("update status: %w", err)
		}
		// 写成功了才写事件：写失败时下次重排还会看到同一个变化。
		for _, w := range warnings {
			r.warn(&obj, w)
		}
	}
	if hub {
		return ctrl.Result{RequeueAfter: ProbeInterval}, nil
	}
	return ctrl.Result{RequeueAfter: StatusInterval}, nil
}

// observe 读汇总状态要的对象：心跳 Lease、身份 Secret 里的签发记录、ClusterReport 与待批准的 Enrollment。
func (r *ClusterReconciler) observe(ctx context.Context, c *clusterv1alpha1.Cluster, namespace string, o *observation) error {
	var report clusterv1alpha1.ClusterReport
	switch err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: clusterv1alpha1.ReportName}, &report); {
	case err == nil:
		o.report = &report
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("get cluster report: %w", err)
	}
	if c.Spec.Type == clusterv1alpha1.ClusterTypeHub {
		return nil
	}

	var lease coordinationv1.Lease
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: clusterv1alpha1.HeartbeatLeaseName}, &lease); {
	case err == nil:
		o.lease = &lease
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("get heartbeat lease: %w", err)
	}

	var sec corev1.Secret
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: clusterv1alpha1.AgentIdentitySecret}, &sec); {
	case err == nil:
		o.records, o.recordsErr = parseIdentityRecords(sec.Data[IdentityRecordsKey])
	case apierrors.IsNotFound(err):
		o.recordsErr = errNoIdentitySecret
	default:
		return fmt.Errorf("get identity secret: %w", err)
	}

	var enrollments clusterv1alpha1.EnrollmentList
	if err := r.List(ctx, &enrollments, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list enrollments: %w", err)
	}
	o.awaitingApproval = slices.ContainsFunc(enrollments.Items, func(e clusterv1alpha1.Enrollment) bool {
		return e.DeletionTimestamp == nil && e.Status.Phase == clusterv1alpha1.EnrollmentPhaseAwaitingApproval
	})
	return nil
}

func (r *ClusterReconciler) warn(c *clusterv1alpha1.Cluster, w warning) {
	if r.Recorder == nil {
		return
	}
	r.Recorder.Eventf(c, nil, corev1.EventTypeWarning, w.reason, "Reconcile", "%s", w.message)
}

func (r *ClusterReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// SetupWithManager 把本控制器注册到 Manager：建 spec.clusterID 索引；除 Cluster 本身外，声明同一 ID 的 Cluster、
// 集群命名空间、ClusterReport 与 Enrollment 的变化也触发调谐。
func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &clusterv1alpha1.Cluster{}, IndexClusterID, IndexClusterIDFunc); err != nil {
		return fmt.Errorf("index %s: %w", IndexClusterID, err)
	}
	if r.PlatformNamespace == "" {
		r.PlatformNamespace = names.PlatformNamespace
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&clusterv1alpha1.Cluster{}).
		Watches(&clusterv1alpha1.Cluster{}, handler.EnqueueRequestsFromMapFunc(r.sameIDPeers)).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(namespaceToCluster)).
		Watches(&clusterv1alpha1.ClusterReport{}, handler.EnqueueRequestsFromMapFunc(namespaceToCluster)).
		Watches(&clusterv1alpha1.Enrollment{}, handler.EnqueueRequestsFromMapFunc(namespaceToCluster)).
		Named(ControllerName).
		Complete(r)
}

// sameIDPeers 把一个 Cluster 的变化（含删除）映射到声明同一 ID 的其他 Cluster：冲突出现或消除时双方都要重算。
func (r *ClusterReconciler) sameIDPeers(ctx context.Context, o client.Object) []reconcile.Request {
	c, ok := o.(*clusterv1alpha1.Cluster)
	if !ok || c.Spec.ClusterID == "" {
		return nil
	}
	peers, err := clustersWithID(ctx, r.Client, c.Spec.ClusterID)
	if err != nil {
		logf.FromContext(ctx).Error(err, "list clusters with the same ID", "clusterID", c.Spec.ClusterID)
		return nil
	}
	var out []reconcile.Request
	for _, p := range peers {
		if p != c.Name {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKey{Name: p}})
		}
	}
	return out
}

// namespaceToCluster 把集群命名空间与其中的对象映射到 Cluster：命名空间名 matr-cluster-<名>，对象的命名空间同此。
func namespaceToCluster(_ context.Context, o client.Object) []reconcile.Request {
	ns := o.GetNamespace()
	if _, isNamespace := o.(*corev1.Namespace); isNamespace {
		ns = o.GetName()
	}
	name, ok := ClusterNameForNamespace(ns)
	if !ok {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: name}}}
}

// LocalProber 经 discovery 与节点列表探测 controller-manager 所在的集群（即 hub）。
type LocalProber struct {
	Discovery discovery.DiscoveryInterface
	Reader    client.Reader
}

// Probe 实现 Prober。
func (p *LocalProber) Probe(ctx context.Context) (Probe, error) {
	v, err := p.Discovery.ServerVersion()
	if err != nil {
		return Probe{}, fmt.Errorf("get server version: %w", err)
	}
	var nodes corev1.NodeList
	if err := p.Reader.List(ctx, &nodes); err != nil {
		return Probe{}, fmt.Errorf("list nodes: %w", err)
	}
	out := Probe{Version: v.GitVersion, Nodes: int32(len(nodes.Items))}
	for _, n := range nodes.Items {
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
				out.Ready++
			}
		}
	}
	major, _ := strconv.Atoi(v.Major)
	minor, _ := strconv.Atoi(strings.TrimRight(v.Minor, "+"))
	out.Minor = minor
	out.MinorOkay = major > 1 || major == 1 && minor >= 36
	return out, nil
}

// HubRegistration 在 controller-manager 启动时确保 hub 自身注册为 Hub 类型的 Cluster（RFC 0002 §13.3）。
type HubRegistration struct {
	Client client.Client
	// Name 是 hub 的平台 Cluster 名；为空时不注册。
	Name string
	// ImpersonationMode 是首次创建时写入的 spec.impersonation.mode 初值（RFC 0001 §9.3，决定 H-7）。
	ImpersonationMode clusterv1alpha1.ImpersonationMode
}

// Start 实现 manager.Runnable：创建（已有时不改）hub 的平台 Cluster 后返回。
func (h *HubRegistration) Start(ctx context.Context) error {
	if h.Name == "" {
		return nil
	}
	log := logf.FromContext(ctx).WithName(HubRegistrationName)
	mode := h.ImpersonationMode
	if mode == "" {
		mode = clusterv1alpha1.ImpersonationConstrained
	}
	for {
		var c clusterv1alpha1.Cluster
		err := h.Client.Get(ctx, client.ObjectKey{Name: h.Name}, &c)
		if err == nil {
			return nil
		}
		if apierrors.IsNotFound(err) {
			c = clusterv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: h.Name},
				Spec: clusterv1alpha1.ClusterSpec{
					Type:          clusterv1alpha1.ClusterTypeHub,
					DisplayName:   "hub",
					Description:   "The hub itself (single-cluster mode).",
					Impersonation: &clusterv1alpha1.ImpersonationSpec{Mode: mode},
				},
			}
			if err = h.Client.Create(ctx, &c); err == nil || apierrors.IsAlreadyExists(err) {
				log.Info("registered the hub as a platform Cluster", "name", h.Name)
				return nil
			}
		}
		log.Error(err, "register the hub cluster; retrying")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
	}
}

// NeedLeaderElection 实现 manager.LeaderElectionRunnable：只在选主成功的副本上注册。
func (h *HubRegistration) NeedLeaderElection() bool { return true }

// conflictRetryDelay 是写状态遇到资源版本冲突后重新调谐前的等待；冲突说明缓存稍旧，很快就会追上。
const conflictRetryDelay = 200 * time.Millisecond
