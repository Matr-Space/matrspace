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
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Kind 是集群入网令牌的种类。值也是令牌 Secret 上标签 LabelKind 的值。
type Kind string

const (
	// KindJoin 是 join token：首次入网（Initial 类 Enrollment，RFC 0002 §4.2）。
	KindJoin Kind = "join"
	// KindRecovery 是恢复令牌：断连期间证书过期后重走入网（Recovery 类 Enrollment，RFC 0002 §4.6 路径二）。
	KindRecovery Kind = "recovery"
)

// 线格式的固定部分。
const (
	// JoinPrefix 与 RecoveryPrefix 是两种令牌的前缀（决定 K-3；登记表见包文档）。
	JoinPrefix     = "mjt1."
	RecoveryPrefix = "mrc1."

	// IDLength 是令牌公开标识的长度，字符集 [a-z0-9]。
	IDLength = 10
	// SecretBytes 是密文的随机字节数；SecretLength 是它的 base64url（无填充）长度。
	SecretBytes  = 32
	SecretLength = 43

	// maxLength 是令牌串的最大长度：前缀、至多 50 个字符的集群名、标识、密文与三个点。先按它截断，
	// 解析不受外来超长输入的拖累。
	maxLength = len(JoinPrefix) + clusterv1alpha1.MaxClusterNameLength + 1 + IDLength + 1 + SecretLength

	// hashPrefix 是令牌哈希的前缀，与 Enrollment 的 spec.tokenSecretHash 的格式一致。
	hashPrefix = "sha256:"
)

// Valid 报告 k 是不是两种令牌之一。
func (k Kind) Valid() bool { return k == KindJoin || k == KindRecovery }

// Prefix 返回 k 的前缀；k 无效时返回空串。
func (k Kind) Prefix() string {
	switch k {
	case KindJoin:
		return JoinPrefix
	case KindRecovery:
		return RecoveryPrefix
	}
	return ""
}

// EnrollmentType 返回凭这种令牌建的 Enrollment 的类型：join 对 Initial，恢复令牌对 Recovery。令牌种类与
// Enrollment 类型不符时，注册控制器按令牌无效拒绝（多集群规格 MC-05 第 2 步）。
func (k Kind) EnrollmentType() clusterv1alpha1.EnrollmentType {
	switch k {
	case KindJoin:
		return clusterv1alpha1.EnrollmentInitial
	case KindRecovery:
		return clusterv1alpha1.EnrollmentRecovery
	}
	return ""
}

// enrollmentPurpose 是 Enrollment 名里表示用途的一段。
func (k Kind) enrollmentPurpose() string {
	if k == KindRecovery {
		return "recovery"
	}
	return "initial"
}

// Token 是一枚 join token 或恢复令牌。
//
// 密文不导出：Token 只经 Encode 变回明文（签发时给用户的那一次），String、MarshalLog 与 %v 一律打码，
// 免得令牌经日志、错误或结构化字段泄漏（hub 上不留明文，RFC 0002 §4.2 第 2 步）。
type Token struct {
	// Kind 是令牌种类。
	Kind Kind
	// Cluster 是平台 Cluster 的名字（DNS 标签，至多 50 个字符）。
	Cluster string
	// ID 是公开标识：10 个 [a-z0-9]。
	ID string

	secret string
}

// New 为集群 cluster 生成一枚新令牌：标识与密文都取自 crypto/rand。
func New(kind Kind, cluster string) (Token, error) {
	if !kind.Valid() {
		return Token{}, fmt.Errorf("unknown token kind %q", kind)
	}
	if err := names.ValidateClusterName(cluster); err != nil {
		return Token{}, err
	}
	id, err := newID()
	if err != nil {
		return Token{}, err
	}
	raw := make([]byte, SecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return Token{}, fmt.Errorf("generate token secret: %w", err)
	}
	return Token{Kind: kind, Cluster: cluster, ID: id, secret: base64.RawURLEncoding.EncodeToString(raw)}, nil
}

// idAlphabet 是标识的字符集。
const idAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// newID 生成 IDLength 个均匀分布的 [a-z0-9]：拒绝采样，丢掉 ≥ 252（36 的最大整数倍）的字节，避免取模偏差。
func newID() (string, error) {
	const limit = 256 - 256%len(idAlphabet)
	out := make([]byte, 0, IDLength)
	buf := make([]byte, 2*IDLength)
	for len(out) < IDLength {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate token id: %w", err)
		}
		for _, b := range buf {
			if int(b) < limit && len(out) < IDLength {
				out = append(out, idAlphabet[int(b)%len(idAlphabet)])
			}
		}
	}
	return string(out), nil
}

var idRE = regexp.MustCompile(`^[a-z0-9]{10}$`)

// ValidID 报告 id 是不是合规的令牌标识。
func ValidID(id string) bool { return idRE.MatchString(id) }

// strictSecret 解码密文：只接受规范编码（多余的比特必须为 0），一串字节只有一种写法，哈希因此唯一。
var strictSecret = base64.RawURLEncoding.Strict()

