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
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/recorder"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/registration/token"
)

// ControllerName 是 Enrollment 控制器在 Manager 与登记表里的名字，也用于日志与指标。
const ControllerName = "registration-enrollment"

// KubeSystemUIDReader 经连接 (1)（hub 上保存的自建集群管理员 kubeconfig）读新集群 kube-system 命名空间的 UID，
// 自动批准自建集群的入网请求之前与上报的值核对（RFC 0002 §4.2“自建集群”；多集群规格 MC-14）。由计划 P3.3 的
// 自建集群实现提供，经 RegisterKubeSystemUIDSource 登记；没有登记时自建集群的请求停在 AwaitingApproval。
type KubeSystemUIDReader interface {
	KubeSystemUID(ctx context.Context, c *clusterv1alpha1.Cluster) (string, error)
}

// EnrollmentReconciler 处理集群命名空间里 agent 的 Enrollment：Initial（join token）、Recovery（恢复令牌）与
// Renewal（持有证明），核对、批准、签发，并维护身份 Secret 里的签发记录（RFC 0002 §4.2 第 7–9 步、§4.4、§4.6
// 路径二；多集群规格 MC-05）。主机的 Enrollment（spec.subject.kind: Host）不在这里处理（计划 XK38 的主机注册
// 控制器），由 SetupWithManager 的谓词滤掉。
//
// 所有写都可以并发：令牌的消费与失败计数、身份 Secret、Enrollment 的 decision 与 status 都带 resourceVersion 前置
// 条件，冲突时重排重读，所以多个工作协程、甚至选主切换间隙里两个副本同时处理也只会签出一张证书被 agent 拿到
// （见 identity.syncIssued）。
type EnrollmentReconciler struct {
	client.Client
	// APIReader 不经缓存读令牌、身份与中间 CA 的 Secret（注册控制器没有这些命名空间的 list/watch，读的也必须是
	// 最新版本）。
	APIReader client.Reader
	// Recorder 写 Warning 事件；为空时不写。
	Recorder recorder.EventRecorder
	// AgentCertificateValidity 是平台级的 agent 证书有效期（7–90 天，默认 30 天）。
	AgentCertificateValidity time.Duration
	// KubeSystemUIDs 读自建集群的 kube-system UID；为空时自建集群不自动批准。
	KubeSystemUIDs KubeSystemUIDReader
	// MaxConcurrentReconciles 是并发的工作协程数；为 0 时取 controller-runtime 的默认值。
	MaxConcurrentReconciles int
	// UnauthenticatedDenialRetention 是没通过凭据核对就被拒的 Enrollment 的保留时长（见 retention）；为 0 时取
	// 常量 UnauthenticatedDenialRetention。只有测试改它。
	UnauthenticatedDenialRetention time.Duration
	// Now 返回当前时刻；为空时用 time.Now。
	Now func() time.Time
}

// 注册控制器在 hub 上的权限（集群级的部分；集群命名空间与固定命名空间里的写权限在 chart 的 multicluster-rbac.yaml）：
// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=enrollments,verbs=get;list;watch
// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=enrollments/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=cluster.matrspace.com,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

func (r *EnrollmentReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// terminal 报告 e 是否已完结。
func terminal(e *clusterv1alpha1.Enrollment) bool {
	return e.Status.Phase == clusterv1alpha1.EnrollmentPhaseIssued || e.Status.Phase == clusterv1alpha1.EnrollmentPhaseDenied
}

// clusterOf 由集群命名空间名 matr-cluster-<名> 得出 Cluster 名。
func clusterOf(namespace string) (string, bool) {
	name, ok := strings.CutPrefix(namespace, clusterv1alpha1.NamespacePrefix)
	return name, ok && name != ""
}

// Reconcile 处理一个 Enrollment。resourceVersion 冲突是并发写的正常结果（令牌被别的请求抢先消费、两个工作协程或副本
// 同时写），不当错误报：稍后重排，重读之后按新状态判断。
func (r *EnrollmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	res, err := r.reconcile(ctx, req)
	return retryConflicts(ctx, res, err)
}

// retryConflicts 把冲突换成一次带抖动的短暂重排。
func retryConflicts(ctx context.Context, res ctrl.Result, err error) (ctrl.Result, error) {
	if apierrors.IsConflict(err) {
		logf.FromContext(ctx).V(1).Info("write conflict, retrying", "error", err.Error())
		return ctrl.Result{RequeueAfter: wait.Jitter(conflictBackoff, 1)}, nil
	}
	return res, err
}

func (r *EnrollmentReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var e clusterv1alpha1.Enrollment
	if err := r.Get(ctx, req.NamespacedName, &e); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if e.Spec.Subject.Kind != clusterv1alpha1.SubjectAgent || !e.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	now := r.now()
	if terminal(&e) {
		return r.finish(ctx, &e, now)
	}
	name, ok := clusterOf(e.Namespace)
	if !ok {
		// 准入策略 matr-enrollment-placement 只放行到集群命名空间与 matr-hosts；Agent 主体出现在别处说明策略没装。
		logf.FromContext(ctx).Info("ignoring an agent enrollment outside a cluster namespace")
		return ctrl.Result{}, nil
	}

	// Cluster 不经缓存读：缓存滞后时刚建的 Cluster 会被当成不存在而终态拒绝，刚写的吊销时刻
	// （certificatesNotBefore）也会被错过。Enrollment 不多，每次多一次 get 不贵。
	var c clusterv1alpha1.Cluster
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Name: name}, &c); {
	case apierrors.IsNotFound(err):
		return r.deny(ctx, &e, now, deny(ReasonClusterRemoved, "cluster %s does not exist", name))
	case err != nil:
		return ctrl.Result{}, err
	}
	switch {
	case !c.DeletionTimestamp.IsZero():
		return r.deny(ctx, &e, now, deny(ReasonClusterRemoved, "cluster %s is being deleted", name))
	case c.Spec.Type == clusterv1alpha1.ClusterTypeHub:
		return r.deny(ctx, &e, now, deny(ReasonHubCluster,
			"the hub cluster has no remote agent; its agent runs in the gateway process"))
	case c.Spec.ClusterID == "":
		return r.hold(ctx, &e, ReasonWaitingForClusterID, "the cluster controller has not assigned a cluster ID yet", holdRetry)
	case e.Spec.Subject.ClusterID != c.Spec.ClusterID:
		return r.deny(ctx, &e, now, deny(ReasonClusterIDMismatch,
			"the request names cluster ID %s, but cluster %s has ID %s", e.Spec.Subject.ClusterID, name, c.Spec.ClusterID))
	}
	conflicts, err := clustersWithID(ctx, r.Client, &c)
	if err != nil {
		return ctrl.Result{}, err
	}
	if len(conflicts) > 0 {
		// 冲突期间这个 ID 的证书一律不签（RFC 0002 §4.1）；冲突消除后继续，不拒绝请求。
		return r.hold(ctx, &e, ReasonClusterIDConflict,
			fmt.Sprintf("clusters %s declare the same cluster ID; no certificate is issued until the conflict is resolved", strings.Join(conflicts, ", ")),
			conflictRetry)
	}

	switch e.Spec.Type {
	case clusterv1alpha1.EnrollmentInitial, clusterv1alpha1.EnrollmentRecovery:
		if e.Spec.TokenID == "" {
			return r.deny(ctx, &e, now, deny(ReasonUnsupported,
				"recovery with a proof of possession of an expired certificate ships in v0.6; use a recovery token"))
		}
		return r.reconcileWithToken(ctx, &e, &c, now)
	case clusterv1alpha1.EnrollmentRenewal:
		return r.reconcileRenewal(ctx, &e, &c, now)
	default:
		return r.deny(ctx, &e, now, deny(ReasonUnsupported, "%s requests ship in v0.6", e.Spec.Type))
	}
}

