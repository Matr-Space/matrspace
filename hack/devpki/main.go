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

// Command devpki 生成本地开发用的 CA 与网关证书（make dev-pki 调用）。开发环境同样走 TLS：agent 的
// --hub-address 只接受 https，会话 cookie 带 __Host- 前缀与 Secure（RFC 0001 §6.2），网关的 mTLS 与
// 隧道的两层 TLS 只在 TLS 下存在（RFC 0002 §9.5）。
//
// 只用标准库（crypto/x509），不引入新工具。产物写进 --out（默认 hack/.pki/，已在 .gitignore）：
//
//	ca.crt、ca.key     开发 CA。已存在时复用，免得每次都要重新信任
//	tls.crt、tls.key   网关的服务端证书，每次重签；SAN 含 127.0.0.1、::1、localhost，加上 --ip 与 --dns
//
// 只用于开发：私钥不加密，有效期是固定的开发值。正式环境的入口证书见 RFC 0002 §4.3 与 charts/matrspace。
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	caValidity     = 5 * 365 * 24 * time.Hour
	serverValidity = 365 * 24 * time.Hour
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("devpki", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", filepath.Join("hack", ".pki"), "产物目录")
	ips := fs.String("ip", "", "网关证书额外的 IP SAN，逗号分隔（例如 hub 节点在 kind 网络里的地址）")
	dns := fs.String("dns", "", "网关证书额外的 DNS SAN，逗号分隔（例如 matr-apiserver.matr-platform.svc）")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	sans, err := parseSANs(*ips, *dns)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "devpki:", err)
		return 2
	}
	if err := generate(*out, sans, time.Now()); err != nil {
		_, _ = fmt.Fprintln(stderr, "devpki:", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "开发 CA：%s\n网关证书：%s（SAN：%s）\n",
		filepath.Join(*out, "ca.crt"), filepath.Join(*out, "tls.crt"), sans)
	return 0
}

// subjectAltNames 是网关证书的主体备用名。
type subjectAltNames struct {
	IPs []net.IP
	DNS []string
}

func (s subjectAltNames) String() string {
	parts := make([]string, 0, len(s.IPs)+len(s.DNS))
	for _, ip := range s.IPs {
		parts = append(parts, ip.String())
	}
	parts = append(parts, s.DNS...)
	return strings.Join(parts, ", ")
}

func parseSANs(ips, dns string) (subjectAltNames, error) {
	s := subjectAltNames{IPs: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, DNS: []string{"localhost"}}
	for _, v := range splitList(ips) {
		ip := net.ParseIP(v)
		if ip == nil {
			return s, fmt.Errorf("--ip: %q 不是 IP 地址", v)
		}
		s.IPs = append(s.IPs, ip)
	}
	s.DNS = append(s.DNS, splitList(dns)...)
	return s, nil
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func generate(dir string, sans subjectAltNames, now time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	caCert, caKey, err := loadOrCreateCA(dir, now)
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "matr-apiserver (development)"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(serverValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  sans.IPs,
		DNSNames:     sans.DNS,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	if err := writePEM(filepath.Join(dir, "tls.crt"), "CERTIFICATE", der, 0o644); err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	return writePEM(filepath.Join(dir, "tls.key"), "EC PRIVATE KEY", keyDER, 0o600)
}

func loadOrCreateCA(dir string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certPath, keyPath := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
	certPEM, err := os.ReadFile(certPath)
	switch {
	case err == nil:
		keyPEM, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, nil, fmt.Errorf("有 %s 却读不到 %s：%w", certPath, keyPath, err)
		}
		return parseCA(certPEM, keyPEM)
	case !errors.Is(err, os.ErrNotExist):
		return nil, nil, err
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "MatrSpace development CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	if err := writePEM(keyPath, "EC PRIVATE KEY", keyDER, 0o600); err != nil {
		return nil, nil, err
	}
	if err := writePEM(certPath, "CERTIFICATE", der, 0o644); err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func parseCA(certPEM, keyPEM []byte) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	if cb == nil || kb == nil {
		return nil, nil, errors.New("开发 CA 不是 PEM 格式")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if !cert.IsCA {
		return nil, nil, errors.New("ca.crt 不是 CA 证书")
	}
	return cert, key, nil
}

func writePEM(path, typ string, der []byte, mode os.FileMode) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), mode)
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n
}
