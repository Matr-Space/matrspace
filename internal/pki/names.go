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

package pki

import (
	"crypto/x509"
	"errors"
	"fmt"

	"matrspace.com/matrspace/internal/rbac/names"
)

// hub 上的命名空间（RFC 0002 §15；chart 的 templates/namespaces.yaml 建它们）。名字取自 internal/rbac/names
// （集成计划 §3.5 的单一出处），这里只给 PKI 的调用方一个就近的名字。
const (
	// NamespacePKI 放 agent、主机、网关三个中间 CA 与根证书的 ConfigMap；只有注册控制器能读里面的 Secret。
	NamespacePKI = names.PKINamespace
	// NamespacePKIServer 放服务端中间 CA、入口证书与仓库证书；网关与仓库只按名字读各自那一份。
	NamespacePKIServer = names.PKIServerNamespace
	// NamespacePKIExt 只放扩展服务中间 CA（cert-manager 集群级签发器的“集群资源命名空间”）。
	NamespacePKIExt = names.PKIExtNamespace
	// NamespaceRegistration 放 join 令牌、恢复令牌与接管记录。
	NamespaceRegistration = names.RegistrationNamespace
	// NamespaceGatewayCerts 放网关的隧道客户端证书。
	NamespaceGatewayCerts = names.GatewayCertsNamespace
)

// hub 上的对象名（决定 K-48；多集群规格 MC-02 的落点表）。
const (
	SecretIngressTLS       = "matr-ingress-tls"
	SecretRegistryTLS      = "matr-registry-tls"
	SecretGatewayTunnelTLS = "matr-gateway-tunnel-tls"
	// ConfigMapRootCA 是 matr-pki 里的公开 PKI 材料（pki publish 写）：ca.crt 为根，server-intermediates.pem 为
	// 服务端中间 CA 的证书。注册控制器由它与 agent、主机、网关三个中间 CA 派生 matr-pki-public，信任包取
	// NewTrustBundle(ca.crt, server-intermediates.pem, 网关中间 CA, nil)。服务端中间 CA 的证书放在这里，是因为
	// 注册控制器读不了 matr-pki-server/matr-ca-server（那里有它的私钥，只有 matrctl 读，多集群规格 MC-02），
	// 而 agent 外层 TLS 要求入口叶子由 serverIntermediates 之一签发（MC-10）。
	ConfigMapRootCA = "matr-root-ca"
	// ConfigMapPKIPublic 在内核命名空间（matr-platform）里，由注册控制器发布：信任包与中间 CA 的公开部分。
	ConfigMapPKIPublic = "matr-pki-public"
)

// Secret 与 ConfigMap 的键。三个 tls 键是 kubernetes.io/tls 的约定，cert-manager 的 CA 签发器也读它们。
const (
	KeyTLSCert = "tls.crt"
	KeyTLSKey  = "tls.key"
	KeyCACert  = "ca.crt"

	// KeyServerIntermediates 是 matr-pki/matr-root-ca 里服务端中间 CA 的证书（PEM，可多张：v0.6 的 pki rotate
	// 换发时新旧并列，RFC 0002 §4.7 第 4 步）。
	KeyServerIntermediates = "server-intermediates.pem"

	// matr-pki-public 的键（多集群规格 MC-02）。
	KeyTrustBundle        = "trust-bundle.json"
	KeyAgentIntermediates = "agent-intermediates.pem"
	KeyHostIntermediates  = "host-intermediates.pem"
	KeyRootPEM            = "root.pem"
)

// CASecret 返回中间 CA 的 Secret 所在的命名空间与名字：服务端在 matr-pki-server，扩展服务在 matr-pki-ext，
// 其余三个在 matr-pki，名字都是 matr-ca-<种类>（决定 K-48）。
func CASecret(k Kind) (namespace, name string) {
	switch k {
	case KindServer:
		return NamespacePKIServer, "matr-ca-server"
	case KindExt:
		return NamespacePKIExt, "matr-ca-ext"
	default:
		return NamespacePKI, "matr-ca-" + string(k)
	}
}

// CASecretData 是中间 CA 的 Secret 内容（type kubernetes.io/tls）：tls.crt 为中间 CA，tls.key 为它的私钥，
// ca.crt 为根。
func CASecretData(ca *CA) (map[string][]byte, error) {
	if ca.Key == nil || len(ca.Chain) == 0 {
		return nil, errors.New("intermediate CA needs its private key and the root certificate")
	}
	key, err := EncodeKeyPEM(ca.Key)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		KeyTLSCert: EncodeCertsPEM(ca.Cert),
		KeyTLSKey:  key,
		KeyCACert:  EncodeCertsPEM(ca.Chain[len(ca.Chain)-1]),
	}, nil
}

// CAFromSecretData 从中间 CA 的 Secret 读回可签发的 CA，并核对它是 k 种类、由 ca.crt 里的根签发、私钥成对。
// 注册控制器用它取 agent、网关中间 CA（多集群规格 MC-05）。
func CAFromSecretData(k Kind, data map[string][]byte) (*CA, error) {
	certs, err := ParseCertsPEM(data[KeyTLSCert])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", KeyTLSCert, err)
	}
	key, err := ParseKeyPEM(data[KeyTLSKey])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", KeyTLSKey, err)
	}
	roots, err := ParseCertsPEM(data[KeyCACert])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", KeyCACert, err)
	}
	ca := &CA{Kind: k, Cert: certs[0], Key: key, Chain: []*x509.Certificate{roots[0]}}
	if err := checkIntermediate(ca, roots[0]); err != nil {
		return nil, err
	}
	return ca, nil
}

// LeafSecretData 是服务端证书的 Secret 内容（type kubernetes.io/tls）：tls.crt 为叶子加中间 CA，tls.key 为
// 私钥，ca.crt 为根。
func LeafSecretData(l *Leaf, root *x509.Certificate) (map[string][]byte, error) {
	key, err := l.KeyPEM()
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		KeyTLSCert: l.CertPEM(),
		KeyTLSKey:  key,
		KeyCACert:  EncodeCertsPEM(root),
	}, nil
}
