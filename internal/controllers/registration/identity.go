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
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// identityRecord 是身份 Secret 里的一条签发记录（多集群规格 MC-05 第 8 步）。时刻按 RFC 3339 写；集群控制器只读
// serial、notBefore、notAfter 三项。
type identityRecord struct {
	// Serial 是证书序列号的小写十六进制（big.Int.Text(16)），与 Enrollment 的 status.serialNumber 相同。
	Serial    string    `json:"serial"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	// PublicKeySHA256 是证书公钥（SubjectPublicKeyInfo DER）的 "sha256:<十六进制>"，PublicKeyPEM 是它的 PEM：
	// 续期证明用它验（RFC 0002 §4.4 第 4 步）。
	PublicKeySHA256 string `json:"publicKeySHA256"`
	PublicKeyPEM    string `json:"publicKeyPEM"`
	// Enrollment 是签出这张证书的 Enrollment 名；同一个 Enrollment 至多一条记录（见 upsert）。
	Enrollment string `json:"enrollment"`
	// Type 是 Enrollment 的类型：Initial、Renewal 或 Recovery。
	Type     clusterv1alpha1.EnrollmentType `json:"type"`
	IssuedAt time.Time                      `json:"issuedAt"`
	// FirstSeenTime 是网关第一次在 mTLS 里见到这张证书的时刻，由网关写进 Enrollment 的 status，注册控制器抄过来
	// （RFC 0002 §4.4 第 6 步）。为空表示 agent 还没用过它。
	FirstSeenTime *time.Time `json:"firstSeenTime,omitempty"`
}

// errNoIdentitySecret 表示集群命名空间里还没有身份 Secret。
var errNoIdentitySecret = errors.New("identity secret does not exist")

// identity 是一个集群的身份 Secret 读出来的状态。
type identity struct {
	secret        *corev1.Secret
	records       []identityRecord
	kubeSystemUID string
}

// loadIdentity 不经缓存读 namespace 里的身份 Secret：注册控制器没有全集群 Secret 的 list/watch，集群命名空间里的
// 读写经集群控制器建的 RoleBinding matr:controller-manager 授予（多集群规格 MC-03），读的必须是最新的版本，写回
// 时 resourceVersion 才对得上。
func loadIdentity(ctx context.Context, r client.Reader, namespace string) (*identity, error) {
	var s corev1.Secret
	switch err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: clusterv1alpha1.AgentIdentitySecret}, &s); {
	case apierrors.IsNotFound(err):
		return nil, errNoIdentitySecret
	case err != nil:
		return nil, fmt.Errorf("get identity secret: %w", err)
	}
	if s.Type != clusterv1alpha1.AgentIdentitySecretType {
		return nil, fmt.Errorf("identity secret %s/%s has type %q, want %q", namespace, s.Name, s.Type, clusterv1alpha1.AgentIdentitySecretType)
	}
	records, err := parseRecords(s.Data[clusterv1alpha1.AgentIdentityRecordsKey])
	if err != nil {
		return nil, err
	}
	return &identity{secret: &s, records: records, kubeSystemUID: string(s.Data[clusterv1alpha1.AgentIdentityKubeSystemUIDKey])}, nil
}

// parseRecords 解析签发记录。空值与空数组都是“还没签过”；格式不对或缺字段的记录是错误：签发会改写记录，记录坏了
// 时不能当作空的覆盖掉（那样会丢掉续期要用的公钥）。
func parseRecords(data []byte) ([]identityRecord, error) {
	if strings.TrimSpace(string(data)) == "" {
		return nil, nil
	}
	var rs []identityRecord
	if err := json.Unmarshal(data, &rs); err != nil {
		return nil, fmt.Errorf("%s is not a JSON array of records: %w", clusterv1alpha1.AgentIdentityRecordsKey, err)
	}
	for i, r := range rs {
		switch {
		case r.Serial == "" || r.Enrollment == "" || r.PublicKeyPEM == "":
			return nil, fmt.Errorf("record %d lacks serial, enrollment or publicKeyPEM", i)
		case r.NotBefore.IsZero() || r.NotAfter.IsZero() || !r.NotAfter.After(r.NotBefore):
			return nil, fmt.Errorf("record %d (serial %s) has an invalid validity period", i, r.Serial)
		}
	}
	sortRecords(rs)
	return rs, nil
}

// sortRecords 按签发时刻升序排列（相同时按生效时间、序列号），最后一条是最近签出的证书。
func sortRecords(rs []identityRecord) {
	slices.SortStableFunc(rs, func(a, b identityRecord) int {
		return cmp.Or(a.IssuedAt.Compare(b.IssuedAt), a.NotBefore.Compare(b.NotBefore), strings.Compare(a.Serial, b.Serial))
	})
}

// latest 返回最近签出的那条记录。
func (id *identity) latest() (identityRecord, bool) {
	if len(id.records) == 0 {
		return identityRecord{}, false
	}
	return id.records[len(id.records)-1], true
}

// renewalCandidates 返回续期证明可以用的记录：最后一条；它从未被网关见到时另加上一条（agent 手里可能还是上一张，
// RFC 0002 §4.4 第 6 步、§4.6 的同一规则）。
func (id *identity) renewalCandidates() []identityRecord {
	n := len(id.records)
	switch {
	case n == 0:
		return nil
	case id.records[n-1].FirstSeenTime == nil && n >= 2:
		return []identityRecord{id.records[n-1], id.records[n-2]}
	default:
		return []identityRecord{id.records[n-1]}
	}
}

// revoked 报告 c 的证书是否已整体吊销：certificatesNotBefore 晚于最后一张证书的生效时间（RFC 0002 §4.5、§4.6
// 路径二第 3 步）。没有签过证书时不算。
func (id *identity) revoked(c *clusterv1alpha1.Cluster) bool {
	last, ok := id.latest()
	cnb := certificatesNotBefore(c)
	return ok && cnb != nil && last.NotBefore.Before(*cnb)
}

// upsert 记下一条新签发的记录：同一个 Enrollment 的旧记录被替换（重签只发生在上次签出的证书没写进 Enrollment 时，
// 旧的那张 agent 从未拿到），然后只留最近 MaxIdentityRecords 条。
func (id *identity) upsert(rec identityRecord) {
	id.records = slices.DeleteFunc(id.records, func(r identityRecord) bool { return r.Enrollment == rec.Enrollment })
	id.records = append(id.records, rec)
	sortRecords(id.records)
	if n := len(id.records); n > MaxIdentityRecords {
		id.records = id.records[n-MaxIdentityRecords:]
	}
}

// recordOf 返回 Enrollment 名为 name 的那条记录；没有（从未签过，或已被更新的证书挤掉）时 ok 为假。
func (id *identity) recordOf(name string) (identityRecord, bool) {
	i := slices.IndexFunc(id.records, func(r identityRecord) bool { return r.Enrollment == name })
	if i < 0 {
		return identityRecord{}, false
	}
	return id.records[i], true
}

// sameKey 报告证书 c 的公钥（SubjectPublicKeyInfo DER）与记录 r 里的是否逐字节相同。
func (r identityRecord) sameKey(c *x509.Certificate) bool {
	spki, err := singlePEM(r.PublicKeyPEM, "PUBLIC KEY")
	return err == nil && bytes.Equal(spki, c.RawSubjectPublicKeyInfo)
}

// sameCertificate 报告证书 c 是不是记录 r 记的那一张：序列号、有效期与公钥都相同。
func (r identityRecord) sameCertificate(c *x509.Certificate) bool {
	return r.Serial == serialHex(c) && r.NotBefore.Equal(c.NotBefore) && r.NotAfter.Equal(c.NotAfter) && r.sameKey(c)
}

// syncIssued 让 Enrollment e 的那条记录与 e 的 status 一致：首次见到的时刻取 status.firstSeenTime；leaf（status.certificate
// 里的叶子）不是记录里那一张时，序列号与有效期改取 leaf。记录已被更新的证书挤掉时不补回。返回记录是否有变化。
//
// 两个控制器副本同时处理同一个 Enrollment（选主切换的间隙）时，各自为同一个 CSR 签出一张、先后写记录，status 里
// 留下的是写 status 成功的那一张；这里按 status 改正记录，记录与 agent 实际拿到的证书因此总是一致。
//
// status 是不可信的输入：网关对 enrollments/status 有写权限（写 firstSeenTime），失守的网关能把任意证书写进
// status.certificate，也能另建一个与记录同名的 Enrollment、再把它的 status 写成 Issued。照抄的话，它就能把自己的
// 公钥或任意的有效期写进记录，再凭这把钥匙续期、绕过吊销（RFC 0002 §4.4 第 4 步、§5.7）。所以 leaf 不是记录里那
// 一张时，调用方必须先用 verifyIssuedLeaf 核对过它（EnrollmentReconciler.syncRecord）；公钥无论如何不取自 status：
// 合法的改正签的是同一个 CSR，从不换钥匙，leaf 的公钥与记录不同时这里什么都不改。
func (id *identity) syncIssued(e *clusterv1alpha1.Enrollment, leaf *x509.Certificate) bool {
	i := slices.IndexFunc(id.records, func(r identityRecord) bool { return r.Enrollment == e.Name })
	if i < 0 {
		return false
	}
	want := id.records[i]
	if !want.sameCertificate(leaf) {
		if !want.sameKey(leaf) {
			return false
		}
		want.Serial = serialHex(leaf)
		want.NotBefore, want.NotAfter = leaf.NotBefore.UTC(), leaf.NotAfter.UTC()
	}
	if want.FirstSeenTime == nil && e.Status.FirstSeenTime != nil {
		t := e.Status.FirstSeenTime.UTC()
		want.FirstSeenTime = &t
	}
	if recordsEqual(want, id.records[i]) {
		return false
	}
	id.records[i] = want
	sortRecords(id.records)
	return true
}

func recordsEqual(a, b identityRecord) bool {
	sameSeen := (a.FirstSeenTime == nil) == (b.FirstSeenTime == nil) &&
		(a.FirstSeenTime == nil || a.FirstSeenTime.Equal(*b.FirstSeenTime))
	return a.Serial == b.Serial && a.NotBefore.Equal(b.NotBefore) && a.NotAfter.Equal(b.NotAfter) &&
		a.PublicKeySHA256 == b.PublicKeySHA256 && a.PublicKeyPEM == b.PublicKeyPEM &&
		a.Enrollment == b.Enrollment && a.Type == b.Type && a.IssuedAt.Equal(b.IssuedAt) && sameSeen
}

// save 把记录写回身份 Secret：带读出时的 resourceVersion，与别人的写冲突时报 Conflict，由调用方重排后重读。
func (id *identity) save(ctx context.Context, c client.Client) error {
	data, err := json.Marshal(id.records)
	if err != nil {
		return err
	}
	if id.records == nil {
		data = []byte("[]")
	}
	s := id.secret.DeepCopy()
	s.Data = maps.Clone(s.Data)
	if s.Data == nil {
		s.Data = map[string][]byte{}
	}
	s.Data[clusterv1alpha1.AgentIdentityRecordsKey] = data
	if id.kubeSystemUID != "" {
		s.Data[clusterv1alpha1.AgentIdentityKubeSystemUIDKey] = []byte(id.kubeSystemUID)
	}
	if err := c.Update(ctx, s, client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("update identity secret: %w", err)
	}
	id.secret = s
	return nil
}

// newRecord 为刚签出的证书生成一条记录。
func newRecord(e *clusterv1alpha1.Enrollment, leaf *x509.Certificate, now time.Time) identityRecord {
	return identityRecord{
		Serial:          serialHex(leaf),
		NotBefore:       leaf.NotBefore.UTC(),
		NotAfter:        leaf.NotAfter.UTC(),
		PublicKeySHA256: publicKeyFingerprint(leaf.RawSubjectPublicKeyInfo),
		PublicKeyPEM:    publicKeyPEM(leaf.RawSubjectPublicKeyInfo),
		Enrollment:      e.Name,
		Type:            e.Spec.Type,
		IssuedAt:        now.UTC(),
	}
}

// serialHex 是证书序列号在记录、Enrollment 的 status.serialNumber 与网关查找时共用的写法：小写十六进制，
// 不补前导零（big.Int.Text(16)）。
func serialHex(c *x509.Certificate) string { return c.SerialNumber.Text(16) }

func publicKeyFingerprint(spki []byte) string {
	sum := sha256.Sum256(spki)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func publicKeyPEM(spki []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki}))
}

// certificatesNotBefore 返回 c 的 spec.agent.certificatesNotBefore；未设置时为 nil。
func certificatesNotBefore(c *clusterv1alpha1.Cluster) *time.Time {
	if c.Spec.Agent == nil || c.Spec.Agent.CertificatesNotBefore == nil {
		return nil
	}
	t := c.Spec.Agent.CertificatesNotBefore.Time
	return &t
}
