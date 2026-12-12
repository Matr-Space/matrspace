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
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
)

// 删除（多集群规格 MC-04“删除”；RFC 0002 §8.3 平台一侧的不变量；决定 K-77）。v0.3.0 不做成员一侧的清理：
// deletionPolicy 一律按 Orphan 执行，并在条件消息里写明。顺序：
//
//  1. status 写 phase=Deleting。网关见到删除时间戳即拒绝这个 ID 的证书并断开（MC-06），内容控制器不再下发（不变量 1）。
//  2. 去掉集群命名空间里全部 BundleDeployment 上 agent 的终结器：agent 不会再来清理，留着它命名空间删不掉。
//  3. 删 matr-registration 里这个集群的 join 令牌与恢复令牌。
//  4. 删集群命名空间（不变量 2：hub 身份、身份 Secret、BundleDeployment 与内容、集群级角色绑定随之消失）。
//  5. 等命名空间消失，再去掉 Cluster 上的终结器，同名的 Cluster 才能重建（同名重建得到新的集群 ID）。
//
// 每次删除完成打一条结构化日志 event=ClusterDeleted（不变量 4 的“hub 之外的审计输出”归 A 线，先以日志代替）。

// orphanMessage 是删除中 Ready 条件的消息。
func orphanMessage(c *clusterv1alpha1.Cluster) string {
	const tail = "uninstall the agent from the member cluster with helm uninstall or kubectl delete -f"
	if c.Spec.Type != clusterv1alpha1.ClusterTypeManaged || c.Spec.DeletionPolicy == clusterv1alpha1.DeletionPolicyOrphan {
		return "the Cluster is being deleted; content on the member cluster is kept; " + tail
	}
	return "the Cluster is being deleted; deletionPolicy Cleanup runs as Orphan in v0.3.0 (member-side cleanup ships in v0.6); " + tail
}

func (r *ClusterReconciler) reconcileDelete(ctx context.Context, c *clusterv1alpha1.Cluster) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(c, clusterv1alpha1.ClusterFinalizer) {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)

	prev := c.Status.DeepCopy()
	c.Status.ObservedGeneration = c.Generation
	s := conditionSetter{conds: &c.Status.Conditions, gen: c.Generation, now: metav1.NewTime(r.now().Truncate(time.Second))}
	s.set(clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonDeleting, orphanMessage(c))
	c.Status.Phase = clusterv1alpha1.ClusterPhaseDeleting
	if !statusEqual(prev, &c.Status) {
		if err := r.Status().Update(ctx, c); err != nil {
			if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
				return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
			}
			return ctrl.Result{}, fmt.Errorf("write deleting status: %w", err)
		}
	}

	name := clusterNamespace(c)
	var ns corev1.Namespace
	owned := false
	switch err := r.Get(ctx, client.ObjectKey{Name: name}, &ns); {
	case apierrors.IsNotFound(err):
	case err != nil:
		return ctrl.Result{}, fmt.Errorf("get namespace %s: %w", name, err)
	default:
		// 别的集群留下的同名命名空间不是本 Cluster 的，不碰。
		owned = ownsNamespace(c, &ns)
	}
	if owned {
		if err := r.releaseBundleDeployments(ctx, name); err != nil {
			return ctrl.Result{}, err
		}
	}
	if err := r.deleteTokens(ctx, c); err != nil {
		return ctrl.Result{}, err
	}
	if owned {
		if ns.DeletionTimestamp == nil {
			if err := r.Delete(ctx, &ns, client.Preconditions{UID: &ns.UID},
				client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
				return ctrl.Result{}, fmt.Errorf("delete namespace %s: %w", name, err)
			}
		}
		// 命名空间删完之前反复去掉终结器：删除过程中仍可能有 BundleDeployment 带着终结器出现。
		return ctrl.Result{RequeueAfter: deletionPoll}, nil
	}

	patch := client.MergeFromWithOptions(c.DeepCopy(), client.MergeFromWithOptimisticLock{})
	controllerutil.RemoveFinalizer(c, clusterv1alpha1.ClusterFinalizer)
	if err := r.Patch(ctx, c, patch); err != nil {
		if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
			return ctrl.Result{RequeueAfter: conflictRetryDelay}, nil
		}
		return ctrl.Result{}, fmt.Errorf("remove finalizer: %w", err)
	}
	r.memo.forget(c.UID)
	log.Info("cluster deleted", "event", "ClusterDeleted", "clusterID", c.Spec.ClusterID, "name", c.Name,
		"uid", string(c.UID), "deletionPolicy", string(c.Spec.DeletionPolicy))
	return ctrl.Result{}, nil
}

// ownsNamespace 报告 ns 是不是 c 的命名空间：ID 标签等于 c 的集群 ID，或是 v0.3.0-alpha.1 建的（没有 ID 标签、
// 名字标签对得上、由平台建）。
func ownsNamespace(c *clusterv1alpha1.Cluster, ns *corev1.Namespace) bool {
	id, hasID := ns.Labels[clusterv1alpha1.LabelClusterID]
	if hasID {
		return c.Spec.ClusterID != "" && id == c.Spec.ClusterID
	}
	return ns.Labels[clusterv1alpha1.LabelClusterName] == c.Name && ns.Labels[LabelManagedBy] == ManagedByMatrSpace
}

// releaseBundleDeployments 去掉命名空间里全部 BundleDeployment 上 agent 的终结器，只去这一个，别的终结器不动。
// 带乐观锁：别的写入者同时改了终结器时重读再来。
func (r *ClusterReconciler) releaseBundleDeployments(ctx context.Context, namespace string) error {
	var list deliveryv1alpha1.BundleDeploymentList
	if err := r.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list bundle deployments in %s: %w", namespace, err)
	}
	for i := range list.Items {
		bd := &list.Items[i]
		if !slices.Contains(bd.Finalizers, deliveryv1alpha1.AgentCleanupFinalizer) {
			continue
		}
		patch := client.MergeFromWithOptions(bd.DeepCopy(), client.MergeFromWithOptimisticLock{})
		controllerutil.RemoveFinalizer(bd, deliveryv1alpha1.AgentCleanupFinalizer)
		if err := r.Patch(ctx, bd, patch); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("remove finalizer from bundle deployment %s/%s: %w", namespace, bd.Name, err)
		}
	}
	return nil
}

// deleteTokens 删掉 c 的 join 令牌与恢复令牌。经不缓存的读者列出：matr-controller-manager 只在 matr-registration
// 里有 Secret 的权限，经缓存列会起一个全集群的 informer。
func (r *ClusterReconciler) deleteTokens(ctx context.Context, c *clusterv1alpha1.Cluster) error {
	var list corev1.SecretList
	if err := r.APIReader.List(ctx, &list, client.InNamespace(TokenNamespace),
		client.MatchingLabels{clusterv1alpha1.LabelClusterName: c.Name}); err != nil {
		return fmt.Errorf("list tokens of cluster %s: %w", c.Name, err)
	}
	for i := range list.Items {
		sec := &list.Items[i]
		if err := r.Delete(ctx, sec, client.Preconditions{UID: &sec.UID}); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("delete token %s/%s: %w", sec.Namespace, sec.Name, err)
		}
	}
	return nil
}