// clustersWithID 列出与 c 声明同一集群 ID 的其他 Cluster 的名字（按名字排序）。集群数不多，直接在缓存里全列，
// 不依赖集群控制器注册的字段索引。
func clustersWithID(ctx context.Context, r client.Reader, c *clusterv1alpha1.Cluster) ([]string, error) {
	var list clusterv1alpha1.ClusterList
	if err := r.List(ctx, &list); err != nil {
		return nil, fmt.Errorf("list clusters: %w", err)
	}
	var out []string
	for i := range list.Items {
		if o := &list.Items[i]; o.Name != c.Name && o.Spec.ClusterID == c.Spec.ClusterID {
			out = append(out, o.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// reconcileWithToken 处理 Initial 与凭恢复令牌的 Recovery（多集群规格 MC-05 第 2–8 步）。
//
// 顺序：令牌核对（哈希、种类、集群、消费状态、吊销、有效期、新旧）→ 重建的请求先验 CSR → 吊销之前到达的请求 →
// 重建的请求核对身份记录 → CSR → 档位 → 消费 → 批准 → 签发。CSR 与档位放在消费之前：签发模板反正会拒的请求不该
// 用掉一次性的令牌。消费放在批准之前：同一令牌的第二个请求 ID 不能也停在 AwaitingApproval 等人批准。消费之后的
// 每个终态（签发或拒绝）先记在令牌上，再写 Enrollment 的 status（settle；重建的请求只记平台管理员的拒绝，见
// denyTokenRequest）。
func (r *EnrollmentReconciler) reconcileWithToken(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, now time.Time) (ctrl.Result, error) {
	id, res, err := r.identityOrHold(ctx, e)
	if id == nil {
		return res, err
	}
	tok, d, err := r.checkToken(ctx, e, c, now)
	if err != nil {
		return ctrl.Result{}, err
	}
	if d != nil {
		return r.denyTokenRequest(ctx, e, tok, now, d)
	}
	wantURI := pki.MachineURI(pki.KindAgent, c.Spec.ClusterID)
	var csr *x509.CertificateRequest
	if tok.by == consumedEarlier {
		// 回收之后按同一个名字重建的请求，先验 CSR，再做别的核对（检查点 1 复核 S2 的后续复核）。认定它是“同一
		// 请求”凭的只是令牌密文、请求 ID 与 spec.publicKey 的指纹：请求 ID 不是秘密（RFC 0002 §4.2），公钥是公开
		// 的；只有 CSR 的自签名证明请求方持有消费记录里那把公钥的私钥。没验过的请求只拒绝、写告警，不碰令牌上的
		// 结果，也不往下走：以前它照常走到 parseCSR 才失败，经 denyTokenRequest 把原请求的 Issued 改成 Denied，
		// 拿着泄漏令牌、请求 ID 与公钥的人用一个随便签的 CSR 就能让合法 agent 之后的崩溃重试（RFC 0002 §4.2）
		// 被拒为 TokenAlreadyUsed；之后的核对（吊销时刻、身份记录）也会把原请求的情况告诉他。
		if csr, err = parseCSR(e.Spec.CSR, e.Spec.PublicKey, wantURI); err != nil {
			r.warn(c, EventTokenReplayed, "enrollment %s/%s re-submits request %s of consumed token %s without proving the recorded key: %v",
				e.Namespace, e.Name, e.Spec.RequestID, tok.record.ID, err)
			return r.deny(ctx, e, now, deny(clusterv1alpha1.EnrollmentReasonCSRInvalid, "%v", err))
		}
		tok.keyVerified = true
	}
	if cnb := certificatesNotBefore(c); cnb != nil && e.CreationTimestamp.Time.Before(*cnb) {
		// 吊销之前到达、还没签发的请求一律拒绝，不论 spec.decision（检查点 1 的复核 S1）：Automatic 下吊销之前已经
		// 批准、只是在等 agent 中间 CA 的请求，吊销之后照常签发的话，approvalHold 的“吊销之后人工批准”就被绕过了，
		// 签出的证书生效时间又被夹到 certificatesNotBefore 之后，网关的复查拦不住。creationTimestamp 由 apiserver
		// 写，网关与请求方都改不了。
		return r.denyTokenRequest(ctx, e, tok, now, deny(clusterv1alpha1.EnrollmentReasonCertificateRevoked,
			"the request was made before the cluster's certificates were revoked (certificatesNotBefore %s); enroll again with a token issued after the revocation",
			cnb.UTC().Format(time.RFC3339)))
	}
	if tok.by == consumedEarlier {
		if d := unusedCertificateOf(e, id); d != nil {
			r.warn(c, EventTokenReplayed, "enrollment %s/%s re-submits request %s of consumed token %s: %s",
				e.Namespace, e.Name, e.Spec.RequestID, tok.record.ID, d.message)
			return r.denyTokenRequest(ctx, e, tok, now, d)
		}
	}
	if csr == nil {
		if csr, err = parseCSR(e.Spec.CSR, e.Spec.PublicKey, wantURI); err != nil {
			return r.denyTokenRequest(ctx, e, tok, now, deny(clusterv1alpha1.EnrollmentReasonCSRInvalid, "%v", err))
		}
	}
	if d := restricted(e, c); d != nil {
		return r.denyTokenRequest(ctx, e, tok, now, d)
	}
	if tok.by == notConsumed {
		if err := r.consume(ctx, e, c, tok, publicKeyFingerprint(csr.RawSubjectPublicKeyInfo)); err != nil {
			return ctrl.Result{}, err
		}
	}

	if e.Spec.Decision == clusterv1alpha1.DecisionDenied {
		return r.denyTokenRequest(ctx, e, tok, now, deny(clusterv1alpha1.EnrollmentReasonRejected, "denied by a platform administrator"))
	}
	if d, err := r.checkKubeSystemUID(ctx, e, c); err != nil || d != nil {
		if err != nil {
			return ctrl.Result{}, err
		}
		return r.denyTokenRequest(ctx, e, tok, now, d)
	}
	if tok.by == consumedHere && token.OutcomeOf(tok.secret) == token.OutcomeDenied {
		// 拒绝已经记在令牌上，Enrollment 的终态 status 却没写成（写失败后重排），导致拒绝的条件此后又变了（例如吊销
		// 时刻被改回）：照旧拒绝，不批准、不签发。
		return r.denyTokenRequest(ctx, e, tok, now, deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"this request has already been denied"))
	}
	if e.Spec.Decision != clusterv1alpha1.DecisionApproved {
		if reason, msg := r.approvalHold(e, c, id, tok); reason != "" {
			return r.hold(ctx, e, reason, msg, 0, clusterv1alpha1.EnrollmentPhaseAwaitingApproval)
		}
		if err := r.approve(ctx, e); err != nil {
			return ctrl.Result{}, err
		}
	}
	return r.issue(ctx, e, c, id, csr, tok, now)
}

// unusedCertificateOf 核对回收之后重建的请求 e：原请求签出的证书必须从未被用过，否则这不是 agent 崩溃之后的重试
// （RFC 0002 §4.2 第 5–10 步之后的说明说的是还没拿到证书的 agent），而是有人拿着泄漏的令牌、请求 ID 与私钥要一张
// 新证书。从未被用过指：身份记录里 e 这个名字的那条仍是最新的一条（之后没有续期或别的入网）、网关从未在 mTLS 里
// 见到它（firstSeenTime 为空），公钥就是这次请求的。firstSeenTime 为空不能证明没用过（网关在 Enrollment 被回收
// 之后才见到证书时写不进去），不为空则一定用过；两条合起来把重试限制在“集群此后什么都没发生”的情形。
func unusedCertificateOf(e *clusterv1alpha1.Enrollment, id *identity) *denial {
	rec, ok := id.recordOf(e.Name)
	last, _ := id.latest()
	switch {
	case !ok:
		return deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"the token was consumed by an earlier enrollment of this request whose certificate is no longer on record; enroll with a new token")
	case rec.Serial != last.Serial || rec.Enrollment != last.Enrollment:
		return deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"a later certificate has been issued to the cluster since this request was issued; enroll with a new token")
	case rec.FirstSeenTime != nil:
		return deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"the certificate issued to this request is already in use; enroll with a new token")
	case rec.PublicKeySHA256 != requestKeyFingerprint(e):
		return deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"the certificate issued to this request carries another public key; enroll with a new token")
	}
	return nil
}