// ErrMalformed 是解析失败的错误；错误文本只说哪一段不对，从不带出令牌内容。
var ErrMalformed = errors.New("malformed enrollment token")

// Parse 严格解析一枚 join token 或恢复令牌：前缀、集群名（DNS 标签，至多 50 个字符）、10 位标识、43 个字符的
// 规范 base64url 密文（解码后恰为 32 字节），多一个字符、少一段都拒绝。令牌来自 agent，是不可信输入；错误里
// 不带令牌内容（可能进日志）。
func Parse(s string) (Token, error) {
	if len(s) > maxLength {
		return Token{}, fmt.Errorf("%w: too long", ErrMalformed)
	}
	var kind Kind
	rest, ok := strings.CutPrefix(s, JoinPrefix)
	if ok {
		kind = KindJoin
	} else if rest, ok = strings.CutPrefix(s, RecoveryPrefix); ok {
		kind = KindRecovery
	} else {
		return Token{}, fmt.Errorf("%w: unknown prefix", ErrMalformed)
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return Token{}, fmt.Errorf("%w: want <cluster>.<id>.<secret> after the prefix", ErrMalformed)
	}
	cluster, id, secret := parts[0], parts[1], parts[2]
	if names.ValidateClusterName(cluster) != nil {
		return Token{}, fmt.Errorf("%w: invalid cluster name", ErrMalformed)
	}
	if !ValidID(id) {
		return Token{}, fmt.Errorf("%w: invalid token id", ErrMalformed)
	}
	if len(secret) != SecretLength {
		return Token{}, fmt.Errorf("%w: secret must be %d characters", ErrMalformed, SecretLength)
	}
	raw, err := strictSecret.DecodeString(secret)
	if err != nil || len(raw) != SecretBytes {
		return Token{}, fmt.Errorf("%w: secret is not canonical base64url of %d bytes", ErrMalformed, SecretBytes)
	}
	return Token{Kind: kind, Cluster: cluster, ID: id, secret: secret}, nil
}

// Encode 返回令牌的明文：<前缀><集群名>.<标识>.<密文>。只在签发响应里用一次。
func (t Token) Encode() string {
	return t.Kind.Prefix() + t.Cluster + "." + t.ID + "." + t.secret
}

// String 返回打码后的令牌，密文以 <redacted> 代替。
func (t Token) String() string {
	return t.Kind.Prefix() + t.Cluster + "." + t.ID + ".<redacted>"
}

// GoString 同 String：%#v 也不带出密文。
func (t Token) GoString() string { return t.String() }

// MarshalLog 让 logr（zapr 等）记录打码后的令牌，而不是按反射展开字段。
func (t Token) MarshalLog() any { return t.String() }

// Hash 返回密文的哈希 "sha256:<64 位十六进制>"，即令牌 Secret 与 Enrollment 里存的值。
func (t Token) Hash() string { return HashSecret(t.secret) }

// SecretName 返回存放这枚令牌哈希的 Secret 名。
func (t Token) SecretName() string { return SecretName(t.ID) }

// EnrollmentName 返回 agent 凭这枚令牌、以请求 ID requestID 入网时的 Enrollment 名：
// <集群名>-<initial|recovery>-<sha256(标识 + "/" + 请求 ID) 的前 10 个十六进制字符>。名字由（令牌标识, 请求 ID）
// 确定地算出：同一令牌加同一请求 ID 的重试落到同一个 Enrollment，不算第二次使用（RFC 0002 §4.2 第 6 步）。
func (t Token) EnrollmentName(requestID string) string {
	return enrollmentName(t.Cluster, t.Kind.enrollmentPurpose(), t.ID, requestID)
}

// RenewalEnrollmentName 返回续期的 Enrollment 名：<集群名>-renewal-<sha256(集群 ID + "/" + 请求 ID) 的前 10 个
// 十六进制字符>。agent 在提交之前就要算出它：持有证明签的就是这个名字（RFC 0002 §4.4 第 2 步），网关按同一规则
// 命名，名字对不上的证明验不过。
func RenewalEnrollmentName(cluster, clusterID, requestID string) string {
	return enrollmentName(cluster, "renewal", clusterID, requestID)
}

func enrollmentName(cluster, purpose, scope, requestID string) string {
	sum := sha256.Sum256([]byte(scope + "/" + requestID))
	return cluster + "-" + purpose + "-" + hex.EncodeToString(sum[:])[:10]
}

// HashSecret 返回密文串的哈希 "sha256:" 加 SHA-256 的小写十六进制。密文是 32 字节随机数，熵足够，不用慢哈希
// （多集群规格 MC-05）。哈希按密文串（规范 base64url）的字节算；Parse 只接受规范编码，同一密文只有一个哈希。
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hashPrefix + hex.EncodeToString(sum[:])
}

var hashRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ValidHash 报告 h 是不是 HashSecret 的输出格式。
func ValidHash(h string) bool { return hashRE.MatchString(h) }

// EqualHash 以常数时间比较两个哈希（RFC 0002 §4.2 第 7 步）。长度不同时立即返回 false：长度是公开的格式信息，
// 不泄漏密文。
func EqualHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
