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

package token

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 令牌 Secret 的格式（多集群规格 MC-05“存放”）：matr-registration/jt-<标识>，网关创建，注册控制器比对、
// 消费与作废。
const (
	// SecretType 是令牌 Secret 的类型。准入策略 matr-registration-secrets 只许网关建这种类型、jt- 开头的 Secret。
	SecretType corev1.SecretType = "matrspace.com/join-token"
	// SecretNamePrefix 是令牌 Secret 名的前缀，后接令牌标识。
	SecretNamePrefix = "jt-"

	// LabelKind 的值是令牌种类（join、recovery）；主机令牌的同名标签值是 host（生命周期规格 L-7）。
	LabelKind = "registration.matrspace.com/kind"
	// LabelCluster 是集群名，与 Cluster 的命名空间等对象上的同名标签相同；集群删除时按它清理令牌。
	LabelCluster = clusterv1alpha1.LabelClusterName

	// AnnotationConsumedBy 是消费了这枚令牌的请求 ID；为空表示未消费。只由注册控制器以带 resourceVersion
	// 前置条件的更新写入。
	AnnotationConsumedBy = "registration.matrspace.com/consumed-by"
	// AnnotationConsumedByKey 是消费了这枚令牌的请求所提交的公钥：spec.publicKey 的 SubjectPublicKeyInfo DER 的
	// "sha256:<64 位小写十六进制>"。与 AnnotationConsumedBy 在同一次更新里写入。
	//
	// 消费绑定到（请求 ID, 公钥）两者，而不只是请求 ID：请求 ID 不是秘密（写在 hub 上 Enrollment 的 spec 里），
	// 只凭它认领“已被我消费”的话，拿到令牌明文的人在消费它的 Enrollment 被回收之后、令牌到期之前，用同一个
	// 请求 ID 换一把自己的钥匙就能再签一张（失守的网关更可以随时另建一个同请求 ID 的 Enrollment），一次性就
	// 落空了（RFC 0002 §4.2 第 7 步）。合法的 agent 重试用的是身份 Secret 里存着的同一把钥匙，不受影响。
	AnnotationConsumedByKey = "registration.matrspace.com/consumed-by-key"
	// AnnotationConsumedByUID 是消费了这枚令牌的那个 Enrollment 对象的 metadata.uid；AnnotationConsumedReported 是
	// 它当时的 spec.reported 的摘要（ReportedDigest）；AnnotationConsumedApproval 是消费时 Cluster 的批准方式
	// （Manual 或 Automatic）。三者与 AnnotationConsumedBy、AnnotationConsumedByKey 在同一次更新里写入。
	//
	// 只凭（请求 ID, 公钥）认领“已被本请求消费”，分不清消费它的那个 Enrollment 与回收之后按同一个确定名字重建的
	// 那个：重建的对象从 decision Pending 起步，平台管理员对原来那个写的 Denied 就落空了，换一份上报的事实还能
	// 绕过 Automatic 下的拦截（检查点 1 的复核 S2）。记下 UID 与上报事实的摘要之后，重建的请求只在原请求已签发、
	// 上报的事实也相同时才当作 agent 的重试（RFC 0002 §4.2 第 5–10 步之后的说明）。批准方式记在令牌上而不是只看
	// Enrollment 的 status：网关对 enrollments/status 有写权限，令牌注解只有注册控制器能写；Manual 时到达的请求
	// 之后把 Cluster 改成 Automatic 也不会被自动批准（S5）。
	AnnotationConsumedByUID    = "registration.matrspace.com/consumed-by-uid"
	AnnotationConsumedReported = "registration.matrspace.com/consumed-reported"
	AnnotationConsumedApproval = "registration.matrspace.com/consumed-approval"
	// AnnotationOutcome 是消费了这枚令牌的请求的结果（Outcome）：Issued 或 Denied；为空表示还没有结果。注册控制器
	// 在把 Enrollment 写成终态之前写它（带 resourceVersion 前置条件），Denied 写入之后不再改：拒绝是终局。
	AnnotationOutcome = "registration.matrspace.com/outcome"
	// AnnotationFailures 是比对失败的次数（十进制）；只由注册控制器写。
	AnnotationFailures = "registration.matrspace.com/failures"

	// data 的键。
	KeyCluster    = "cluster"
	KeyClusterUID = "clusterUID"
	KeyClusterID  = "clusterID"
	KeySecretHash = "secretHash"
	KeyExpiresAt  = "expiresAt"
	KeyIssuedBy   = "issuedBy"
	KeyIssuedAt   = "issuedAt"

	// MaxFailures 是比对失败的上限：满这么多次，令牌即作废（RFC 0002 §4.2 第 7 步）。
	MaxFailures = 5

	// DefaultTTL 与 MaxTTL 是令牌有效期的默认值与上限（RFC 0002 §4.2 第 2 步；网关参数 --join-token-max-ttl
	// 只能更短）。这两个期限由人签发后再用，测试构建里不压缩（internal/timescale 的“不经过 Scale”一栏）。
	DefaultTTL = 24 * time.Hour
	MaxTTL     = 7 * 24 * time.Hour
)