// denyTokenRequest 拒绝凭令牌的请求，按请求与令牌的关系决定要不要把结果记在令牌上（检查点 1 的复核 S2 及其后续
// 复核）：
//
//   - consumedHere（令牌被这个对象消费）：先把 Denied 写在令牌上，再写 Enrollment 的 status。Enrollment 被回收
//     之后，按同一个名字重建的请求凭令牌上的记录被拒，拒绝因此是终局；
//   - consumedEarlier（回收后重建的同一请求，原请求已签发），且 CSR 验过了消费记录里的钥匙：只有平台管理员的
//     拒绝（Rejected）记在令牌上。它是唯一要靠令牌才延续得下去的拒绝（spec.decision 随对象回收而消失），不记的话
//     再重建一次就绕过了。其余原因（吊销时刻、档位、kube-system UID、身份记录）取决于 Cluster、身份记录或这次
//     请求自己上报的内容，下一次重建照样逐项核对，记不记结果一样；记了反而有害：CSR 不绑定请求 ID 与上报的事实，
//     拿到原 CSR 的人改着 spec.reported 重放，就能把原请求的 Issued 改成 Denied，作废合法 agent 的崩溃重试；
//   - 其余（令牌没被消费、消费者另有其人、CSR 还没验过）：不碰令牌。
//
// 前两种是证明过凭据之后的拒绝，随 status 写条件 ConditionCredentialVerified，保留 1 小时（见 retention）。
func (r *EnrollmentReconciler) denyTokenRequest(ctx context.Context, e *clusterv1alpha1.Enrollment, tok *tokenCheck, now time.Time, d *denial) (ctrl.Result, error) {
	switch {
	case tok == nil:
	case tok.by == consumedHere:
		if err := r.settle(ctx, tok, token.OutcomeDenied); err != nil {
			return ctrl.Result{}, err
		}
		d.after(CredentialTokenConsumed)
	case tok.by == consumedEarlier && tok.keyVerified:
		if d.reason == clusterv1alpha1.EnrollmentReasonRejected {
			if err := r.settle(ctx, tok, token.OutcomeDenied); err != nil {
				return ctrl.Result{}, err
			}
		}
		d.after(CredentialConsumedKeyProven)
	}
	return r.deny(ctx, e, now, d)
}

