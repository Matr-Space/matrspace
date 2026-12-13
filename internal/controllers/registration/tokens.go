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
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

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

// denial 是一个拒绝：Enrollment 置 Denied，原因与说明写进 status。verified 不为空时，拒绝发生在请求证明过自己持有
// 这个集群的凭据之后，取值是随 Denied 一起写的条件 ConditionCredentialVerified 的 reason（见 retention）。
type denial struct {
	reason, message string
	verified        string
}

func deny(reason, format string, args ...any) *denial {
	return &denial{reason: reason, message: fmt.Sprintf(format, args...)}
}

// after 记下拒绝发生在请求以 how（Credential* 之一）证明过凭据之后，返回 d。
func (d *denial) after(how string) *denial {
	d.verified = how
	return d
}

// consumption 是令牌与正在处理的 Enrollment 的关系。
type consumption int

const (
	// notConsumed：令牌还没有被消费。
	notConsumed consumption = iota
	// consumedHere：令牌被这个 Enrollment 对象（同一 UID）消费了。
	consumedHere
	// consumedEarlier：令牌被同一请求（同一请求 ID、同一把钥匙）的另一个 Enrollment 对象消费了：消费它的那个完结、
	// 被回收（或被删除）之后，网关按同一个确定的名字重建了它。
	consumedEarlier
)

// tokenCheck 是核对通过的令牌。
type tokenCheck struct {
	secret *corev1.Secret
	record token.Record
	// by 是令牌与这个 Enrollment 的关系。consumedHere 时不再核对有效期、失败计数与新旧：消费发生在有效期之内，
	// 人工批准可能晚于令牌到期，令牌控制器在消费它的 Enrollment 完结之前不删它（TokenReconciler）。吊销时刻对
	// 任何关系都核对（检查点 1 的复核 S1）。
	by consumption
	// factsChanged 只在 consumedEarlier 时有意义：重建的请求上报的事实与原请求签发时不同，要平台管理员批准。
	factsChanged bool
	// keyVerified 只在 consumedEarlier 时有意义：重建的请求的 CSR 验过了，请求方持有消费记录里那把公钥对应的私钥。
	// 在此之前，认定“同一请求”凭的只是令牌密文、请求 ID 与 spec.publicKey 的指纹，后两者都不是秘密。
	keyVerified bool
}

// requestKeyFingerprint 返回 Enrollment 提交的公钥（spec.publicKey 的 SubjectPublicKeyInfo DER）的指纹，与注解
// token.AnnotationConsumedByKey 同一写法。spec.publicKey 不是单个 PUBLIC KEY 块时为空：这样的请求过不了 CSR 核对，
// 也认领不了任何令牌。
func requestKeyFingerprint(e *clusterv1alpha1.Enrollment) string {
	if len(e.Spec.PublicKey) > MaxCSRLength {
		return ""
	}
	spki, err := singlePEM(e.Spec.PublicKey, "PUBLIC KEY")
	if err != nil {
		return ""
	}
	return publicKeyFingerprint(spki)
}

// consumedByRequest 报告令牌 s 是否已被 e 这个请求消费：请求 ID 与公钥指纹都与消费记录相同。只比请求 ID 不够：
// 请求 ID 不是秘密，见 token.AnnotationConsumedByKey。同一请求的不同 Enrollment 对象（回收后重建）这里不区分，
// 由 consumptionOf 按 UID 区分。
func consumedByRequest(s *corev1.Secret, e *clusterv1alpha1.Enrollment) bool {
	fp := requestKeyFingerprint(e)
	return token.ConsumedBy(s) == e.Spec.RequestID && fp != "" && token.ConsumedByKey(s) == fp
}

