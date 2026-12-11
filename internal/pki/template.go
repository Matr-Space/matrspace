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
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Names 是服务端证书的 DNS 与 IP 主体备用名。
type Names struct {
	DNS []string
	IPs []net.IP
}

// ParseNames 把主机名或 IP 地址逐个归类（IPv6 可带方括号）。主机名转成小写并做基本的格式检查：
// 常见的错误是把整个 URL 或带端口的地址当主机名传进来。
func ParseNames(hosts ...string) (Names, error) {
	var n Names
	for _, h := range hosts {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")); ip != nil {
			n.IPs = append(n.IPs, ip)
			continue
		}
		if err := checkDNSName(h); err != nil {
			return Names{}, err
		}
		n.DNS = append(n.DNS, strings.ToLower(h))
	}
	return n.Union(), nil
}

// NamesFromURL 取 URL 的主机部分（不含端口）作主体备用名，例如认证源 --auth-url 的主机名进入口证书
// （RFC 0001 §6.10，决定 H-2）。
func NamesFromURL(raw string) (Names, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Names{}, err
	}
	if u.Hostname() == "" {
		return Names{}, fmt.Errorf("URL %q has no host", raw)
	}
	return ParseNames(u.Hostname())
}

// checkDNSName 做 DNS 主体备用名的基本检查：总长 ≤ 253，每段 1–63 个字母、数字、连字符或下划线，
// 不以连字符开头或结尾；只允许最左一段是通配符 *。下划线不合 DNS 的规范写法，但内网主机名里常见，
// Go 与浏览器的校验也接受它，这里不拦。
func checkDNSName(s string) error {
	name := strings.TrimSuffix(s, ".")
	if name == "" || len(name) > 253 {
		return fmt.Errorf("invalid DNS name %q", s)
	}
	for i, label := range strings.Split(name, ".") {
		if label == "*" && i == 0 {
			continue
		}
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("invalid DNS name %q", s)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
				return fmt.Errorf("invalid DNS name %q", s)
			}
		}
	}
	return nil
}

// Union 返回 n 与 others 的并集，去重，保留先出现的顺序。
func (n Names) Union(others ...Names) Names {
	var out Names
	seenDNS, seenIP := map[string]bool{}, map[string]bool{}
	for _, x := range append([]Names{n}, others...) {
		for _, d := range x.DNS {
			if !seenDNS[d] {
				seenDNS[d] = true
				out.DNS = append(out.DNS, d)
			}
		}
		for _, ip := range x.IPs {
			if k := ip.String(); !seenIP[k] {
				seenIP[k] = true
				out.IPs = append(out.IPs, ip)
			}
		}
	}
	return out
}

// Empty 报告没有任何名字。
func (n Names) Empty() bool { return len(n.DNS) == 0 && len(n.IPs) == 0 }

// Equal 按集合比较两组名字（与顺序无关）。
func (n Names) Equal(o Names) bool {
	return slices.Equal(n.sorted(), o.sorted())
}

func (n Names) sorted() []string {
	var s []string
	for _, d := range n.DNS {
		s = append(s, "dns:"+strings.ToLower(d))
	}
	for _, ip := range n.IPs {
		s = append(s, "ip:"+ip.String())
	}
	slices.Sort(s)
	return slices.Compact(s)
}

// String 把名字列成一行，用于输出。
func (n Names) String() string {
	var s []string
	s = append(s, n.DNS...)
	for _, ip := range n.IPs {
		s = append(s, ip.String())
	}
	return strings.Join(s, ", ")
}

// NamesOf 返回证书的 DNS 与 IP 主体备用名。
func NamesOf(c *x509.Certificate) Names { return Names{DNS: c.DNSNames, IPs: c.IPAddresses} }

// LeafTemplate 是一类叶子证书的签发模板（RFC 0002 §4.3 的签发模板表）。用下面的构造函数取得，
// 调用方只应改 NotBeforeFloor（吊销后重签）与在上下限之内的 Validity。
type LeafTemplate struct {
	// Issuer 是唯一允许签发这类证书的中间 CA。
	Issuer     Kind
	CommonName string
	// URI 是机器身份证书的唯一 URI 主体备用名 matr:<种类>[:<ID>]；服务端证书为空。
	URI         string
	DNSNames    []string
	IPAddresses []net.IP
	ExtKeyUsage []x509.ExtKeyUsage
	Validity    time.Duration
	// NotBeforeFloor 不为零时，生效时间取 max(now − ClockSkew, NotBeforeFloor)：吊销（写
	// spec.agent.certificatesNotBefore）之后重签的证书不能早于它，否则会被网关的复查拒绝（RFC 0002 §4.5）。
	NotBeforeFloor time.Time
}