// reconcileRenewal 处理续期（RFC 0002 §4.4；多集群规格 MC-05“Renewal”）：用身份记录里的公钥验持有证明，通过即
// 自动批准、签发、追加记录。网关伪造不了证明，所以续期不经人工批准，也不看 Cluster 的批准方式。
func (r *EnrollmentReconciler) reconcileRenewal(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, now time.Time) (ctrl.Result, error) {
	id, res, err := r.identityOrHold(ctx, e)
	if id == nil {
		return res, err
	}
	csr, err := parseCSR(e.Spec.CSR, e.Spec.PublicKey, pki.MachineURI(pki.KindAgent, c.Spec.ClusterID))
	if err != nil {
		return r.deny(ctx, e, now, deny(clusterv1alpha1.EnrollmentReasonCSRInvalid, "%v", err))
	}
	candidates := id.renewalCandidates()
	if len(candidates) == 0 {
		return r.deny(ctx, e, now, deny(clusterv1alpha1.EnrollmentReasonProofInvalid, "no certificate has been issued to this cluster"))
	}
	var matched *identityRecord
	for i := range candidates {
		if VerifyRenewalProof(candidates[i].PublicKeyPEM, csr.Raw, e.Name, e.Spec.Proof) == nil {
			matched = &candidates[i]
			break
		}
	}
	if matched == nil {
		return r.deny(ctx, e, now, deny(clusterv1alpha1.EnrollmentReasonProofInvalid,
			"the proof does not verify with the key of the current certificate"))
	}
	// 以下的拒绝都发生在证明验过之后，保留 1 小时（见 retention）。
	if !now.Before(matched.NotAfter) {
		return r.deny(ctx, e, now, deny(ReasonCertificateExpired,
			"certificate %s expired at %s; recover with a recovery token", matched.Serial, matched.NotAfter.UTC().Format(time.RFC3339)).
			after(CredentialRenewalProof))
	}
	if cnb := certificatesNotBefore(c); cnb != nil && matched.NotBefore.Before(*cnb) {
		return r.deny(ctx, e, now, deny(clusterv1alpha1.EnrollmentReasonCertificateRevoked,
			"certificate %s was revoked (certificatesNotBefore %s)", matched.Serial, cnb.UTC().Format(time.RFC3339)).
			after(CredentialRenewalProof))
	}
	if d := restricted(e, c); d != nil {
		return r.deny(ctx, e, now, d.after(CredentialRenewalProof))
	}
	switch e.Spec.Decision {
	case clusterv1alpha1.DecisionDenied:
		return r.deny(ctx, e, now, deny(clusterv1alpha1.EnrollmentReasonRejected, "denied by a platform administrator").
			after(CredentialRenewalProof))
	case clusterv1alpha1.DecisionApproved:
	default:
		if err := r.approve(ctx, e); err != nil {
			return ctrl.Result{}, err
		}
	}
	return r.issue(ctx, e, c, id, csr, nil, now)
}

// identityOrHold 读身份 Secret；还没有或记录坏了时让 Enrollment 停在 Pending（返回 nil 身份与要返回的结果）。
func (r *EnrollmentReconciler) identityOrHold(ctx context.Context, e *clusterv1alpha1.Enrollment) (*identity, ctrl.Result, error) {
	id, err := loadIdentity(ctx, r.APIReader, e.Namespace)
	switch {
	case errors.Is(err, errNoIdentitySecret):
		res, err := r.hold(ctx, e, ReasonWaitingForIdentitySecret,
			"the identity secret "+clusterv1alpha1.AgentIdentitySecret+" does not exist yet (cluster scaffolding)", holdRetry)
		return nil, res, err
	case err != nil:
		res, herr := r.hold(ctx, e, ReasonInvalidIdentityRecords, err.Error(), caRetry)
		return nil, res, herr
	}
	return id, ctrl.Result{}, nil
}

// restricted 拒绝受限档：v0.3.0 不提供（多集群规格 MC-05 第 6 步；RFC 0002 §16 允许受限档随阶段二）。
func restricted(e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster) *denial {
	if specProfile(c) == clusterv1alpha1.PrivilegeProfileRestricted ||
		(e.Spec.Reported != nil && e.Spec.Reported.PrivilegeProfile == clusterv1alpha1.PrivilegeProfileRestricted) {
		return deny(clusterv1alpha1.EnrollmentReasonRestrictedProfileNotAvailable,
			"the Restricted privilege profile is not available in this release; install the agent with the Full profile")
	}
	return nil
}

// specProfile 返回 Cluster 的权限档位；未设置时是 Full（CRD 默认值）。
func specProfile(c *clusterv1alpha1.Cluster) clusterv1alpha1.PrivilegeProfile {
	if c.Spec.Agent == nil || c.Spec.Agent.PrivilegeProfile == "" {
		return clusterv1alpha1.PrivilegeProfileFull
	}
	return c.Spec.Agent.PrivilegeProfile
}

// approvalMode 返回 Cluster 的批准方式；未设置时是 Manual（CRD 默认值，决定 H-2）。
func approvalMode(c *clusterv1alpha1.Cluster) clusterv1alpha1.RegistrationApproval {
	if c.Spec.Registration == nil || c.Spec.Registration.Approval == "" {
		return clusterv1alpha1.ApprovalManual
	}
	return c.Spec.Registration.Approval
}

// approvalHold 判断凭令牌的请求能不能自动批准；不能时返回 AwaitingApproval 的原因与说明（RFC 0002 §4.2 第 8 步、
// §4.6 路径二第 3 步）。Manual 之外的原因同时写进说明，平台管理员批准时看得到。
//
// 吊销之后的第一次重新入网一律人工批准，Initial 也一样：“吊销并要求重新入网”针对的是私钥泄漏的怀疑，这时凭一枚
// 令牌就自动签出新证书，等于把恢复交给了令牌的持有者（RFC 0002 §4.5、§4.6 路径二第 3 步）。签出生效时间不早于
// certificatesNotBefore 的证书之后 revoked 不再成立，之后的请求照常按批准方式处理。
//
// 说明（status.message）会经网关的轮询端点返回给提交请求的人（多集群规格 MC-06），所以只写“哪一项不一致”，不写
// hub 记下的值：记录里的 kube-system UID 正是拿着泄漏令牌的人要冒充时需要知道的（检查点 1 的复核 S3）。具体的值
// 只写进 Cluster 上的 Warning 事件，给平台管理员看。
func (r *EnrollmentReconciler) approvalHold(e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, id *identity, tok *tokenCheck) (string, string) {
	type hold struct{ reason, msg string }
	var holds []hold
	if id.revoked(c) {
		holds = append(holds, hold{ReasonClusterRevoked, "the cluster's certificates were revoked; re-enrollment requires manual approval"})
	}
	if tok != nil && tok.factsChanged {
		holds = append(holds, hold{ReasonRecreatedRequest,
			"this request was re-submitted after a certificate had been issued to it, reporting different facts; re-submission requires manual approval"})
	}
	switch reported := reportedUID(e); {
	case reported == "":
		// 首次入网没报 UID 就什么都记不下，之后的请求再也比不了（RFC 0002 §4.2 第 5 步 ④ 要求 agent 上报）；
		// Automatic 时这个比对是看出“别的集群拿着泄漏的令牌冒充”的主要手段，所以不报不自动批准。
		holds = append(holds, hold{ReasonKubeSystemUIDUnreported, "the agent did not report the kube-system UID of its cluster"})
	case id.kubeSystemUID != "" && reported != id.kubeSystemUID:
		holds = append(holds, hold{ReasonKubeSystemUIDChanged,
			"the reported kube-system UID differs from the one recorded at the first enrollment"})
		if e.Status.Phase != clusterv1alpha1.EnrollmentPhaseAwaitingApproval { // 只在刚进入待批准时告警一次
			r.warn(c, EventKubeSystemUIDChanged, "enrollment %s/%s reports kube-system UID %q, recorded %q",
				e.Namespace, e.Name, reported, id.kubeSystemUID)
		}
	}
	reported := clusterv1alpha1.PrivilegeProfile("")
	if e.Spec.Reported != nil {
		reported = e.Spec.Reported.PrivilegeProfile
	}
	if want := specProfile(c); reported != want {
		holds = append(holds, hold{ReasonPrivilegeProfileMismatch,
			fmt.Sprintf("the agent reports privilege profile %q, the cluster specifies %q", reported, want)})
	}
	if c.Spec.Type == clusterv1alpha1.ClusterTypeSelfBuilt && r.KubeSystemUIDs == nil {
		holds = append(holds, hold{ReasonKubeSystemUIDUnverified, "the kube-system UID of the new cluster cannot be verified yet"})
	}
	if manual, why := requiresManualApproval(e, c, tok); manual {
		msgs := []string{"waiting for a platform administrator to approve"}
		if why != "" {
			msgs = append(msgs, why)
		}
		for _, h := range holds {
			msgs = append(msgs, h.msg)
		}
		return ReasonManualApproval, strings.Join(msgs, "; ")
	}
	if len(holds) > 0 {
		return holds[0].reason, holds[0].msg
	}
	return "", ""
}