// consumptionOf 报告已被 e 这个请求消费的令牌 s 是被 e 这个对象本身消费的，还是被同一请求先前的另一个对象。
// 消费记录里没有 UID（不该出现：UID 与请求 ID 在同一次更新里写入）时按“先前的对象”处理，那条路更严。
func consumptionOf(s *corev1.Secret, e *clusterv1alpha1.Enrollment) consumption {
	if uid := token.ConsumedByUID(s); uid != "" && uid == string(e.UID) {
		return consumedHere
	}
	return consumedEarlier
}

// checkToken 核对 Enrollment e 用的令牌（e 在集群 c 的命名空间里）。顺序有讲究：先比哈希，比对失败计入令牌的
// 失败计数，不论令牌属于哪个集群、有没有被消费；哈希对上之后才核对种类、集群与消费状态，这些拒绝不计失败。
//
// 返回拒绝时，第一个返回值只在令牌已被 e 这个对象消费时不为空：这个拒绝结束了一次消费，调用方先把结果写在令牌上
// （settle），再把 Enrollment 置为 Denied。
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
	tc := &tokenCheck{secret: &s, record: rec}
	switch consumer := token.ConsumedBy(&s); {
	case consumer == "":
	case consumedByRequest(&s, e):
		tc.by = consumptionOf(&s, e)
	case consumer == e.Spec.RequestID:
		// 同一个请求 ID 换了一把钥匙：合法的 agent 重试用的是身份 Secret 里存着的同一把，这只能是拿到令牌明文的人
		// 在消费它的 Enrollment 被回收之后重放，或者失守的网关另建了一个同请求 ID 的 Enrollment。
		r.warn(c, EventTokenReplayed, "enrollment %s/%s reuses consumed token %s and request ID %s with a different public key",
			e.Namespace, e.Name, rec.ID, e.Spec.RequestID)
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"the token has already been used by a request with this ID but a different public key"), nil
	default:
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"the token has already been used by another request"), nil
	}

	// “吊销并要求重新入网”之后，之前签出的令牌一并作废（RFC 0002 §4.5）：吊销针对的是泄漏的怀疑，这时还在外面的
	// 令牌同样可疑。已被消费的也一样（检查点 1 的复核 S1）：消费不是签发，吊销之后凭吊销之前的令牌签出的证书，
	// 生效时间被夹到 certificatesNotBefore 之后，网关的复查拦不住它，泄漏的私钥就这样拿回了一张有效证书。合法的
	// agent 在吊销之后本来就要凭新签的令牌重新入网，崩溃重试不受影响。
	if issuedBeforeRevocation(rec, c) {
		if tc.by == consumedHere {
			return tc, deny(clusterv1alpha1.EnrollmentReasonCertificateRevoked,
				"the cluster's certificates were revoked (certificatesNotBefore %s) after this request consumed a token issued at %s; enroll again with a token issued after the revocation",
				certificatesNotBefore(c).UTC().Format(time.RFC3339), rec.IssuedAt.UTC().Format(time.RFC3339)), nil
		}
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid,
			"the token was issued at %s, before the cluster's certificates were revoked (certificatesNotBefore %s); issue a new token",
			rec.IssuedAt.UTC().Format(time.RFC3339), certificatesNotBefore(c).UTC().Format(time.RFC3339)), nil
	}

	switch tc.by {
	case consumedHere:
		// 令牌上已记着 Denied（上次写终态 status 失败）的，照常往下走：导致拒绝的条件没变时重新得出同一个拒绝与原因，
		// 变了的话 reconcileWithToken 在批准之前照旧拒绝（拒绝是终局）。
		return tc, nil, nil
	case consumedEarlier:
		if d, err := r.recreatedRequest(ctx, e, c, tc, now); err != nil || d != nil {
			return nil, d, err
		}
		return tc, nil, nil
	}

	if !now.Before(rec.ExpiresAt) {
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token expired at %s", rec.ExpiresAt.UTC().Format(time.RFC3339)), nil
	}
	// 计数注解写坏了按已满处理：它只由控制器写，写坏了说明有人动过它。
	failures, ferr := token.Failures(&s)
	if ferr != nil {
		failures = token.MaxFailures
	}
	if failures >= token.MaxFailures {
		return nil, deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token was invalidated after repeated mismatches"), nil
	}
	if d, err := r.superseded(ctx, rec, &s); err != nil || d != nil {
		return nil, d, err
	}
	return tc, nil, nil
}

