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
	"context"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/pki"
)

// errCANotPublished 表示中间 CA 的 Secret 还不在 hub 里（matrctl pki publish 没跑）。
var errCANotPublished = errors.New("intermediate CA has not been published to the hub (run matrctl pki publish)")

// loadCA 不经缓存读中间 CA 的 Secret（matr-pki/matr-ca-<种类>）并核对它是 k 种类、由 ca.crt 里的根签发、私钥成对。
//
// 只读不缓存：注册控制器对 matr-pki 的 Role 按 resourceNames 逐个授予（多集群规格 MC-03），没有整个命名空间的
// list/watch；中间 CA 的私钥也不该常驻在 informer 的缓存里。每次签发读一次，签发不频繁（每个集群每 V/2 一次）。
func loadCA(ctx context.Context, r client.Reader, k pki.Kind) (*pki.CA, error) {
	ns, name := pki.CASecret(k)
	var s corev1.Secret
	switch err := r.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &s); {
	case apierrors.IsNotFound(err):
		return nil, fmt.Errorf("%s/%s: %w", ns, name, errCANotPublished)
	case err != nil:
		return nil, fmt.Errorf("get %s/%s: %w", ns, name, err)
	}
	ca, err := pki.CAFromSecretData(k, s.Data)
	if err != nil {
		return nil, fmt.Errorf("%s/%s: %w", ns, name, err)
	}
	return ca, nil
}

// agentValidity 返回给集群 c 签发 agent 证书的有效期：平台值（7–90 天之内）与 spec.agent.certificateValidity
// 中较短的一个，且不短于 7 天（RFC 0002 §4.4；CRD 已把 certificateValidity 限在 7–90 天，这里再夹一次，免得
// 绕过 CRD 写进来的值让签发失败）。
//
// 测试构建的时间压缩（internal/timescale：范围检查用原值、签发处再 Scale 一次）要由 pki 的签发模板实现：
// pki.SignLeaf 按原值核对 agent 证书的有效期在 7–90 天之内，这里传压缩后的值会被拒。见计划的跟进项。
func agentValidity(platform time.Duration, c *clusterv1alpha1.Cluster) time.Duration {
	v := min(max(platform, pki.MinAgentValidity), pki.MaxAgentValidity)
	if c.Spec.Agent != nil && c.Spec.Agent.CertificateValidity != nil {
		if cv := c.Spec.Agent.CertificateValidity.Duration; cv > 0 && cv < v {
			v = max(cv, pki.MinAgentValidity)
		}
	}
	return v
}

// issueAgentCertificate 用 agent 中间 CA 为 pub 签一张集群 c 的 agent 证书（RFC 0002 §4.3 签发模板）：URI
// matr:agent:<集群 ID>，客户端认证与服务端认证；吊销之后重签的证书生效时间不早于 certificatesNotBefore，否则会被
// 网关的复查拒绝（§4.5 第 3 条）。CSR 里除公钥之外的一切都不用。
func issueAgentCertificate(ca *pki.CA, pub crypto.PublicKey, c *clusterv1alpha1.Cluster, validity time.Duration, now time.Time) (*x509.Certificate, error) {
	t := pki.AgentTemplate(c.Spec.ClusterID, validity)
	if cnb := certificatesNotBefore(c); cnb != nil {
		t.NotBeforeFloor = *cnb
	}
	return pki.SignLeaf(ca, pub, t, now)
}

// certificateChainPEM 是写进 Enrollment 的 status.certificate 的证书链：叶子加 agent 中间 CA。
func certificateChainPEM(leaf *x509.Certificate, ca *pki.CA) string {
	return string(pki.EncodeCertsPEM(leaf, ca.Cert))
}

// leafFromChain 取 status.certificate 里的叶子。
func leafFromChain(chain string) (*x509.Certificate, error) {
	certs, err := pki.ParseCertsPEM([]byte(chain))
	if err != nil {
		return nil, err
	}
	return certs[0], nil
}

// verifyIssuedLeaf 核对 Enrollment 的 status 里那张与记录 rec 不同的叶子是不是唯一合法的情形：两个控制器副本为同一个
// CSR 各签了一张，status 里留下的是另一个副本签的（identity.syncIssued）。那样的证书必然由当前的 agent 中间 CA ca
// 签发、身份是 matr:agent:<clusterID>、公钥与记录里的逐字节相同；不满足任何一条，都说明 status 是别人写的（网关对
// enrollments/status 有写权限），记录不能照它改。
//
// 只认当前的 agent 中间 CA：中间 CA 更换（RFC 0002 §4.7）之后旧 CA 签的叶子在这里验不过。两个副本恰好跨着一次更换
// 各签一张几乎不会发生，发生了也只是记录里留着另一张的序列号与有效期（公钥相同，续期照常），宁可不改也不放宽。
func verifyIssuedLeaf(ca *x509.Certificate, clusterID string, rec identityRecord, leaf *x509.Certificate) error {
	if !rec.sameKey(leaf) {
		return errors.New("its public key differs from the recorded one")
	}
	if !bytes.Equal(leaf.RawIssuer, ca.RawSubject) {
		return errors.New("it is not issued by the current agent intermediate CA")
	}
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		return fmt.Errorf("it is not signed by the current agent intermediate CA: %w", err)
	}
	kind, id, err := pki.IdentityFromCert(leaf)
	if err != nil {
		return err
	}
	if want := pki.MachineURI(pki.KindAgent, clusterID); kind != pki.KindAgent || id != clusterID {
		return fmt.Errorf("its identity is %s, want %s", leaf.URIs[0], want)
	}
	if !leaf.NotAfter.After(leaf.NotBefore) {
		return errors.New("its validity period is empty")
	}
	return nil
}