// MachineURI 返回机器身份的 URI 主体备用名：matr:agent:<集群 ID>、matr:host:<主机 ID>、matr:gateway。
// 它与 RFC 0001 §3.1 的主体名逐字相同，网关的 mTLS 验证器直接取它作认证出的主体。
func MachineURI(k Kind, id string) string {
	if k == KindGateway {
		return "matr:gateway"
	}
	return "matr:" + string(k) + ":" + id
}

// AgentTemplate 是 agent 证书：agent 中间 CA 签发，URI matr:agent:<集群 ID>，客户端认证与服务端认证
// （隧道内的 TLS 用它作服务端证书，RFC 0002 §9.5），无 DNS 与 IP 主体备用名。validity 在 7 天到 90 天之间，
// 调用方取 min(平台值, spec.agent.certificateValidity)。
func AgentTemplate(clusterID string, validity time.Duration) LeafTemplate {
	uri := MachineURI(KindAgent, clusterID)
	return LeafTemplate{
		Issuer: KindAgent, CommonName: uri, URI: uri,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		Validity:    validity,
	}
}

// HostTemplate 是主机 agent 证书：主机中间 CA 签发，URI matr:host:<主机 ID>，只有客户端认证（RFC 0002 §11.2，
// 供 C 线使用）。
func HostTemplate(hostID string, validity time.Duration) LeafTemplate {
	uri := MachineURI(KindHost, hostID)
	return LeafTemplate{
		Issuer: KindHost, CommonName: uri, URI: uri,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		Validity:    validity,
	}
}

// GatewayTunnelTemplate 是网关的隧道客户端证书：网关中间 CA 签发，URI matr:gateway，30 天。除客户端认证外
// 另带服务端认证：网关副本之间用它做双向 TLS，被连的一方拿它当服务端证书（决定 K-75）。
func GatewayTunnelTemplate() LeafTemplate {
	uri := MachineURI(KindGateway, "")
	return LeafTemplate{
		Issuer: KindGateway, CommonName: uri, URI: uri,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		Validity:    GatewayTunnelValidity,
	}
}

// IngressTemplate 是 hub 入口证书：服务端中间 CA 签发，1 年，只有服务端认证。主体备用名是入口地址与认证源
// 主机名的并集：认证源与入口共用同一个监听与同一张证书（RFC 0001 §6.10，决定 H-2；MCP 规格 W4）。
func IngressTemplate(ingress, authOrigin Names) LeafTemplate {
	n := ingress.Union(authOrigin)
	return LeafTemplate{
		Issuer: KindServer, CommonName: "matr-apiserver",
		DNSNames: n.DNS, IPAddresses: n.IPs,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		Validity:    IngressValidity,
	}
}

// RegistryTemplate 是内置仓库的服务端证书：服务端中间 CA 签发，1 年，只有服务端认证（RFC 0002 §4.3 证书表；
// 供应链规格 SC-W10）。
func RegistryTemplate(names Names) LeafTemplate {
	n := names.Union()
	return LeafTemplate{
		Issuer: KindServer, CommonName: "matr-registry",
		DNSNames: n.DNS, IPAddresses: n.IPs,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		Validity:    RegistryValidity,
	}
}