// recreatedRequest 核对回收之后重建的同一请求（检查点 1 的复核 S2）。重建的 Enrollment 从 decision Pending 起步，
// 照常处理的话，平台管理员对原来那个写的 Denied 就落空了，换一份上报的事实（例如从拒绝说明里学到的值）还能绕过
// Automatic 下的拦截。所以它只在下面都成立时才当作 agent 的重试（RFC 0002 §4.2 第 5–10 步之后的说明：崩溃或断网
// 之后凭同一个请求 ID 与密钥重试，不需要新令牌）：
//
//   - 原请求的结果是 Issued：被拒绝过的一律 TokenAlreadyUsed，拒绝是终局；没有结果（原对象在完结之前被删）的
//     也不受理，删掉一个待批准的请求就是不要它；
//   - 令牌仍然有效：没到期、没被同一集群同一种类的新令牌取代（吊销已由调用方核对）。原请求消费时令牌有效就够了，
//     重试是这次消费的延续，不能比令牌活得更久；
//
// 身份记录的核对（原请求签出的证书从未被用过，见 reconcileWithToken）与上报事实的比对（不同就要人工批准，
// tokenCheck.factsChanged）由调用方接着做。
func (r *EnrollmentReconciler) recreatedRequest(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, tc *tokenCheck, now time.Time) (*denial, error) {
	switch token.OutcomeOf(tc.secret) {
	case token.OutcomeIssued:
	case token.OutcomeDenied:
		r.warn(c, EventTokenReplayed, "enrollment %s/%s re-submits request %s, which consumed token %s and was denied",
			e.Namespace, e.Name, e.Spec.RequestID, tc.record.ID)
		return deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"an earlier enrollment of this request consumed the token and was denied; a denial is final, enroll with a new token"), nil
	default:
		r.warn(c, EventTokenReplayed, "enrollment %s/%s re-submits request %s, whose earlier enrollment consumed token %s and was removed before it completed",
			e.Namespace, e.Name, e.Spec.RequestID, tc.record.ID)
		return deny(clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed,
			"an earlier enrollment of this request consumed the token and was removed before it completed; enroll with a new token"), nil
	}
	if !now.Before(tc.record.ExpiresAt) {
		return deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token expired at %s", tc.record.ExpiresAt.UTC().Format(time.RFC3339)), nil
	}
	if d, err := r.superseded(ctx, tc.record, tc.secret); err != nil || d != nil {
		return d, err
	}
	tc.factsChanged = token.ConsumedReported(tc.secret) != token.ReportedDigest(e.Spec.Reported)
	return nil, nil
}

