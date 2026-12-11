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

// Package cluster 放集群控制器：分配不可变集群 ID、建立集群命名空间及其中的对象、状态汇总、
// ClusterReport 的 spec、ClusterProfile 投影与删除语义，以及 hub 注册为 Hub 类型的 Cluster。
//
// Enrollment 的核对与批准、中间 CA 的签发、按身份生成 hub 上的 ServiceAccount 与 RBAC 归注册控制器
// （RFC 0002 §4.2 第 8 步、§5.1 职责表），在 internal/controllers/registration，不在本包。
//
// 设计依据：总体设计 3.2（“集群注册与 ClusterProfile 投影”）、4.4；RFC 0002 §4.1（集群 ID）、
// §4.2 第 1 步、§5.4（agent 在 hub 上的权限）、§8.2（状态）、§8.3（与 Cluster API Cluster 的关系与
// 删除语义）、§8.4（ClusterProfile 投影）、§13.3（hub 注册为 Cluster）。
//
// 注册流程按自研薄 agent 写：验证 2 的结论是维持自研，不以 OCM 为内核（RFC 0002 §3、§6.2）。
//
// v0.3.0-alpha.1 只实现单集群模式（决定 R-2）：hub 注册为 Hub 类型的 Cluster、分配集群 ID、建集群
// 命名空间、探测 hub 自身写状态。纳管与自建集群的注册、ClusterReport、ClusterProfile 投影与删除语义
// 随多集群实现补上。
package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// ControllerName 是本控制器在 Manager 里的名字，也用于日志与指标。
const ControllerName = "cluster"

// NamespacePrefix 是每个平台 Cluster 的专属命名空间前缀：matr-cluster-<名>。
const NamespacePrefix = "matr-cluster-"

// LabelCluster 标记集群命名空间，值是集群名。
const LabelCluster = "cluster.matrspace.com/name"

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
	// Prober 探测 hub 自身；为空时不写探测结果。
	Prober Prober
	// Now 供测试替换时钟。
	Now func() time.Time
}

// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusters,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch

// Reconcile 分配集群 ID、建集群命名空间，并为 Hub 类型写探测结果。
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var obj clusterv1alpha1.Cluster
	if err := r.Get(ctx, req.NamespacedName, &obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if obj.DeletionTimestamp != nil {
		// TODO(RFC 0002 §8.3)：删除语义（先清授权状态，再放行同名）随多集群实现补上。
		return ctrl.Result{}, nil
	}

	// RFC 0002 §4.1：集群 ID 由平台分配，写入后不可变（CRD 校验）。
	if obj.Spec.ClusterID == "" {
		obj.Spec.ClusterID = NewClusterID()
		if err := r.Update(ctx, &obj); err != nil {
			return ctrl.Result{}, err
		}
		log.Info("assigned cluster ID", "cluster", obj.Name, "clusterID", obj.Spec.ClusterID)
	}

	if err := r.ensureNamespace(ctx, &obj); err != nil {
		return ctrl.Result{}, err
	}

	before := obj.Status.DeepCopy()
	obj.Status.ObservedGeneration = obj.Generation
	requeue := ctrl.Result{}
	switch {
	case obj.Spec.Type != clusterv1alpha1.ClusterTypeHub:
		meta.SetStatusCondition(&obj.Status.Conditions, metav1.Condition{
			Type: clusterv1alpha1.ClusterReady, Status: metav1.ConditionFalse, Reason: "NotSupported",
			Message:            "only the Hub cluster is supported in v0.3.0-alpha.1; member cluster registration comes with the agent tunnel",
			ObservedGeneration: obj.Generation,
		})
	case r.Prober != nil:
		requeue = ctrl.Result{RequeueAfter: ProbeInterval}
		r.applyProbe(ctx, &obj)
	}
	if !statusEqual(before, &obj.Status) {
		if err := r.Status().Update(ctx, &obj); err != nil {
			if apierrors.IsConflict(err) {
				return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
			}
			return ctrl.Result{}, err
		}
	}
	return requeue, nil
}

