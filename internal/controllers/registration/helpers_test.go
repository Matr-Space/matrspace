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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net/url"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/registration/token"
)

// 测试里共用的固定值。
const (
	testClusterName = "prod-2"
	testClusterID   = "4d1a3c2b-6f5e-4a7b-8c9d-0e1f2a3b4c5d"
	testClusterUID  = "0f9e8d7c-0000-4000-8000-000000000001"
	testKubeSystem  = "11111111-2222-4333-8444-555555555555"
	testPlatformNS  = "matr-platform"
)

var testNamespace = clusterv1alpha1.NamespaceName(testClusterName)

// testPKI 是一套测试用的平台 PKI：根与五个中间 CA（服务端、agent、主机、网关的私钥在内存里）。
type testPKI struct {
	root                         *pki.CA
	server, agent, host, gateway *pki.CA
}

func newTestPKI(t testing.TB, now time.Time) *testPKI {
	t.Helper()
	root, err := pki.NewRoot(now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	p := &testPKI{root: root}
	for k, dst := range map[pki.Kind]**pki.CA{pki.KindServer: &p.server, pki.KindAgent: &p.agent, pki.KindHost: &p.host, pki.KindGateway: &p.gateway} {
		ca, err := pki.IssueIntermediate(root, k, now.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		*dst = ca
	}
	return p
}

// caSecret 是中间 CA 在 hub 里的 Secret（matrctl pki publish 写的样子）。
func caSecret(t testing.TB, ca *pki.CA) *corev1.Secret {
	t.Helper()
	data, err := pki.CASecretData(ca)
	if err != nil {
		t.Fatal(err)
	}
	ns, name := pki.CASecret(ca.Kind)
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Type: corev1.SecretTypeTLS, Data: data}
}

// rootConfigMap 是 matr-pki/matr-root-ca。
func (p *testPKI) rootConfigMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA},
		Data: map[string]string{
			pki.KeyCACert:              string(pki.EncodeCertsPEM(p.root.Cert)),
			pki.KeyServerIntermediates: string(pki.EncodeCertsPEM(p.server.Cert)),
		},
	}
}

func testCluster(approval clusterv1alpha1.RegistrationApproval) *clusterv1alpha1.Cluster {
	return &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: testClusterName, UID: types.UID(testClusterUID)},
		Spec: clusterv1alpha1.ClusterSpec{
			Type:         clusterv1alpha1.ClusterTypeManaged,
			ClusterID:    testClusterID,
			Registration: &clusterv1alpha1.RegistrationSpec{Approval: approval},
			Agent:        &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull},
		},
	}
}

func identitySecret(namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: clusterv1alpha1.AgentIdentitySecret},
		Type:       clusterv1alpha1.AgentIdentitySecretType,
		Data:       map[string][]byte{clusterv1alpha1.AgentIdentityRecordsKey: []byte("[]")},
	}
}

// issueToken 为 c 签一枚令牌，返回令牌与网关要建的 Secret。
func issueToken(t testing.TB, kind token.Kind, c *clusterv1alpha1.Cluster, issued time.Time, ttl time.Duration) (token.Token, *corev1.Secret) {
	t.Helper()
	tok, err := token.New(kind, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := token.NewRecord(tok, c, "alice", issued, ttl).Secret()
	if err != nil {
		t.Fatal(err)
	}
	return tok, s
}

func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// csrTemplate 返回 agent 正常发出的 CSR 模板：主题 matr:agent，没有主体备用名。
func csrTemplate() *x509.CertificateRequest {
	return &x509.CertificateRequest{Subject: pkix.Name{CommonName: "matr:agent"}}
}

// makeCSR 用 key 为模板签一个 CSR，返回 CSR 与公钥的 PEM。
func makeCSR(t testing.TB, key *ecdsa.PrivateKey, tmpl *x509.CertificateRequest) (csrPEM, pubPEM string) {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki}))
}

func mustURL(t testing.TB, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// tokenEnrollment 是网关凭令牌 tok 为请求 requestID 建的 Enrollment。
func tokenEnrollment(t testing.TB, tok token.Token, typ clusterv1alpha1.EnrollmentType, requestID string, key *ecdsa.PrivateKey, reported clusterv1alpha1.PrivilegeProfile) *clusterv1alpha1.Enrollment {
	t.Helper()
	csrPEM, pubPEM := makeCSR(t, key, csrTemplate())
	return &clusterv1alpha1.Enrollment{
		ObjectMeta: metav1.ObjectMeta{Namespace: clusterv1alpha1.NamespaceName(tok.Cluster), Name: tok.EnrollmentName(requestID)},
		Spec: clusterv1alpha1.EnrollmentSpec{
			Type:            typ,
			Subject:         clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: testClusterID},
			RequestID:       requestID,
			TokenID:         tok.ID,
			TokenSecretHash: tok.Hash(),
			PublicKey:       pubPEM,
			CSR:             csrPEM,
			Reported: &clusterv1alpha1.EnrollmentFacts{
				KubeSystemUID: testKubeSystem, KubernetesVersion: "v1.37.0", Nodes: 3,
				AgentVersion: "v0.3.0", AgentContract: 1, PrivilegeProfile: reported,
			},
			Decision: clusterv1alpha1.DecisionPending,
		},
	}
}

// renewalEnrollment 是 agent 用 current（当前证书的私钥）为新私钥 next 申请续期时网关建的 Enrollment。
func renewalEnrollment(t testing.TB, requestID string, current, next *ecdsa.PrivateKey) *clusterv1alpha1.Enrollment {
	t.Helper()
	return renewalEnrollmentFor(t, testClusterName, testClusterID, requestID, current, next)
}

// renewalEnrollmentFor 同 renewalEnrollment，集群由名字与集群 ID 给出（envtest 里每个用例一个集群）。
func renewalEnrollmentFor(t testing.TB, cluster, clusterID, requestID string, current, next *ecdsa.PrivateKey) *clusterv1alpha1.Enrollment {
	t.Helper()
	csrPEM, pubPEM := makeCSR(t, next, csrTemplate())
	block, _ := pem.Decode([]byte(csrPEM))
	name := token.RenewalEnrollmentName(cluster, clusterID, requestID)
	proof, err := token.SignProof(current, block.Bytes, name)
	if err != nil {
		t.Fatal(err)
	}
	return &clusterv1alpha1.Enrollment{
		ObjectMeta: metav1.ObjectMeta{Namespace: clusterv1alpha1.NamespaceName(cluster), Name: name},
		Spec: clusterv1alpha1.EnrollmentSpec{
			Type:      clusterv1alpha1.EnrollmentRenewal,
			Subject:   clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: clusterID},
			RequestID: requestID,
			PublicKey: pubPEM,
			CSR:       csrPEM,
			Proof:     proof,
			Decision:  clusterv1alpha1.DecisionPending,
		},
	}
}

// requestID 返回第 i 个测试请求 ID（小写 UUID 的形状）。
func requestID(i int) string {
	return "8c0e3a52-2b7f-4f43-9d0a-" + fmtHex12(i)
}

func fmtHex12(i int) string {
	const digits = "0123456789abcdef"
	b := []byte("000000000000")
	for j := len(b) - 1; j >= 0 && i > 0; j-- {
		b[j] = digits[i%16]
		i /= 16
	}
	return string(b)
}
