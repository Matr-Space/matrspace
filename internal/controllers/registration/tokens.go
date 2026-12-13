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

package registration

import (
	"context"
	"fmt"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
)

// 令牌的比对、消费与作废（RFC 0002 §4.2 第 2、7 步；多集群规格 MC-05“入网令牌”与第 2–4 步）。
//
// 令牌 Secret 是“这枚令牌还能不能用、被谁用了”的唯一凭据：它只有注册控制器能改（准入策略
// matr-registration-secrets），网关只能建。Enrollment 的 status 不能当凭据：网关对 enrollments/status 有写权限
// （写 firstSeenTime），失守的网关能伪造 status，却伪造不了令牌 Secret 上的消费记录。所以每次处理凭令牌的
// Enrollment，都重新读令牌 Secret（不经缓存）核对，不在 Enrollment 上缓存“令牌已通过”。

// denial 是一个拒绝：Enrollment 置 Denied，原因与说明写进 status。
type denial struct {
	reason, message string
}

func deny(reason, format string, args ...any) *denial {
	return &denial{reason: reason, message: fmt.Sprintf(format, args...)}
}

// tokenCheck 是核对通过的令牌。
type tokenCheck struct {
	secret *corev1.Secret
	record token.Record
	// consumedByMe 为真表示令牌已被本请求消费（重排或重试），不再核对有效期与新旧：消费发生在有效期之内，人工批准
	// 可能晚于令牌到期，令牌控制器在消费它的 Enrollment 完结之前不删它（TokenReconciler）。
	consumedByMe bool
}

// checkToken 核对 Enrollment e 用的令牌（e 在集群 c 的命名空间里）。顺序有讲究：先比哈希，比对失败计入令牌的
// 失败计数，不论令牌属于哪个集群、有没有被消费；哈希对上之后才核对种类、集群与消费状态，这些拒绝不计失败。
func (r *EnrollmentReconciler) checkToken(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, now time.Time) (*tokenCheck, *denial, error) {
	var s corev1.Secret
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Namespace: names.RegistrationNamespace, Name: token.SecretName(e.Spec.TokenID)}, &s); {
	case apierrors.IsNotFound(err):
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid,
			"the token does not exist: it expired, was superseded by a newer token, was invalidated, or was never issued"), nil
	case err != nil:
		return nil, nil, fmt.Errorf("get token secret: %w", err)
	}
	rec, err := token.RecordFromSecret(&s)
	if err != nil {
		logf.FromContext(ctx).Info("malformed token secret", "secret", s.Name, "error", err.Error())
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token record on the hub is malformed"), nil
	}
	if !token.EqualHash(e.Spec.TokenSecretHash, rec.SecretHash) {
		if err := r.recordFailure(ctx, &s); err != nil {
			return nil, nil, err
		}
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenMismatch, "the token secret does not match"), nil
	}
	if rec.Kind.EnrollmentType() != e.Spec.Type {
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid,
			"a %s token cannot be used for a %s request", rec.Kind, e.Spec.Type), nil
	}
	if rec.Cluster != c.Name || rec.ClusterUID != string(c.UID) || rec.ClusterID != c.Spec.ClusterID {
		// 令牌公开段里的集群名被改过，或令牌签给了同名的上一个 Cluster（决定 K-73）。
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenClusterMismatch,
			"the token was issued for another cluster"), nil
	}
	switch consumer := token.ConsumedBy(&s); {
	case consumer == e.Spec.RequestID:
		return &tokenCheck{secret: &s, record: rec, consumedByMe: true}, nil, nil
	case consumer != "":
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"the token has already been used by another request"), nil
	}
	if !now.Before(rec.ExpiresAt) {
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token expired at %s", rec.ExpiresAt.Format(time.RFC3339)), nil
	}
	// 计数注解写坏了按已满处理：它只由控制器写，写坏了说明有人动过它。
	failures, ferr := token.Failures(&s)
	if ferr != nil {
		failures = token.MaxFailures
	}
	if failures >= token.MaxFailures {
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token was invalidated after repeated mismatches"), nil
	}
	newer, err := r.newerToken(ctx, rec, &s)
	if err != nil {
		return nil, nil, err
	}
	if newer != "" {
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token was superseded by a newer %s token", rec.Kind), nil
	}
	return &tokenCheck{secret: &s, record: rec}, nil, nil
}