// requiresManualApproval 报告请求是否必须由平台管理员明确批准，第二个返回值在 Cluster 现在并不是 Manual 时说明
// 原因。三种情形：
//
//   - Cluster 现在是 Manual；
//   - 请求消费令牌时 Cluster 是 Manual（令牌上记着，token.AnnotationConsumedApproval）；
//   - 请求已经因 Manual 停在待批准（status 里记着）。
//
// 后两条让“Manual 改成 Automatic”不追溯已经在等批准的请求（检查点 1 的复核 S5）：批准 Enrollment 是凭据类操作，
// 只有经控制台、带会话凭据的平台管理员能写 spec.decision（RFC 0001 §6.10），改 Cluster 的批准方式却不受这条
// 约束；照旧追溯的话，拿着泄漏令牌冒充的请求排上队之后，任何能改 Cluster 的身份把批准方式一改，它就被签发了。
// 令牌上的记录是主要依据：它只有注册控制器能写，网关能改 Enrollment 的 status，也覆盖“消费成功、status 还没写成
// 时批准方式就被改了”的间隙；status 里的原因是第二道。
func requiresManualApproval(e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, tok *tokenCheck) (bool, string) {
	const notRetroactive = "the request arrived while the cluster's approval was Manual; switching the cluster to Automatic does not approve requests that were already waiting"
	switch {
	case approvalMode(c) == clusterv1alpha1.ApprovalManual:
		return true, ""
	case tok != nil && token.ConsumedApproval(tok.secret) == clusterv1alpha1.ApprovalManual:
		return true, notRetroactive
	case e.Status.Phase == clusterv1alpha1.EnrollmentPhaseAwaitingApproval && e.Status.Reason == ReasonManualApproval:
		return true, notRetroactive
	}
	return false, ""
}

// checkKubeSystemUID 核对自建集群上报的 kube-system UID 与经连接 (1) 读到的值（RFC 0002 §4.2“自建集群”）：不一致
// 即拒绝并告警，平台管理员批准过也一样。读不到时（没有登记读取方）返回 nil，由 approvalHold 拦住自动批准。
//
// 拒绝说明不写读到的值（检查点 1 的复核 S3）：它会经网关返回给请求方，写进去就等于把冒充要用的 UID 交给了拿着
// 泄漏令牌的人。值只写进 Warning 事件。
func (r *EnrollmentReconciler) checkKubeSystemUID(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster) (*denial, error) {
	if c.Spec.Type != clusterv1alpha1.ClusterTypeSelfBuilt || r.KubeSystemUIDs == nil {
		return nil, nil
	}
	actual, err := r.KubeSystemUIDs.KubeSystemUID(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("read kube-system UID of cluster %s: %w", c.Name, err)
	}
	if reported := reportedUID(e); reported != actual {
		r.warn(c, EventKubeSystemUIDMismatch, "enrollment %s/%s reports kube-system UID %q, the cluster has %q",
			e.Namespace, e.Name, reported, actual)
		return deny(clusterv1alpha1.EnrollmentReasonKubeSystemUIDMismatch,
			"the reported kube-system UID does not match the cluster"), nil
	}
	return nil, nil
}

func reportedUID(e *clusterv1alpha1.Enrollment) string {
	if e.Spec.Reported == nil {
		return ""
	}
	return e.Spec.Reported.KubeSystemUID
}

// approve 由控制器写 spec.decision: Approved（Automatic 与续期）。带 resourceVersion 前置条件：平台管理员同时写了
// Denied 时这里失败，重排后按 Denied 处理（CRD 也不许 decision 离开 Pending 后再改）。准入策略
// matr-enrollment-writes 只许 matr-controller-manager 这样写。
func (r *EnrollmentReconciler) approve(ctx context.Context, e *clusterv1alpha1.Enrollment) error {
	orig := e.DeepCopy()
	e.Spec.Decision = clusterv1alpha1.DecisionApproved
	if err := r.Patch(ctx, e, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}), client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("approve enrollment: %w", err)
	}
	return nil
}