// SecretName 返回存放标识为 id 的令牌哈希的 Secret 名 jt-<标识>。
func SecretName(id string) string { return SecretNamePrefix + id }

// Record 是令牌 Secret 里记的事实。时刻在 data 里写成 RFC 3339（UTC，纳秒精度：同一秒里签出的两枚令牌也分得出
// 先后，见 Newer）。
type Record struct {
	// Kind 是令牌种类，记在标签 LabelKind 上。
	Kind Kind
	// ID 是令牌标识，Secret 名由它得出。
	ID string
	// Cluster、ClusterUID 与 ClusterID 是签发时的平台 Cluster：名字、metadata.uid 与 spec.clusterID。
	// 注册控制器核对三者都与 Enrollment 所在命名空间的 Cluster 一致：同名重建的 Cluster 用不了旧令牌
	// （决定 K-73）。
	Cluster, ClusterUID, ClusterID string
	// SecretHash 是密文的哈希（HashSecret）。
	SecretHash string
	// ExpiresAt 是到期时刻；IssuedAt 是签发时刻。
	ExpiresAt, IssuedAt time.Time
	// IssuedBy 是签发者（平台用户名），只作审计与展示。
	IssuedBy string
}

// NewRecord 由一枚新令牌与签发时的 Cluster 组装 Record；有效期 ttl 由调用方按 DefaultTTL、MaxTTL 与网关参数取定。
func NewRecord(t Token, c *clusterv1alpha1.Cluster, issuedBy string, issuedAt time.Time, ttl time.Duration) Record {
	return Record{
		Kind: t.Kind, ID: t.ID,
		Cluster: c.Name, ClusterUID: string(c.UID), ClusterID: c.Spec.ClusterID,
		SecretHash: t.Hash(),
		IssuedAt:   issuedAt.UTC(), ExpiresAt: issuedAt.Add(ttl).UTC(),
		IssuedBy: issuedBy,
	}
}

// Validate 核对 Record 自洽。
func (r Record) Validate() error {
	switch {
	case !r.Kind.Valid():
		return fmt.Errorf("unknown token kind %q", r.Kind)
	case !ValidID(r.ID):
		return errors.New("invalid token id")
	case names.ValidateClusterName(r.Cluster) != nil:
		return fmt.Errorf("invalid cluster name %q", r.Cluster)
	case r.ClusterUID == "":
		return errors.New("cluster UID is empty")
	case r.ClusterID == "":
		return errors.New("cluster ID is empty")
	case !ValidHash(r.SecretHash):
		return errors.New("secret hash is not sha256:<64 hex digits>")
	case r.IssuedAt.IsZero() || r.ExpiresAt.IsZero():
		return errors.New("issuedAt and expiresAt are required")
	case !r.ExpiresAt.After(r.IssuedAt):
		return errors.New("expiresAt is not after issuedAt")
	}
	return nil
}

