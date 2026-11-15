// Package pki 生成验证用的证书：一个根 CA、agent 中间 CA、网关中间 CA，以及各集群的 agent 证书、
// 网关入口证书、网关隧道客户端证书（matr:gateway）与 proxy-server 用的证书。
//
// 身份写法只服务于本验证：agent 证书的 CN 为 "matr:agent:<集群 ID>"，DNS SAN 为集群 ID；
// 网关隧道客户端证书的 CN 为 "matr:gateway"。正式格式见 RFC 0002 §4.3。
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	AgentCNPrefix = "matr:agent:"
	GatewayCN     = "matr:gateway"
)

// ClusterID 返回第 i 个模拟集群的 ID。
func ClusterID(i int) string { return fmt.Sprintf("cl-%04d", i) }

type pair struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newKey() *ecdsa.PrivateKey {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return k
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		panic(err)
	}
	return n
}

func sign(tmpl *x509.Certificate, parent *pair, key *ecdsa.PrivateKey) *pair {
	p := parent
	if p == nil {
		p = &pair{cert: tmpl, key: key}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.cert, &key.PublicKey, p.key)
	if err != nil {
		panic(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		panic(err)
	}
	return &pair{cert: c, key: key}
}

func ca(cn string, parent *pair) *pair {
	t := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(30 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	return sign(t, parent, newKey())
}

func leaf(cn string, dns []string, ips []net.IP, parent *pair, usages ...x509.ExtKeyUsage) *pair {
	t := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     dns,
		IPAddresses:  ips,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  usages,
	}
	return sign(t, parent, newKey())
}

func write(dir, name string, p *pair, chain ...*pair) error {
	var cb []byte
	cb = append(cb, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.cert.Raw})...)
	for _, c := range chain {
		cb = append(cb, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw})...)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".crt"), cb, 0o644); err != nil {
		return err
	}
	kd, err := x509.MarshalECPrivateKey(p.key)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name+".key"),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600)
}

// Generate 在 dir 下写出全部证书。n 是模拟集群数。
func Generate(dir string, n int) error {
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o755); err != nil {
		return err
	}
	root := ca("v03 root CA", nil)
	agentCA := ca("v03 agent CA", root)
	gwCA := ca("v03 gateway CA", root)
	// 另一个与平台无关的 CA，用于“别的 CA 签发的证书”这类反例。
	rogue := ca("v03 rogue CA", nil)

	for _, x := range []struct {
		n string
		p *pair
	}{{"root-ca", root}, {"agent-ca", agentCA}, {"gateway-ca", gwCA}, {"rogue-ca", rogue}} {
		if err := write(dir, x.n, x.p); err != nil {
			return err
		}
	}
	local := []net.IP{net.ParseIP("127.0.0.1")}
	srv := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	both := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}

	// 网关入口证书（外层 TLS 的服务端证书）。
	if err := write(dir, "entry", leaf("hub-entry", []string{"localhost", "hub.v03.test"}, local, gwCA, srv...), gwCA); err != nil {
		return err
	}
	// 网关隧道客户端证书（内层 TLS 的客户端证书、peer 之间的双向 TLS 证书）。
	if err := write(dir, "gateway", leaf(GatewayCN, []string{"localhost", "gateway.v03.test"}, local, gwCA, both...), gwCA); err != nil {
		return err
	}
	// proxy-server 的服务端证书（agent 端口与 frontend 端口共用），以及网关作为 konnectivity 客户端的证书。
	if err := write(dir, "proxy-server", leaf("proxy-server", []string{"localhost", "proxy-server.v03.test"}, local, gwCA, both...), gwCA); err != nil {
		return err
	}
	for i := 1; i <= n; i++ {
		id := ClusterID(i)
		if err := write(filepath.Join(dir, "agents"), id, leaf(AgentCNPrefix+id, []string{id}, nil, agentCA, both...), agentCA); err != nil {
			return err
		}
	}
	// 别的 CA 签发的、自称集群 1 的证书。
	return write(dir, "rogue-"+ClusterID(1), leaf(AgentCNPrefix+ClusterID(1), []string{ClusterID(1)}, nil, rogue, both...))
}

// LoadPair 读一对证书与私钥。
func LoadPair(dir, name string) (tls.Certificate, error) {
	return tls.LoadX509KeyPair(filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key"))
}

// AgentPair 读集群 id 的 agent 证书。
func AgentPair(dir, id string) (tls.Certificate, error) {
	return LoadPair(filepath.Join(dir, "agents"), id)
}

// Pool 读一个或多个 CA 文件成证书池。
func Pool(dir string, names ...string) (*x509.CertPool, error) {
	p := x509.NewCertPool()
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n+".crt"))
		if err != nil {
			return nil, err
		}
		if !p.AppendCertsFromPEM(b) {
			return nil, fmt.Errorf("no certs in %s", n)
		}
	}
	return p, nil
}

// ErrNotAgent 表示证书不是 agent 证书。
var ErrNotAgent = errors.New("pki: not an agent certificate")

// AgentIDFromChain 校验对端证书链到 agentCA，返回集群 ID（取自 CN 与 DNS SAN，两者须一致）。
// 这是“会话的集群身份只取自客户端证书”（总体设计 4.4）在原型里的实现。
func AgentIDFromChain(chain []*x509.Certificate, roots *x509.CertPool, now time.Time) (string, error) {
	if len(chain) == 0 {
		return "", errors.New("pki: no client certificate")
	}
	inter := x509.NewCertPool()
	for _, c := range chain[1:] {
		inter.AddCert(c)
	}
	if _, err := chain[0].Verify(x509.VerifyOptions{
		Roots: roots, Intermediates: inter, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		return "", fmt.Errorf("pki: verify: %w", err)
	}
	cn := chain[0].Subject.CommonName
	if !strings.HasPrefix(cn, AgentCNPrefix) {
		return "", ErrNotAgent
	}
	id := strings.TrimPrefix(cn, AgentCNPrefix)
	if len(chain[0].DNSNames) != 1 || chain[0].DNSNames[0] != id {
		return "", fmt.Errorf("pki: CN and SAN disagree")
	}
	return id, nil
}