// issue 签发证书（多集群规格 MC-05 第 7、8 步）：先写身份记录，再写 Enrollment 的 status。反过来的话，status 写成
// 了、记录没写成时，agent 拿到一张 hub 不知道公钥的证书，下次续不了期；按这个顺序，status 没写成时下一次重签，
// 同一个 Enrollment 的记录被替换（identity.upsert），旧的那张 agent 从未拿到。
//
// tok 是凭令牌的请求消费的令牌（续期为空）：记录写成之后、status 写成之前把结果 Issued 记在令牌上，回收之后按同一个
// 名字重建的请求凭它才能当 agent 的重试（检查点 1 的复核 S2）。
func (r *EnrollmentReconciler) issue(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, id *identity, csr *x509.CertificateRequest, tok *tokenCheck, now time.Time) (ctrl.Result, error) {
	ca, err := loadCA(ctx, r.APIReader, pki.KindAgent)
	if errors.Is(err, errCANotPublished) {
		return r.hold(ctx, e, ReasonAgentCAUnavailable, err.Error(), caRetry, clusterv1alpha1.EnrollmentPhaseApproved)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	leaf, err := issueAgentCertificate(ca, csr.PublicKey, c, agentValidity(r.AgentCertificateValidity, c), now)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("sign agent certificate for cluster %s: %w", c.Name, err)
	}
	id.upsert(newRecord(e, leaf, now))
	if e.Spec.Type == clusterv1alpha1.EnrollmentInitial && id.kubeSystemUID == "" {
		id.kubeSystemUID = reportedUID(e)
	}
	if err := id.save(ctx, r.Client); err != nil {
		return ctrl.Result{}, err
	}
	if tok != nil {
		if err := r.settle(ctx, tok, token.OutcomeIssued); err != nil {
			return ctrl.Result{}, err
		}
	}

	orig := e.DeepCopy()
	completion := metav1.NewTime(now)
	e.Status.Phase = clusterv1alpha1.EnrollmentPhaseIssued
	e.Status.Reason = ""
	e.Status.Message = fmt.Sprintf("certificate %s issued, valid until %s", serialHex(leaf), leaf.NotAfter.UTC().Format(time.RFC3339))
	e.Status.Certificate = certificateChainPEM(leaf, ca)
	e.Status.SerialNumber = serialHex(leaf)
	e.Status.NotAfter = &metav1.Time{Time: leaf.NotAfter}
	e.Status.CompletionTime = &completion
	e.Status.ObservedGeneration = e.Generation
	if err := r.Status().Patch(ctx, e, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}), client.FieldOwner(FieldManager)); err != nil {
		return ctrl.Result{}, fmt.Errorf("write issued certificate: %w", err)
	}
	logf.FromContext(ctx).Info("issued agent certificate", "cluster", c.Name, "clusterID", c.Spec.ClusterID,
		"type", e.Spec.Type, "serial", serialHex(leaf), "notAfter", leaf.NotAfter)
	if e.Spec.Type != clusterv1alpha1.EnrollmentRenewal && meta.IsStatusConditionTrue(c.Status.Conditions, clusterv1alpha1.ClusterAgentConnected) {
		// 为已连接的集群签出 Initial 或 Recovery 证书：要么是重装，要么是另一个集群拿着泄漏的令牌冒充（RFC 0002 §5.7）。
		r.warn(c, EventReenrolled, "a %s certificate (%s) was issued to cluster %s while its agent is connected",
			e.Spec.Type, serialHex(leaf), c.Name)
	}
	return ctrl.Result{RequeueAfter: EnrollmentRetention}, nil
}

// finish 处理已完结的 Enrollment：Issued 的让身份记录与 status 一致（序列号、首次见到的时刻）；completionTime 之后
// 保留 keepFor(e) 再删除（多集群规格 MC-05 第 9 步；没通过凭据核对就被拒的只留一会儿，集群命名空间拥挤时立即
// 删除，见 retention 与 keepFor）。
func (r *EnrollmentReconciler) finish(ctx context.Context, e *clusterv1alpha1.Enrollment, now time.Time) (ctrl.Result, error) {
	if e.Status.Phase == clusterv1alpha1.EnrollmentPhaseIssued && e.Status.Certificate != "" {
		if err := r.syncRecord(ctx, e); err != nil {
			return ctrl.Result{}, err
		}
	}
	keep, err := r.keepFor(ctx, e)
	if err != nil {
		return ctrl.Result{}, err
	}
	if e.Status.CompletionTime == nil {
		orig := e.DeepCopy()
		e.Status.CompletionTime = &metav1.Time{Time: now}
		if err := r.Status().Patch(ctx, e, client.MergeFrom(orig), client.FieldOwner(FieldManager)); err != nil {
			return ctrl.Result{}, err
		}
	}
	if left := e.Status.CompletionTime.Add(keep).Sub(now); left > 0 {
		return ctrl.Result{RequeueAfter: left}, nil
	}
	if keep == 0 {
		logf.FromContext(ctx).Info("collecting an unauthenticated denial at once: the cluster namespace is short of enrollment quota",
			"reason", e.Status.Reason, "limit", clusterv1alpha1.MaxEnrollmentsPerCluster, "reserved", clusterv1alpha1.RenewalReservedEnrollments)
	}
	uid := e.UID
	if err := r.Delete(ctx, e, client.Preconditions{UID: &uid}); err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("delete completed enrollment: %w", err)
	}
	return ctrl.Result{}, nil
}

// syncRecord 按 Issued 的 Enrollment 改正身份记录（identity.syncIssued）。
//
// status 是不可信的输入（见 syncIssued）：status 里的叶子不是记录里那一张时，先核对它是另一个副本为同一个 CSR 签的
// （verifyIssuedLeaf）；核对不过即告警，记录一概不动。
func (r *EnrollmentReconciler) syncRecord(ctx context.Context, e *clusterv1alpha1.Enrollment) error {
	log := logf.FromContext(ctx)
	leaf, err := leafFromChain(e.Status.Certificate)
	if err != nil {
		log.Info("issued enrollment carries an unparsable certificate", "error", err.Error())
		return nil
	}
	id, err := loadIdentity(ctx, r.APIReader, e.Namespace)
	if errors.Is(err, errNoIdentitySecret) {
		return nil
	}
	if err != nil {
		return err
	}
	rec, ok := id.recordOf(e.Name)
	if !ok {
		return nil
	}
	if !rec.sameCertificate(leaf) {
		trusted, err := r.trustIssuedLeaf(ctx, e, rec, leaf)
		if err != nil || !trusted {
			return err
		}
	}
	if !id.syncIssued(e, leaf) {
		return nil
	}
	return id.save(ctx, r.Client)
}