// validate 核对模板自洽，并且是签发者 ca 能签的那一类。
func (t *LeafTemplate) validate(ca *CA) error {
	if ca == nil || ca.Key == nil {
		return errors.New("issuing CA has no private key")
	}
	if !t.Issuer.Valid() {
		return fmt.Errorf("template has unknown issuer kind %q", t.Issuer)
	}
	if ca.Kind != t.Issuer {
		return fmt.Errorf("a %s certificate must be issued by the %s intermediate CA, not by %q", t.Issuer, t.Issuer, ca.Kind)
	}
	allowed := IntermediateEKU(ca.Kind)
	if len(t.ExtKeyUsage) == 0 {
		return errors.New("template has no extended key usage")
	}
	for _, u := range t.ExtKeyUsage {
		if !slices.Contains(allowed, u) {
			return fmt.Errorf("extended key usage %v is not allowed under the %s intermediate CA", u, ca.Kind)
		}
	}
	switch {
	case t.Validity <= 0:
		return errors.New("template validity must be positive")
	case t.Issuer == KindAgent && (t.Validity < MinAgentValidity || t.Validity > MaxAgentValidity):
		return fmt.Errorf("agent certificate validity %s is outside [%s, %s]", t.Validity, MinAgentValidity, MaxAgentValidity)
	case t.Issuer.machine() && t.Validity > MaxAgentValidity:
		return fmt.Errorf("%s certificate validity %s exceeds %s", t.Issuer, t.Validity, MaxAgentValidity)
	case t.Validity > IntermediateValidity:
		return fmt.Errorf("certificate validity %s exceeds the intermediate CA validity", t.Validity)
	}
	if t.Issuer.machine() {
		// 机器身份证书只带一个 URI，与种类一致；不带 DNS、IP（CSR 里请求了也不签，RFC 0002 §4.3）。
		if len(t.DNSNames) > 0 || len(t.IPAddresses) > 0 {
			return fmt.Errorf("%s certificates carry no DNS or IP names", t.Issuer)
		}
		u, err := url.Parse(t.URI)
		if err != nil {
			return fmt.Errorf("invalid identity URI %q: %w", t.URI, err)
		}
		kind, id, err := parseIdentityURI(u)
		if err != nil {
			return err
		}
		if kind != t.Issuer || MachineURI(kind, id) != t.URI {
			return fmt.Errorf("identity URI %q does not belong under the %s intermediate CA", t.URI, t.Issuer)
		}
		return nil
	}
	if t.URI != "" {
		return fmt.Errorf("%s certificates carry no identity URI", t.Issuer)
	}
	if len(t.DNSNames) == 0 && len(t.IPAddresses) == 0 {
		return errors.New("server certificate needs at least one DNS name or IP address")
	}
	for _, d := range t.DNSNames {
		if err := checkDNSName(d); err != nil {
			return err
		}
	}
	return nil
}

// SignLeaf 用中间 CA 按模板为 pub 签一张叶子证书。CSR 里除公钥之外的一切都由模板决定（RFC 0002 §4.3：
// 注册控制器只取 CSR 里的公钥）。pub 必须是 ECDSA P-256。
func SignLeaf(ca *CA, pub crypto.PublicKey, t LeafTemplate, now time.Time) (*x509.Certificate, error) {
	if err := t.validate(ca); err != nil {
		return nil, err
	}
	if err := checkSigningKey(pub); err != nil {
		return nil, err
	}
	sn, err := serialNumber()
	if err != nil {
		return nil, err
	}
	nb := notBefore(now, t.NotBeforeFloor)
	na := notAfter(now, t.Validity, ca.Cert)
	if !nb.Before(na) {
		return nil, fmt.Errorf("certificate would never be valid (notBefore %s, notAfter %s)", nb, na)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: t.CommonName, Organization: []string{organization}},
		NotBefore:             nb,
		NotAfter:              na,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           slices.Clone(t.ExtKeyUsage),
		BasicConstraintsValid: true,
		DNSNames:              slices.Clone(t.DNSNames),
		IPAddresses:           slices.Clone(t.IPAddresses),
	}
	if t.URI != "" {
		u, err := url.Parse(t.URI)
		if err != nil {
			return nil, err
		}
		tmpl.URIs = []*url.URL{u}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, pub, ca.Key)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// IssueLeaf 生成一把 P-256 私钥并按模板签发：用于私钥由签发方生成的证书（入口、仓库、网关隧道证书）。
func IssueLeaf(ca *CA, t LeafTemplate, now time.Time) (*Leaf, error) {
	key, err := newKey()
	if err != nil {
		return nil, err
	}
	cert, err := SignLeaf(ca, key.Public(), t, now)
	if err != nil {
		return nil, err
	}
	return &Leaf{Cert: cert, Key: key, Chain: []*x509.Certificate{ca.Cert}}, nil
}