// newerToken 返回同一集群、同一种类里比 s 签发得晚的一枚令牌的 Secret 名；没有时为空。每个集群同一种令牌至多一个
// 有效，签发新的即作废旧的（RFC 0002 §4.2 第 2 步）。令牌控制器也会删掉旧的，但删除有延迟，这里不等它：消费之前
// 不经缓存列一遍，旧令牌在新令牌签出之后就用不了。
func (r *EnrollmentReconciler) newerToken(ctx context.Context, rec token.Record, s *corev1.Secret) (string, error) {
	var list corev1.SecretList
	if err := r.APIReader.List(ctx, &list, client.InNamespace(names.RegistrationNamespace),
		client.MatchingLabels{token.LabelCluster: rec.Cluster, token.LabelKind: string(rec.Kind)}); err != nil {
		return "", fmt.Errorf("list tokens of cluster %s: %w", rec.Cluster, err)
	}
	return newerPeer(rec, s, list.Items), nil
}

// newerPeer 在 peers 里找一枚与 rec 同集群（同 UID）、同种类而签发得更晚的令牌。读不出的 Secret 不算：它们本身
// 用不了，也不该挡住别的令牌。
func newerPeer(rec token.Record, s *corev1.Secret, peers []corev1.Secret) string {
	for i := range peers {
		p := &peers[i]
		if p.Name == s.Name || !token.IsTokenSecret(p) {
			continue
		}
		pr, err := token.RecordFromSecret(p)
		if err != nil || pr.Kind != rec.Kind || pr.Cluster != rec.Cluster || pr.ClusterUID != rec.ClusterUID {
			continue
		}
		if token.Newer(pr, p.CreationTimestamp, rec, s.CreationTimestamp) {
			return p.Name
		}
	}
	return ""
}

// consume 把令牌原子地标记为由请求 requestID 消费：更新带着读出时的 resourceVersion，并发的请求里只有一个写得进，
// 其余得到 Conflict，重排后读到别人的请求 ID，按 TokenAlreadyUsed 拒绝（RFC 0002 §4.2 第 7 步）。
func (r *EnrollmentReconciler) consume(ctx context.Context, s *corev1.Secret, requestID string) error {
	cp := s.DeepCopy()
	if cp.Annotations == nil {
		cp.Annotations = map[string]string{}
	}
	cp.Annotations[token.AnnotationConsumedBy] = requestID
	if err := r.Update(ctx, cp, client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("consume token %s: %w", s.Name, err)
	}
	return nil
}

// recordFailure 把令牌的失败计数加一（带 resourceVersion 前置条件）；未消费的令牌满 MaxFailures 次即删除
// （RFC 0002 §4.2 第 7 步）。已消费的令牌只计数：它本来就不会再被别的请求用，删掉反而会让正等批准的那个请求失去
// 凭据。计数注解写坏了按已满处理。
//
// 计数先于 Enrollment 置 Denied 写入：写 status 失败重排时会再计一次，宁多不少。
func (r *EnrollmentReconciler) recordFailure(ctx context.Context, s *corev1.Secret) error {
	n, err := token.Failures(s)
	if err != nil {
		n = token.MaxFailures - 1
	}
	n++
	if n >= token.MaxFailures && token.ConsumedBy(s) == "" {
		logf.FromContext(ctx).Info("token invalidated after repeated mismatches", "secret", s.Name, "failures", n)
		return deleteToken(ctx, r.Client, s)
	}
	cp := s.DeepCopy()
	if cp.Annotations == nil {
		cp.Annotations = map[string]string{}
	}
	cp.Annotations[token.AnnotationFailures] = strconv.Itoa(n)
	if err := r.Update(ctx, cp, client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("count token failure on %s: %w", s.Name, err)
	}
	return nil
}

// deleteToken 删除令牌 Secret，带 UID 与 resourceVersion 前置条件：读出之后令牌被消费或改过时删除失败（Conflict），
// 由调用方重排后重新判断，不会删掉一枚刚被合法消费的令牌。
func deleteToken(ctx context.Context, c client.Client, s *corev1.Secret) error {
	uid, rv := s.UID, s.ResourceVersion
	err := c.Delete(ctx, s, client.Preconditions{UID: &uid, ResourceVersion: &rv})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete token %s: %w", s.Name, err)
	}
	return nil
}

// TokenReconciler 回收 matr-registration 里的 join token 与恢复令牌（多集群规格 MC-05“TokenReconciler”）：
//
//   - 未消费的：到期、失败满 MaxFailures 次、被同一集群同一种类的新令牌取代、Cluster 已不存在（或同名重建）时删除；
//   - 已消费的：到期之后、且消费它的 Enrollment 已完结（Issued、Denied 或已回收）时删除。到期不立即删，是因为人工
//     批准可能晚于令牌到期，那个 Enrollment 每次处理都要重新读令牌核对消费记录。
//
// 主机令牌（ht-*）由主机注册控制器管，这里不碰。
type TokenReconciler struct {
	// Client 写令牌 Secret，并经 Manager 的缓存列 Enrollment。
	Client client.Client
	// Tokens 是只缓存 matr-registration 里令牌 Secret 的读者（setup.go 的命名空间缓存）。
	Tokens client.Reader
	// APIReader 不经缓存读 Cluster：判断“Cluster 不存在”时不能信可能滞后的缓存，否则会删掉一枚刚为新 Cluster
	// 签出的令牌。
	APIReader client.Reader
	// Now 返回当前时刻；为空时用 time.Now。
	Now func() time.Time
}