// Secret 返回网关要创建的令牌 Secret。不带任何注解：消费与失败计数的注解只由注册控制器写，准入策略拒绝网关
// 建带 registration.matrspace.com/ 注解的 Secret。
func (r Record) Secret() (*corev1.Secret, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: names.RegistrationNamespace,
			Name:      SecretName(r.ID),
			Labels:    map[string]string{LabelCluster: r.Cluster, LabelKind: string(r.Kind)},
		},
		Type: SecretType,
		Data: map[string][]byte{
			KeyCluster:    []byte(r.Cluster),
			KeyClusterUID: []byte(r.ClusterUID),
			KeyClusterID:  []byte(r.ClusterID),
			KeySecretHash: []byte(r.SecretHash),
			KeyExpiresAt:  []byte(r.ExpiresAt.UTC().Format(time.RFC3339Nano)),
			KeyIssuedBy:   []byte(r.IssuedBy),
			KeyIssuedAt:   []byte(r.IssuedAt.UTC().Format(time.RFC3339Nano)),
		},
	}, nil
}

// IsTokenSecret 报告 s 是不是 join token 或恢复令牌的 Secret（按类型与名字前缀；不核对内容）。
func IsTokenSecret(s *corev1.Secret) bool {
	return s.Type == SecretType && strings.HasPrefix(s.Name, SecretNamePrefix)
}

// RecordFromSecret 从令牌 Secret 读回 Record，并逐项核对：类型、名字与标识、种类标签、集群标签与 data 里的集群
// 一致、哈希格式、时刻。任何一项不对都返回错误：注册控制器把它当作令牌无效，不猜。
func RecordFromSecret(s *corev1.Secret) (Record, error) {
	if s.Type != SecretType {
		return Record{}, fmt.Errorf("secret type is %q, want %q", s.Type, SecretType)
	}
	id, ok := strings.CutPrefix(s.Name, SecretNamePrefix)
	if !ok || !ValidID(id) {
		return Record{}, fmt.Errorf("secret name %q is not %s<token id>", s.Name, SecretNamePrefix)
	}
	r := Record{
		Kind:       Kind(s.Labels[LabelKind]),
		ID:         id,
		Cluster:    string(s.Data[KeyCluster]),
		ClusterUID: string(s.Data[KeyClusterUID]),
		ClusterID:  string(s.Data[KeyClusterID]),
		SecretHash: string(s.Data[KeySecretHash]),
		IssuedBy:   string(s.Data[KeyIssuedBy]),
	}
	if l := s.Labels[LabelCluster]; l != r.Cluster {
		return Record{}, fmt.Errorf("label %s=%q does not match data.%s=%q", LabelCluster, l, KeyCluster, r.Cluster)
	}
	var err error
	if r.ExpiresAt, err = time.Parse(time.RFC3339Nano, string(s.Data[KeyExpiresAt])); err != nil {
		return Record{}, fmt.Errorf("data.%s: %w", KeyExpiresAt, err)
	}
	if r.IssuedAt, err = time.Parse(time.RFC3339Nano, string(s.Data[KeyIssuedAt])); err != nil {
		return Record{}, fmt.Errorf("data.%s: %w", KeyIssuedAt, err)
	}
	if err := r.Validate(); err != nil {
		return Record{}, err
	}
	return r, nil
}

// ConsumedBy 返回消费了令牌的请求 ID；未消费时为空。
func ConsumedBy(s *corev1.Secret) string { return s.Annotations[AnnotationConsumedBy] }

// ConsumedByKey 返回消费了令牌的请求所提交公钥的指纹（AnnotationConsumedByKey）；未消费时为空。
func ConsumedByKey(s *corev1.Secret) string { return s.Annotations[AnnotationConsumedByKey] }

