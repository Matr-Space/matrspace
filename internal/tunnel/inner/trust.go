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

package inner

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/tunnel"
)

// Trust 是核对对端机器证书的信任材料：平台根，以及允许签发对端那一类证书的中间 CA。
//
//   - 网关核对 agent 证书时：Intermediates 是 agent 中间 CA（matr-pki-public 的 agent-intermediates.pem）；
//   - agent 核对网关证书时：Intermediates 是信任包里的 gatewayIntermediates；
//   - 网关副本之间（peer 链路，决定 B-2）：Intermediates 是网关中间 CA。
//
// 建链只用这里的中间 CA，对端随叶子发来的中间 CA 一律不用：对端塞进别的中间 CA 也拼不出链。
// 换发期间新旧中间 CA 可以并列（RFC 0002 §4.7）。
type Trust struct {
	Roots         *x509.CertPool
	Intermediates []*x509.Certificate
}

// TrustSource 返回当前的信任材料。每次握手调用一次，调用方据此热加载 matr-pki-public 或信任包。
type TrustSource func() (Trust, error)

// CertificateSource 返回本端当前的证书（叶子在前，随后是签发它的中间 CA）。每次握手调用一次，所以
// 证书换新之后新建的连接即用新证书，已有连接不受影响。
type CertificateSource func() (*tls.Certificate, error)

// AgentHostSuffix 是 agent 端点的伪主机名后缀，与单集群模式的本地实现相同：出站请求的主机是
// <集群 ID>.agent.matrspace.invalid，它不经 DNS 解析，连接由拨号器按集群 ID 给出。
const AgentHostSuffix = ".agent.matrspace.invalid"

// AgentHost 返回集群 id 的 agent 端点伪主机名。
func AgentHost(id tunnel.ClusterID) string { return string(id) + AgentHostSuffix }

// HealthzPath 是 agent 端点上只要内层 TLS 的连通性探测路径（RFC 0002 §9.5 的端点表）。
const HealthzPath = "/healthz"

// AgentURI 返回集群 id 的 agent 证书应带的 URI 主体备用名 matr:agent:<id>。
func AgentURI(id tunnel.ClusterID) string { return pki.MachineURI(pki.KindAgent, string(id)) }

// GatewayURI 是网关隧道证书的 URI 主体备用名 matr:gateway。
var GatewayURI = pki.MachineURI(pki.KindGateway, "")

// VerifyPeer 核对对端在 TLS 握手里给出的证书链（RFC 0002 §9.5），任何一条不满足都返回错误：
//
//   - 链恰为“叶子 → t.Intermediates 之一 → t.Roots 之一”，只用 t.Intermediates 建链；
//   - 叶子的 AuthorityKeyId 非空且等于该中间 CA 的 SubjectKeyId（平台签出的证书都带，签发者因此是唯一的）；
//   - 按 at 判断整条链的有效期，不加容忍（agent 一侧传 hub 时钟）；
//   - 用途含 usage（中间 CA 上的 EKU 沿链嵌套检查，所以主机中间 CA 签出的证书当不了服务端证书）；
//   - 叶子只带一个 URI 主体备用名、不带 DNS 与 IP 名字，且 URI 恰为 want（matr:agent:<ID> 或 matr:gateway）。
func VerifyPeer(certs []*x509.Certificate, t Trust, at time.Time, usage x509.ExtKeyUsage, want string) error {
	if len(certs) == 0 {
		return errors.New("inner: peer presented no certificate")
	}
	if t.Roots == nil || len(t.Intermediates) == 0 {
		return errors.New("inner: no platform roots or intermediate CAs to verify the peer against")
	}
	leaf := certs[0]
	pool := x509.NewCertPool()
	for _, c := range t.Intermediates {
		pool.AddCert(c)
	}
	chains, err := leaf.Verify(x509.VerifyOptions{
		Roots:         t.Roots,
		Intermediates: pool,
		CurrentTime:   at,
		KeyUsages:     []x509.ExtKeyUsage{usage},
	})
	if err != nil {
		return fmt.Errorf("inner: verify peer certificate: %w", err)
	}
	issuedByTrusted := false
	for _, ch := range chains {
		if len(ch) == 3 && containsCert(t.Intermediates, ch[1]) &&
			len(leaf.AuthorityKeyId) > 0 && bytes.Equal(leaf.AuthorityKeyId, ch[1].SubjectKeyId) {
			issuedByTrusted = true
			break
		}
	}
	if !issuedByTrusted {
		return errors.New("inner: peer certificate is not issued by a trusted intermediate CA of the expected kind")
	}
	kind, id, err := pki.IdentityFromCert(leaf)
	if err != nil {
		return fmt.Errorf("inner: peer certificate: %w", err)
	}
	if got := pki.MachineURI(kind, id); got != want {
		return fmt.Errorf("inner: peer certificate identity is %s, want %s", got, want)
	}
	return nil
}

func containsCert(set []*x509.Certificate, c *x509.Certificate) bool {
	for _, x := range set {
		if x.Equal(c) {
			return true
		}
	}
	return false
}

// certificate 取本端证书，把“还没有证书”也当作错误。
func certificate(src CertificateSource) (*tls.Certificate, error) {
	if src == nil {
		return nil, errors.New("inner: no certificate source configured")
	}
	c, err := src()
	if err != nil {
		return nil, fmt.Errorf("inner: load certificate: %w", err)
	}
	if c == nil || len(c.Certificate) == 0 || c.PrivateKey == nil {
		return nil, errors.New("inner: certificate is not available yet")
	}
	return c, nil
}

// trust 取信任材料，把未配置当作错误。
func trust(src TrustSource) (Trust, error) {
	if src == nil {
		return Trust{}, errors.New("inner: no trust source configured")
	}
	t, err := src()
	if err != nil {
		return Trust{}, fmt.Errorf("inner: load trust material: %w", err)
	}
	return t, nil
}