// trustIssuedLeaf 不经缓存读 Cluster 与 agent 中间 CA，用 verifyIssuedLeaf 核对 status 里那张与记录 rec 不同的叶子。
// 核对不过时记日志、写 Warning 事件并返回假；Cluster 已不存在或中间 CA 还没发布时也返回假（核对不了就不改）。
func (r *EnrollmentReconciler) trustIssuedLeaf(ctx context.Context, e *clusterv1alpha1.Enrollment, rec identityRecord, leaf *x509.Certificate) (bool, error) {
	log := logf.FromContext(ctx)
	name, ok := clusterOf(e.Namespace)
	if !ok {
		return false, nil
	}
	var c clusterv1alpha1.Cluster
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Name: name}, &c); {
	case apierrors.IsNotFound(err):
		return false, nil
	case err != nil:
		return false, err
	}
	ca, err := loadCA(ctx, r.APIReader, pki.KindAgent)
	if errors.Is(err, errCANotPublished) {
		log.Info("cannot verify the certificate in an issued enrollment's status", "error", err.Error())
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := verifyIssuedLeaf(ca.Cert, c.Spec.ClusterID, rec, leaf); err != nil {
		log.Info("ignoring an untrusted certificate in an issued enrollment's status", "serial", serialHex(leaf),
			"recordedSerial", rec.Serial, "reason", err.Error())
		r.warn(&c, EventUntrustedCertificate,
			"enrollment %s/%s carries certificate %s in its status, which does not match identity record %s: %v; the identity records were left unchanged",
			e.Namespace, e.Name, serialHex(leaf), rec.Serial, err)
		return false, nil
	}
	return true, nil
}

// deny 把 Enrollment 置为 Denied（终态），d 记着证明过凭据时同时写条件 ConditionCredentialVerified；之后照 finish
// 安排回收（拥挤的集群命名空间里没通过核对的拒绝当场删除）。
func (r *EnrollmentReconciler) deny(ctx context.Context, e *clusterv1alpha1.Enrollment, now time.Time, d *denial) (ctrl.Result, error) {
	orig := e.DeepCopy()
	completion := metav1.NewTime(now)
	e.Status.Phase = clusterv1alpha1.EnrollmentPhaseDenied
	e.Status.Reason = d.reason
	e.Status.Message = truncate(d.message, 1024)
	e.Status.CompletionTime = &completion
	e.Status.ObservedGeneration = e.Generation
	if d.verified != "" {
		meta.SetStatusCondition(&e.Status.Conditions, metav1.Condition{
			Type:               ConditionCredentialVerified,
			Status:             metav1.ConditionTrue,
			ObservedGeneration: e.Generation,
			LastTransitionTime: completion,
			Reason:             d.verified,
			Message:            "the request proved a credential of the cluster before it was denied",
		})
	}
	if err := r.Status().Patch(ctx, e, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}), client.FieldOwner(FieldManager)); err != nil {
		return ctrl.Result{}, fmt.Errorf("deny enrollment: %w", err)
	}
	logf.FromContext(ctx).Info("denied enrollment", "type", e.Spec.Type, "reason", d.reason, "message", d.message, "credentialVerified", d.verified)
	return r.finish(ctx, e, now)
}

// retention 返回已完结的 e 在 completionTime 之后保留的时长（检查点 1 的复核 S4/S7）。
//
// 集群命名空间的 Enrollment 配额（clusterv1alpha1.MaxEnrollmentsPerCluster）由入网、恢复与续期共用，网关又会为任何
// 写得出令牌格式、集群名存在的请求建 Enrollment（它读不到令牌 Secret，决定 K-73）。凭据核对没通过就被拒的请求
// 如果也留 1 小时，不知道令牌的人每小时发十个请求就能一直占满配额，agent 的续期建不出 Enrollment，证书到期后
// 集群断开。所以分两种：
//
//   - shortLived：请求从没证明过自己持有这个集群的有效凭据（令牌不存在、密文不对、令牌属于别的集群或已被别的
//     请求用掉、CSR 或持有证明不对……），或者 v0.3.0 根本不受理这类请求。这些拒绝都发生在第一次处理时，agent
//     正在长轮询，等一个轮询周期左右就够它看到结果：保留 r.unauthenticatedRetention()；
//   - 其余：Issued；证明过凭据之后的拒绝（消费了令牌，回收后重建的同一请求验过了钥匙，续期证明验过了；条件
//     ConditionCredentialVerified），不论原因；原因本身只会出现在证明之后的拒绝（平台管理员的拒绝、kube-system
//     UID 不符、吊销、证书过期）。结果可能在 agent 断网时才出来，留 EnrollmentRetention（1 小时），也给网关写
//     firstSeenTime 留时间。
//
// 实际保留多久还要看集群命名空间拥挤与否，见 keepFor。
func (r *EnrollmentReconciler) retention(e *clusterv1alpha1.Enrollment) time.Duration {
	if shortLived(e) {
		return r.unauthenticatedRetention()
	}
	return EnrollmentRetention
}

// shortLived 报告已完结的 e 是不是没证明过凭据就被拒的（见 retention）：原因属于 deniedBeforeAuthentication，且
// 没有条件 ConditionCredentialVerified。同一个原因（例如 RestrictedProfileNotAvailable、TokenAlreadyUsed）既会出自
// 不认识的请求，也会出自消费了令牌之后的请求，单看原因分不开。
func shortLived(e *clusterv1alpha1.Enrollment) bool {
	return e.Status.Phase == clusterv1alpha1.EnrollmentPhaseDenied && deniedBeforeAuthentication(e.Status.Reason) &&
		!meta.IsStatusConditionTrue(e.Status.Conditions, ConditionCredentialVerified)
}

// keepFor 返回已完结的 e 在 completionTime 之后实际保留的时长：retention(e)；只是 shortLived 的拒绝所在的集群
// 命名空间已有 MaxEnrollmentsPerCluster − RenewalReservedEnrollments 个及以上的 Enrollment 时为 0，当场删除
// （检查点 1 复核 S4/S7 的后续复核）。
//
// 网关给续期留余量的门槛（clusterv1alpha1.RenewalReservedEnrollments）读的是它的 informer，不是原子的：几个网关
// 副本同时收到一批不认识的请求，看到的都是门槛以下，一起建出来就把配额填满；这批垃圾又在同一时刻到期、一起被
// 回收，发请求的人知道什么时候该再来一批，续期只剩零星的空当。这里给出一个不依赖网关的上界：一个 shortLived 的
// 拒绝要留下来（哪怕一分钟），它被判定时看到的对象数（含它自己、含之前留下来的每一个）必须低于门槛，所以同一时刻
// 留下来的至多 MaxEnrollmentsPerCluster − RenewalReservedEnrollments − 1 个；其余的只在网关建出它到控制器处理完
// 之间占着配额（加上配额控制器回补用量的延迟）。要一直挡住续期，就得以控制器处理的速度不停地建，网关按来源地址
// 的限流（多集群规格 MC-06）让这代价很高。
//
// 对象数取自 Manager 的缓存：同一个缓存只会越来越新，后判定的总能看到先判定、还留着的那些（它们被判定时已在缓存
// 里），上面的上界因此成立；缓存滞后只会让对象数偏少，多留几个，留下来的仍受上界约束。选主保证同一时刻只有一个
// 副本在处理，切换的间隙里两个副本各用各的缓存，上界至多暂时翻倍。拥挤时被当场删除的请求，正在轮询的 agent 看不到
// 拒绝原因（轮询得到“不存在”）：只发生在命名空间被塞满的时候，那时保证续期更要紧。
func (r *EnrollmentReconciler) keepFor(ctx context.Context, e *clusterv1alpha1.Enrollment) (time.Duration, error) {
	if !shortLived(e) {
		return EnrollmentRetention, nil
	}
	var list clusterv1alpha1.EnrollmentList
	if err := r.List(ctx, &list, client.InNamespace(e.Namespace)); err != nil {
		return 0, fmt.Errorf("list enrollments in %s: %w", e.Namespace, err)
	}
	if len(list.Items) >= clusterv1alpha1.MaxEnrollmentsPerCluster-clusterv1alpha1.RenewalReservedEnrollments {
		return 0, nil
	}
	return r.unauthenticatedRetention(), nil
}