// ConsumedByUID 返回消费了令牌的 Enrollment 对象的 UID（AnnotationConsumedByUID）；未消费时为空。
func ConsumedByUID(s *corev1.Secret) string { return s.Annotations[AnnotationConsumedByUID] }

// ConsumedReported 返回消费时 Enrollment 的 spec.reported 的摘要（AnnotationConsumedReported）；未消费时为空。
func ConsumedReported(s *corev1.Secret) string { return s.Annotations[AnnotationConsumedReported] }

// ConsumedApproval 返回消费时 Cluster 的批准方式（AnnotationConsumedApproval）；未消费时为空。
func ConsumedApproval(s *corev1.Secret) clusterv1alpha1.RegistrationApproval {
	return clusterv1alpha1.RegistrationApproval(s.Annotations[AnnotationConsumedApproval])
}

// Outcome 是消费了令牌的请求的结果（AnnotationOutcome）。
type Outcome string

const (
	// OutcomeIssued：消费了令牌的请求签出了证书。
	OutcomeIssued Outcome = "Issued"
	// OutcomeDenied：消费了令牌的请求在消费之后被拒绝（平台管理员的 Denied、kube-system UID 不符、吊销等）。
	OutcomeDenied Outcome = "Denied"
)

// OutcomeOf 返回令牌上记的结果；没有结果（含未消费）时为空。注解的值不是两者之一时按 Denied 处理：它只由注册
// 控制器写，写坏了说明有人动过它，往拒绝的一边猜。
func OutcomeOf(s *corev1.Secret) Outcome {
	switch v, ok := s.Annotations[AnnotationOutcome]; {
	case !ok || v == "":
		return ""
	case Outcome(v) == OutcomeIssued:
		return OutcomeIssued
	default:
		return OutcomeDenied
	}
}

// ReportedDigest 返回 Enrollment 的 spec.reported 的摘要："sha256:<64 位小写十六进制>"，对象是 f 的 JSON 编码
// （encoding/json，按结构体字段的固定顺序；f 为空时编码为 null）。只用于比较同一请求前后两次上报的事实是否
// 相同（AnnotationConsumedReported），不需要跨语言的规范化。
func ReportedDigest(f *clusterv1alpha1.EnrollmentFacts) string {
	data, err := json.Marshal(f)
	if err != nil {
		// EnrollmentFacts 只有字符串、整数与字符串切片，编码不会失败；万一失败，给一个与任何正常摘要都不同的值。
		return hashPrefix + "unencodable"
	}
	sum := sha256.Sum256(data)
	return hashPrefix + hex.EncodeToString(sum[:])
}

// Failures 返回比对失败的次数。注解不存在时为 0；值不是非负十进制整数时返回错误（调用方按已作废处理：
// 这个注解只由控制器写，写坏了说明有人动过它）。
func Failures(s *corev1.Secret) (int, error) {
	v, ok := s.Annotations[AnnotationFailures]
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("annotation %s=%q is not a non-negative integer", AnnotationFailures, v)
	}
	return n, nil
}

// Newer 报告令牌 a 是否比 b 签发得晚：先比签发时刻，相同时比 Secret 的创建时刻，再相同时比标识（只为全序，
// 两枚令牌不会同时满足前两项相等，除非时钟回拨）。“每个集群同一种令牌至多一个有效，签发新的即作废旧的”按它
// 判定新旧（RFC 0002 §4.2 第 2 步）。
func Newer(a Record, aCreated metav1.Time, b Record, bCreated metav1.Time) bool {
	if !a.IssuedAt.Equal(b.IssuedAt) {
		return a.IssuedAt.After(b.IssuedAt)
	}
	if !aCreated.Equal(&bCreated) {
		return aCreated.After(bCreated.Time)
	}
	return a.ID > b.ID
}
