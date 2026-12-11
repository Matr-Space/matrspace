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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testNow 带小数秒，顺带覆盖生效时间的取整。
var testNow = time.Date(2026, 12, 11, 8, 30, 0, 300_000_000, time.UTC)

// testPKI 是一套内存里的平台 PKI：根与五个中间 CA。
type testPKI struct {
	root *CA
	ints map[Kind]*CA
}

func newTestPKI(t *testing.T, now time.Time) *testPKI {
	t.Helper()
	root, err := NewRoot(now)
	if err != nil {
		t.Fatal(err)
	}
	p := &testPKI{root: root, ints: map[Kind]*CA{}}
	for _, k := range Kinds {
		ca, err := IssueIntermediate(root, k, now)
		if err != nil {
			t.Fatalf("issue %s intermediate: %v", k, err)
		}
		p.ints[k] = ca
	}
	return p
}

func (p *testPKI) roots() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(p.root.Cert)
	return pool
}

func mustNames(t *testing.T, hosts ...string) Names {
	t.Helper()
	n, err := ParseNames(hosts...)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// rawCert 绕开模板直接用 crypto/x509 签一张证书，用来构造模板签不出的反例。
func rawCert(t *testing.T, tmpl *x509.Certificate, parent *x509.Certificate, parentKey any) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if tmpl.SerialNumber == nil {
		tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	}
	if parent == nil {
		parent, parentKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, key.Public(), parentKey)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c, key
}

// writeAlphaDir 照 v0.3.0-alpha.1 的 internal/pki 写一个目录：路径长度 0 的根（SEC 1 私钥），根直接签的入口证书。
func writeAlphaDir(t *testing.T, dir string, now time.Time, dns []string, ips []net.IP) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "MatrSpace root CA", Organization: []string{"MatrSpace"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(RootValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	root, rootKey := rawCert(t, rootTmpl, nil, nil)
	leaf, leafKey := rawCert(t, &x509.Certificate{
		Subject:     pkix.Name{CommonName: "matr-apiserver", Organization: []string{"MatrSpace"}},
		NotBefore:   now.Add(-time.Hour),
		NotAfter:    now.Add(IngressValidity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    dns,
		IPAddresses: ips,
	}, root, rootKey)
	write := func(name, typ string, der []byte, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), mode); err != nil {
			t.Fatal(err)
		}
	}
	rk, err := x509.MarshalECPrivateKey(rootKey)
	if err != nil {
		t.Fatal(err)
	}
	lk, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	write(RootKeyFile, "EC PRIVATE KEY", rk, 0o600)
	write(RootCertFile, "CERTIFICATE", root.Raw, 0o644)
	write(IngressKeyFile, "EC PRIVATE KEY", lk, 0o600)
	write(IngressCertFile, "CERTIFICATE", leaf.Raw, 0o644)
}

// handshake 用 dir 里的 tls.crt、tls.key 起一个 TLS 服务端，客户端只信任 ca.crt、以 serverName 连接：
// 等同于 install.sh 与 smoke-hub.sh 的 curl --cacert ca.crt。
func handshake(t *testing.T, dir, certFile, keyFile, serverName string, at time.Time) error {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, certFile), filepath.Join(dir, keyFile))
	if err != nil {
		t.Fatal(err)
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, RootCertFile))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("ca.crt has no certificate")
	}
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	serverErr := make(chan error, 1)
	go func() {
		defer func() { _ = serverConn.Close() }()
		// 不发会话票据：net.Pipe 没有缓冲，握手之后服务端写票据会一直等客户端来读。
		s := tls.Server(serverConn, &tls.Config{Certificates: []tls.Certificate{pair}, SessionTicketsDisabled: true,
			Time: func() time.Time { return at }})
		err := s.Handshake()
		if err == nil {
			_, _ = io.Copy(io.Discard, s)
		}
		serverErr <- err
	}()
	c := tls.Client(clientConn, &tls.Config{RootCAs: pool, ServerName: serverName, Time: func() time.Time { return at }})
	err = c.Handshake()
	_ = c.Close()
	if serr := <-serverErr; err == nil {
		return serr
	}
	return err
}