// superseded 在同一集群、同一种类有更新的令牌时返回拒绝。
func (r *EnrollmentReconciler) superseded(ctx context.Context, rec token.Record, s *corev1.Secret) (*denial, error) {
	newer, err := r.newerToken(ctx, rec, s)
	if err != nil {
		return nil, err
	}
	if newer != "" {
		return deny(clusterv1alpha1.EnrollmentReasonTokenInvalid, "the token was superseded by a newer %s token", rec.Kind), nil
	}
	return nil, nil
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

// issuedBeforeRevocation 报告令牌是否签发于集群 c 的 certificatesNotBefore 之前。certificatesNotBefore 按秒存
// （metav1.Time）、向下截断，令牌的签发时刻是纳秒精度，所以在同一个 hub 时钟下，吊销之后签出的令牌不会被误判；
// 网关副本之间的时钟偏差可能让吊销后一瞬间签出的令牌被拒，拒绝说明里让平台管理员重签一枚。
func issuedBeforeRevocation(rec token.Record, c *clusterv1alpha1.Cluster) bool {
	cnb := certificatesNotBefore(c)
	return cnb != nil && rec.IssuedAt.Before(*cnb)
}

// consume 把令牌原子地标记为由 Enrollment e（请求 ID、公钥指纹 keyFingerprint）消费：更新带着读出时的
// resourceVersion，并发的请求里只有一个写得进，其余得到 Conflict，重排后读到别人的消费记录，按 TokenAlreadyUsed
// 拒绝（RFC 0002 §4.2 第 7 步）。消费记录的各项（请求 ID、公钥、对象 UID、上报事实的摘要、当时的批准方式，见
// token.AnnotationConsumedByUID）在同一次更新里写入：分开写的话，两次写之间的崩溃会留下一条认领不了、也判断不了
// 的半截记录。成功后 tc 换成写入后的 Secret，同一次处理里接着写结果（settle）不必重读。
func (r *EnrollmentReconciler) consume(ctx context.Context, e *clusterv1alpha1.Enrollment, c *clusterv1alpha1.Cluster, tc *tokenCheck, keyFingerprint string) error {
	cp := tc.secret.DeepCopy()
	if cp.Annotations == nil {
		cp.Annotations = map[string]string{}
	}
	cp.Annotations[token.AnnotationConsumedBy] = e.Spec.RequestID
	cp.Annotations[token.AnnotationConsumedByKey] = keyFingerprint
	cp.Annotations[token.AnnotationConsumedByUID] = string(e.UID)
	cp.Annotations[token.AnnotationConsumedReported] = token.ReportedDigest(e.Spec.Reported)
	cp.Annotations[token.AnnotationConsumedApproval] = string(approvalMode(c))
	delete(cp.Annotations, token.AnnotationOutcome)
	if err := r.Update(ctx, cp, client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("consume token %s: %w", tc.secret.Name, err)
	}
	tc.secret, tc.by = cp, consumedHere
	return nil
}

// settle 把消费了令牌的请求的结果写在令牌上（带读出时的 resourceVersion）：Issued 或 Denied。结果先于 Enrollment
// 的终态 status 写入：Enrollment 完结、被回收之后，令牌上的结果是判断“按同一个名字重建的请求能不能当重试”的唯一
// 凭据（检查点 1 的复核 S2；网关能写 Enrollment 的 status，写不了令牌注解）。已记为 Denied 的不再改：拒绝是终局。
func (r *EnrollmentReconciler) settle(ctx context.Context, tc *tokenCheck, outcome token.Outcome) error {
	switch token.OutcomeOf(tc.secret) {
	case outcome:
		return nil
	case token.OutcomeDenied:
		return fmt.Errorf("token %s already records that its request was denied", tc.secret.Name)
	}
	cp := tc.secret.DeepCopy()
	if cp.Annotations == nil {
		cp.Annotations = map[string]string{}
	}
	cp.Annotations[token.AnnotationOutcome] = string(outcome)
	if err := r.Update(ctx, cp, client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("record outcome %s on token %s: %w", outcome, tc.secret.Name, err)
	}
	tc.secret = cp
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
//   - 未消费的：到期、失败满 MaxFailures 次、被同一集群同一种类的新令牌取代、Cluster 已不存在（或同名重建）、签发
//     早于 Cluster 的 certificatesNotBefore（吊销之前签出）时删除；
//   - 已消费的：到期之后、签发早于 certificatesNotBefore 或 Cluster 已不存在时，等消费它的 Enrollment 完结
//     （Issued、Denied 或已回收）即删除。不立即删，是因为人工批准可能晚于令牌到期，那个 Enrollment 每次处理都要
//     重新读令牌核对消费记录；到期之前不删，是因为令牌上记着请求的结果，回收之后重建的同一请求靠它判断能不能
//     当重试（被拒绝过的一律不受理）。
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

	if token.ConsumedBy(&s) != "" {
		void, why, err := r.consumedTokenVoid(ctx, rec)
		if err != nil {
			return ctrl.Result{}, err
		}
		if !void && now.Before(rec.ExpiresAt) {
			return ctrl.Result{RequeueAfter: rec.ExpiresAt.Sub(now)}, nil
		}
		pending, err := r.consumerPending(ctx, &s, rec)
		if err != nil {
			return ctrl.Result{}, err
		}
		if pending {
			return ctrl.Result{RequeueAfter: consumerRecheck}, nil
		}
		if !void {
			why = "expired"
		}
		log.Info("deleting consumed token", "secret", s.Name, "why", why)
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
	case issuedBeforeRevocation(rec, &c):
		log.Info("deleting token issued before the cluster's certificates were revoked", "secret", s.Name, "cluster", rec.Cluster)
		return ctrl.Result{}, deleteToken(ctx, r.Client, &s)
	}
	return ctrl.Result{RequeueAfter: rec.ExpiresAt.Sub(now)}, nil
}

// consumedTokenVoid 报告已消费的令牌 rec 是否已经不必等到期：Cluster 已不存在（或同名重建、进入删除），或令牌签发
// 早于 Cluster 的 certificatesNotBefore。后一种不立即删的话，令牌会在吊销之后一直留到到期（至多 7 天），这期间
// 回收后按同一个名字重建的请求还能凭它认领“已被本请求消费”（检查点 1 的复核 S1；Enrollment 控制器另外拒绝
// 这样的请求，删令牌是第二道）。Cluster 不经缓存读，理由同 reconcile 里的未消费令牌。
func (r *TokenReconciler) consumedTokenVoid(ctx context.Context, rec token.Record) (bool, string, error) {
	var c clusterv1alpha1.Cluster
	switch err := r.APIReader.Get(ctx, client.ObjectKey{Name: rec.Cluster}, &c); {
	case apierrors.IsNotFound(err):
		return true, "cluster removed", nil
	case err != nil:
		return false, "", fmt.Errorf("get cluster %s: %w", rec.Cluster, err)
	case string(c.UID) != rec.ClusterUID || !c.DeletionTimestamp.IsZero():
		return true, "cluster removed", nil
	case issuedBeforeRevocation(rec, &c):
		return true, "issued before the cluster's certificates were revoked", nil
	}
	return false, "", nil
}

// consumerPending 报告消费了令牌 s 的那个 Enrollment（同一请求 ID、同一把钥匙）是否还没有完结。
func (r *TokenReconciler) consumerPending(ctx context.Context, s *corev1.Secret, rec token.Record) (bool, error) {
	var list clusterv1alpha1.EnrollmentList
	if err := r.Client.List(ctx, &list, client.InNamespace(clusterv1alpha1.NamespaceName(rec.Cluster))); err != nil {
		return false, fmt.Errorf("list enrollments of cluster %s: %w", rec.Cluster, err)
	}
	for i := range list.Items {
		e := &list.Items[i]
		if e.Spec.TokenID == rec.ID && consumedByRequest(s, e) && !terminal(e) {
			return true, nil
		}
	}
	return false, nil
}

// clusterTokens 返回集群 o 的令牌（按集群标签，经令牌缓存）：Cluster 写了吊销时刻、进入删除或被删时及时回收，
// 不等各自到期。
func (r *TokenReconciler) clusterTokens(ctx context.Context, o client.Object) []reconcile.Request {
	var list corev1.SecretList
	if err := r.Tokens.List(ctx, &list, client.InNamespace(names.RegistrationNamespace),
		client.MatchingLabels{token.LabelCluster: o.GetName()}); err != nil {
		logf.FromContext(ctx).Error(err, "list tokens of cluster", "cluster", o.GetName())
		return nil
	}
	out := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		if s := &list.Items[i]; token.IsTokenSecret(s) {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(s)})
		}
	}
	return out
}