// TokenControllerName 是令牌控制器在 Manager 里的名字（日志与指标）。
const TokenControllerName = "registration-tokens"

// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusters,verbs=get;list;watch

// Reconcile 处理一枚令牌。删除带前置条件，令牌在读出之后被消费或改过时冲突，稍后重排重新判断。
func (r *TokenReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	res, err := r.reconcile(ctx, req)
	return retryConflicts(ctx, res, err)
}

func (r *TokenReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	var s corev1.Secret
	if err := r.Tokens.Get(ctx, req.NamespacedName, &s); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !token.IsTokenSecret(&s) || !s.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	rec, err := token.RecordFromSecret(&s)
	if err != nil {
		log.Info("deleting malformed token secret", "secret", s.Name, "error", err.Error())
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}

	if consumer := token.ConsumedBy(&s); consumer != "" {
		if now.Before(rec.ExpiresAt) {
			return ctrl.Result{RequeueAfter: rec.ExpiresAt.Sub(now)}, nil
		}
		pending, err := r.consumerPending(ctx, rec, consumer)
		if err != nil {
			return ctrl.Result{}, err
		}
		if pending {
			return ctrl.Result{RequeueAfter: consumerRecheck}, nil
		}
		log.V(1).Info("deleting expired consumed token", "secret", s.Name)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}

	if !now.Before(rec.ExpiresAt) {
		log.V(1).Info("deleting expired token", "secret", s.Name)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}
	if n, err := token.Failures(&s); err != nil || n >= token.MaxFailures {
		log.Info("deleting token after repeated mismatches", "secret", s.Name)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}

	var peers corev1.SecretList
	if err := r.Tokens.List(ctx, &peers, client.InNamespace(names.RegistrationNamespace),
		client.MatchingLabels{token.LabelCluster: rec.Cluster, token.LabelKind: string(rec.Kind)}); err != nil {
		return ctrl.Result{}, fmt.Errorf("list tokens of cluster %s: %w", rec.Cluster, err)
	}
	if newer := newerPeer(rec, &s, peers.Items); newer != "" {
		log.Info("deleting superseded token", "secret", s.Name, "newer", newer)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}
	// s 是这一组里最新的：签发新的即作废旧的，旧的未消费令牌在这里一并删除，不等它们各自的事件。
	for i := range peers.Items {
		p := &peers.Items[i]
		if p.Name == s.Name || !token.IsTokenSecret(p) || token.ConsumedBy(p) != "" {
			continue
		}
		if pr, err := token.RecordFromSecret(p); err == nil && pr.ClusterUID == rec.ClusterUID {
			log.Info("deleting superseded token", "secret", p.Name, "newer", s.Name)
			if err := deleteToken(ctx, r.Client, p); err != nil {
				return ctrl.Result{}, err
			}
		}
	}

	var c clusterv1alpha1.Cluster
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Name: rec.Cluster}, &c); {
	case apierrors.IsNotFound(err):
		log.Info("deleting token of a removed cluster", "secret", s.Name, "cluster", rec.Cluster)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	case err != nil:
		return ctrl.Result{}, fmt.Errorf("get cluster %s: %w", rec.Cluster, err)
	case string(c.UID) != rec.ClusterUID || !c.DeletionTimestamp.IsZero():
		log.Info("deleting token of a removed cluster", "secret", s.Name, "cluster", rec.Cluster)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}
	return ctrl.Result{RequeueAfter: rec.ExpiresAt.Sub(now)}, nil
}

// consumerPending 报告消费了令牌的那个 Enrollment 是否还没有完结。
func (r *TokenReconciler) consumerPending(ctx context.Context, rec token.Record, requestID string) (bool, error) {
	var list clusterv1alpha1.EnrollmentList
	if err := r.Client.List(ctx, &list, client.InNamespace(clusterv1alpha1.NamespaceName(rec.Cluster))); err != nil {
		return false, fmt.Errorf("list enrollments of cluster %s: %w", rec.Cluster, err)
	}
	for i := range list.Items {
		e := &list.Items[i]
		if e.Spec.TokenID == rec.ID && e.Spec.RequestID == requestID && !terminal(e) {
			return true, nil
		}
	}
	return false, nil
}