func (r *ClusterReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *ClusterReconciler) applyProbe(ctx context.Context, obj *clusterv1alpha1.Cluster) {
	p, err := r.Prober.Probe(ctx)
	t := metav1.NewTime(r.now().Truncate(time.Second))
	obj.Status.LastProbeTime = &t
	if err != nil {
		meta.SetStatusCondition(&obj.Status.Conditions, metav1.Condition{
			Type: clusterv1alpha1.ClusterReady, Status: metav1.ConditionFalse, Reason: "ProbeFailed",
			Message: err.Error(), ObservedGeneration: obj.Generation,
		})
		return
	}
	obj.Status.KubernetesVersion = p.Version
	obj.Status.NodeCount = p.Nodes
	obj.Status.ReadyNodeCount = p.Ready
	ready := metav1.Condition{
		Type: clusterv1alpha1.ClusterReady, Status: metav1.ConditionTrue, Reason: "Probed",
		Message: fmt.Sprintf("%d/%d nodes ready", p.Ready, p.Nodes), ObservedGeneration: obj.Generation,
	}
	if p.Ready == 0 {
		ready.Status, ready.Reason = metav1.ConditionFalse, "NoReadyNodes"
	}
	meta.SetStatusCondition(&obj.Status.Conditions, ready)
	// 受限 impersonation 自 1.36 起 Beta、默认开启（总体设计术语表）。v0.3.0-alpha.1 只按版本判断，
	// 不做 RFC 0001 §9.3 的能力探测，也不切换到 (h1)。
	imp := metav1.Condition{
		Type: clusterv1alpha1.ClusterImpersonationReady, Status: metav1.ConditionTrue,
		Reason: "VersionSupportsConstrainedImpersonation", ObservedGeneration: obj.Generation,
		Message: "constrained impersonation is enabled by default since Kubernetes 1.36",
	}
	if !p.MinorOkay {
		imp.Status, imp.Reason = metav1.ConditionFalse, "VersionTooOld"
		imp.Message = "Kubernetes " + p.Version + " is older than 1.36; the gateway cannot proxy requests (RFC 0001 §9.3)"
	}
	meta.SetStatusCondition(&obj.Status.Conditions, imp)
}

func statusEqual(a, b *clusterv1alpha1.ClusterStatus) bool {
	if a.ObservedGeneration != b.ObservedGeneration || a.KubernetesVersion != b.KubernetesVersion ||
		a.NodeCount != b.NodeCount || a.ReadyNodeCount != b.ReadyNodeCount || len(a.Conditions) != len(b.Conditions) {
		return false
	}
	for _, c := range b.Conditions {
		old := meta.FindStatusCondition(a.Conditions, c.Type)
		if old == nil || old.Status != c.Status || old.Reason != c.Reason || old.Message != c.Message {
			return false
		}
	}
	// 只有探测时间变了：每 5 分钟写一次，免得每 30 秒都写 etcd。
	if a.LastProbeTime == nil || b.LastProbeTime == nil {
		return a.LastProbeTime == b.LastProbeTime
	}
	return b.LastProbeTime.Sub(a.LastProbeTime.Time) < 5*time.Minute
}

func (r *ClusterReconciler) ensureNamespace(ctx context.Context, obj *clusterv1alpha1.Cluster) error {
	name := NamespacePrefix + obj.Name
	var ns corev1.Namespace
	err := r.Get(ctx, client.ObjectKey{Name: name}, &ns)
	if apierrors.IsNotFound(err) {
		ns = corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{LabelCluster: obj.Name, "app.kubernetes.io/managed-by": "matrspace"},
		}}
		return client.IgnoreAlreadyExists(r.Create(ctx, &ns))
	}
	return err
}

// NewClusterID 返回一个新的集群 ID：c- 加 12 位十六进制随机数。
func NewClusterID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return "c-" + hex.EncodeToString(b[:])
}

// SetupWithManager 把本控制器注册到 Manager。
func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&clusterv1alpha1.Cluster{}).
		Named(ControllerName).
		Complete(r)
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
	log := logf.FromContext(ctx).WithName("hub-registration")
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