func (r *EnrollmentReconciler) unauthenticatedRetention() time.Duration {
	if r.UnauthenticatedDenialRetention > 0 {
		return r.UnauthenticatedDenialRetention
	}
	return UnauthenticatedDenialRetention
}

// deniedBeforeAuthentication 报告 reason 是不是可能出自“没通过凭据核对或根本不受理”的拒绝原因（见 shortLived）。
// 不认识的原因按 1 小时处理：宁可多占一会儿配额，也不提前删掉一个可能要给人看的结果。ClusterRemoved 不看是否
// 消费过令牌：Cluster 删除时集群命名空间连同里面的 Enrollment 一起删掉，保留多久无关紧要。
func deniedBeforeAuthentication(reason string) bool {
	switch reason {
	case clusterv1alpha1.EnrollmentReasonTokenInvalid,
		clusterv1alpha1.EnrollmentReasonTokenMismatch,
		clusterv1alpha1.EnrollmentReasonTokenClusterMismatch,
		clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
		clusterv1alpha1.EnrollmentReasonCSRInvalid,
		clusterv1alpha1.EnrollmentReasonProofInvalid,
		clusterv1alpha1.EnrollmentReasonRestrictedProfileNotAvailable,
		ReasonClusterIDMismatch,
		ReasonClusterRemoved,
		ReasonHubCluster,
		ReasonUnsupported:
		return true
	}
	return false
}

// hold 让 Enrollment 停在 phase（默认 Pending）并写明原因；内容没变时不写。after 不为 0 时到点重排。
func (r *EnrollmentReconciler) hold(ctx context.Context, e *clusterv1alpha1.Enrollment, reason, msg string, after time.Duration, phase ...clusterv1alpha1.EnrollmentPhase) (ctrl.Result, error) {
	p := clusterv1alpha1.EnrollmentPhasePending
	if len(phase) > 0 {
		p = phase[0]
	}
	msg = truncate(msg, 1024)
	if e.Status.Phase != p || e.Status.Reason != reason || e.Status.Message != msg || e.Status.ObservedGeneration != e.Generation {
		orig := e.DeepCopy()
		e.Status.Phase, e.Status.Reason, e.Status.Message = p, reason, msg
		e.Status.ObservedGeneration = e.Generation
		if err := r.Status().Patch(ctx, e, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}), client.FieldOwner(FieldManager)); err != nil {
			return ctrl.Result{}, fmt.Errorf("update enrollment status: %w", err)
		}
	}
	return ctrl.Result{RequeueAfter: after}, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// 按字节截断后去掉可能截坏的最后一个 UTF-8 字符。
	return strings.ToValidUTF8(s[:n-3], "") + "..."
}

// warn 写一条关于 Cluster 的 Warning 事件。
func (r *EnrollmentReconciler) warn(c *clusterv1alpha1.Cluster, reason, format string, args ...any) {
	if r.Recorder == nil {
		return
	}
	r.Recorder.Eventf(c, nil, corev1.EventTypeWarning, reason, "Enroll", format, args...)
}

// SetupWithManager 把本控制器注册到 Manager：Enrollment（只看 Agent 主体）与 Cluster（批准方式、档位、集群 ID、
// 吊销时刻变化时重新判断该集群未完结的 Enrollment）。
func (r *EnrollmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named(ControllerName).
		For(&clusterv1alpha1.Enrollment{}, builder.WithPredicates(predicate.NewPredicateFuncs(isAgentEnrollment))).
		Watches(&clusterv1alpha1.Cluster{}, handler.EnqueueRequestsFromMapFunc(r.clusterEnrollments), builder.WithPredicates(clusterChanged)).
		WithOptions(controller.Options{MaxConcurrentReconciles: r.MaxConcurrentReconciles}).
		Complete(r)
}

// clusterChanged 只放行会改变注册判断的 Cluster 事件：创建、删除、spec 变化（generation 加一）与进入删除。集群控制器
// 随心跳与 Lease 改写 status，每次都把该集群未完结的 Enrollment（可能停在待批准好几天）与令牌重排一遍、各做几次
// 不经缓存的读不划算；判断要看的批准方式、档位、类型、集群 ID 与吊销时刻都在 spec 里。Enrollment 控制器与令牌
// 控制器共用。
var clusterChanged = predicate.Or[client.Object](predicate.GenerationChangedPredicate{}, predicate.Funcs{
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
	},
})

// isAgentEnrollment 滤掉主机的 Enrollment（matr-hosts 里，由主机注册控制器处理，计划 XK38）。
func isAgentEnrollment(o client.Object) bool {
	e, ok := o.(*clusterv1alpha1.Enrollment)
	return ok && e.Spec.Subject.Kind == clusterv1alpha1.SubjectAgent
}

// clusterEnrollments 返回 Cluster 的命名空间里未完结的 Enrollment。
func (r *EnrollmentReconciler) clusterEnrollments(ctx context.Context, o client.Object) []reconcile.Request {
	var list clusterv1alpha1.EnrollmentList
	if err := r.List(ctx, &list, client.InNamespace(clusterv1alpha1.NamespaceName(o.GetName()))); err != nil {
		logf.FromContext(ctx).Error(err, "list enrollments of cluster", "cluster", o.GetName())
		return nil
	}
	var out []reconcile.Request
	for i := range list.Items {
		if e := &list.Items[i]; !terminal(e) && isAgentEnrollment(e) {
			out = append(out, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: e.Namespace, Name: e.Name}})
		}
	}
	return out
}
