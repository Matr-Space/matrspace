// Package kstore 是授权服务器状态的 CRD 落点（RFC 0001 §8.2 候选 B）。
//
// 三类对象都带命名空间，放在 matr-identity：
//   - OAuthAuthorizationCode：一个授权码一个对象，对象名是码的哈希。
//   - OAuthGrant：一条授权记录，承载刷新令牌族（最近 3 代的哈希）与同意记录。
//   - Revocation：撤销列表条目（RFC 0001 §8.3）。
//
// 与库无关：两个原型（authelia、zitadel）共用这一层，库的适配层只负责把库的请求对象序列化进 Request 字段。
package kstore

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion 是原型使用的组与版本。
var GroupVersion = schema.GroupVersion{Group: "iam.matrspace.com", Version: "v1alpha1"}

// 标签键。值都是哈希的前缀，满足标签值的长度与字符限制。
const (
	LabelUser     = "iam.matrspace.com/user"
	LabelClient   = "iam.matrspace.com/client"
	LabelCodeHash = "iam.matrspace.com/code"
)

// OAuthAuthorizationCode 是一个授权码。
type OAuthAuthorizationCode struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CodeSpec `json:"spec"`
}

// CodeSpec 是授权码的内容。
type CodeSpec struct {
	ClientID  string      `json:"clientID"`
	Subject   string      `json:"subject"`
	RequestID string      `json:"requestID"`
	ExpiresAt metav1.Time `json:"expiresAt"`
	// Used 为真表示已兑换。兑换用带 resourceVersion 前置条件的更新把它置真，etcd 保证只有一个副本成功。
	// 置真而不删除，是为了重放时还能找到 RequestID 去撤销由它签发的授权记录；对象到期后由 GC 删除。
	Used   bool         `json:"used,omitempty"`
	UsedAt *metav1.Time `json:"usedAt,omitempty"`
	// Request 是库序列化的授权请求，内容由适配层决定。
	Request string `json:"request"`
}

// OAuthGrant 是一条授权记录：刷新令牌族加同意记录。
type OAuthGrant struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              GrantSpec `json:"spec"`
}

// GrantSpec 是授权记录的内容。
type GrantSpec struct {
	ClientID  string `json:"clientID"`
	Subject   string `json:"subject"`
	RequestID string `json:"requestID"`
	CodeHash  string `json:"codeHash,omitempty"`
	// Generations 是最近 3 代刷新令牌随机串的 SHA-256，下标 0 是当前一代。
	Generations []Generation `json:"generations"`
	Generation  int64        `json:"generation"`
	// IdleExpiresAt 与 AbsoluteExpiresAt：空闲到期与绝对到期（RFC 0001 §6.1：7 天、30 天）。
	IdleExpiresAt     metav1.Time `json:"idleExpiresAt"`
	AbsoluteExpiresAt metav1.Time `json:"absoluteExpiresAt"`
	Consent           Consent     `json:"consent"`
	Request           string      `json:"request"`
}

// Generation 是刷新令牌的一代。
type Generation struct {
	Hash      string      `json:"hash"`
	RotatedAt metav1.Time `json:"rotatedAt"`
}

// Consent 是同意记录。
type Consent struct {
	Scopes    []string    `json:"scopes,omitempty"`
	Resources []string    `json:"resources,omitempty"`
	GrantedAt metav1.Time `json:"grantedAt"`
}

// Revocation 是撤销列表的一个条目。
type Revocation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              RevocationSpec `json:"spec"`
}

// RevocationSpec 是撤销条目的内容。
type RevocationSpec struct {
	Type      string      `json:"type"`
	Subject   string      `json:"subject"`
	ExpiresAt metav1.Time `json:"expiresAt"`
	Reason    string      `json:"reason,omitempty"`
}

// 列表类型。
type OAuthAuthorizationCodeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthAuthorizationCode `json:"items"`
}

type OAuthGrantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []OAuthGrant `json:"items"`
}

type RevocationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Revocation `json:"items"`
}

// AddToScheme 注册类型。
func AddToScheme(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion,
		&OAuthAuthorizationCode{}, &OAuthAuthorizationCodeList{},
		&OAuthGrant{}, &OAuthGrantList{},
		&Revocation{}, &RevocationList{},
	)
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
}

// ---- 手写的深拷贝 ----

func (in *CodeSpec) DeepCopyInto(out *CodeSpec) {
	*out = *in
	in.ExpiresAt.DeepCopyInto(&out.ExpiresAt)
	if in.UsedAt != nil {
		out.UsedAt = in.UsedAt.DeepCopy()
	}
}

func (in *OAuthAuthorizationCode) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	out := new(OAuthAuthorizationCode)
	out.TypeMeta = in.TypeMeta
	in.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	in.Spec.DeepCopyInto(&out.Spec)
	return out
}

func (in *GrantSpec) DeepCopyInto(out *GrantSpec) {
	*out = *in
	if in.Generations != nil {
		out.Generations = make([]Generation, len(in.Generations))
		for i := range in.Generations {
			out.Generations[i] = in.Generations[i]
			in.Generations[i].RotatedAt.DeepCopyInto(&out.Generations[i].RotatedAt)
		}
	}
	in.IdleExpiresAt.DeepCopyInto(&out.IdleExpiresAt)
	in.AbsoluteExpiresAt.DeepCopyInto(&out.AbsoluteExpiresAt)
	out.Consent.Scopes = append([]string(nil), in.Consent.Scopes...)
	out.Consent.Resources = append([]string(nil), in.Consent.Resources...)
	in.Consent.GrantedAt.DeepCopyInto(&out.Consent.GrantedAt)
}

func (in *OAuthGrant) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	out := new(OAuthGrant)
	out.TypeMeta = in.TypeMeta
	in.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	in.Spec.DeepCopyInto(&out.Spec)
	return out
}

func (in *Revocation) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	out := new(Revocation)
	out.TypeMeta = in.TypeMeta
	in.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	out.Spec = in.Spec
	in.Spec.ExpiresAt.DeepCopyInto(&out.Spec.ExpiresAt)
	return out
}

func (in *OAuthAuthorizationCodeList) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	out := new(OAuthAuthorizationCodeList)
	out.TypeMeta = in.TypeMeta
	in.ListMeta.DeepCopyInto(&out.ListMeta)
	for i := range in.Items {
		out.Items = append(out.Items, *in.Items[i].DeepCopyObject().(*OAuthAuthorizationCode))
	}
	return out
}

func (in *OAuthGrantList) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	out := new(OAuthGrantList)
	out.TypeMeta = in.TypeMeta
	in.ListMeta.DeepCopyInto(&out.ListMeta)
	for i := range in.Items {
		out.Items = append(out.Items, *in.Items[i].DeepCopyObject().(*OAuthGrant))
	}
	return out
}

func (in *RevocationList) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	out := new(RevocationList)
	out.TypeMeta = in.TypeMeta
	in.ListMeta.DeepCopyInto(&out.ListMeta)
	for i := range in.Items {
		out.Items = append(out.Items, *in.Items[i].DeepCopyObject().(*Revocation))
	}
	return out
}
