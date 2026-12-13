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

package preflight

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// OSNetwork 是 Network 的本机实现。
type OSNetwork struct{}

var _ Network = OSNetwork{}

// LookupHost 实现 Network：用 Go 的解析器读主机的 /etc/hosts 与 resolv.conf。
func (OSNetwork) LookupHost(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

// DialTCP 实现 Network。
func (OSNetwork) DialTCP(ctx context.Context, address string, timeout time.Duration) error {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return c.Close()
}

// ARPProbe 实现 Network（Linux 上用 AF_PACKET 套接字，要 CAP_NET_RAW）。
func (OSNetwork) ARPProbe(ctx context.Context, iface string, src, target netip.Addr, tries int, wait time.Duration) (net.HardwareAddr, bool, error) {
	return osARPProbe(ctx, iface, src, target, tries, wait)
}

// TLSProbe 是 HubProbe 的实现：连 hub 入口与内置仓库并做 TLS 校验。信任怎样配由调用方决定（主机 agent 用
// 它连 hub 的同一套配置：入口信任锚为唯一信任锚，必要时核对服务端中间 CA），这里只要求配置不是“不校验”。
type TLSProbe struct {
	// HubAddress 是 hub 入口的 host:port（agent 的 hub.dialAddress，或 hub.url 的主机与端口）。
	HubAddress string
	// HubTLS 是连 hub 的 TLS 配置；ServerName 取 hub.url 的主机名（决定 L-24）。
	HubTLS *tls.Config
	// RegistryAddress 是内置仓库的 host:port；为空时 ProbeRegistry 报错。
	RegistryAddress string
	// RegistryTLS 以平台根 CA 校验仓库证书（RFC 0002 §4.3）。
	RegistryTLS *tls.Config
	// Timeout 是每次探测的上限；为 0 时取 10 秒。
	Timeout time.Duration
	// DialContext 用来建 TCP 连接；为空时用 net.Dialer。
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)
}

var _ HubProbe = (*TLSProbe)(nil)

func (p *TLSProbe) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return 10 * time.Second
}

func (p *TLSProbe) dial() func(ctx context.Context, network, address string) (net.Conn, error) {
	if p.DialContext != nil {
		return p.DialContext
	}
	d := &net.Dialer{Timeout: p.timeout()}
	return d.DialContext
}

// checkTLSConfig 拒绝证明不了什么的配置：跳过校验而又没有自己的校验回调；或者没有给信任锚（RootCAs 为空）
// 也没有回调——Go 这时按系统根证书校验，任何公共 CA 给 hub 名字签的证书都能让 N-03 通过，而 N-03 要证明的是
// 入口信任锚（RFC 0002 §4.2 第 5 步、§4.3），N-11 要的是平台根 CA。
func checkTLSConfig(c *tls.Config) error {
	if c == nil {
		return errors.New("no TLS configuration")
	}
	custom := c.VerifyConnection != nil || c.VerifyPeerCertificate != nil
	switch {
	case c.InsecureSkipVerify && !custom:
		return errors.New("TLS configuration skips verification")
	case c.RootCAs == nil && !custom:
		return errors.New("TLS configuration has no root CAs (it would trust the system roots instead of the pinned anchor)")
	}
	return nil
}

// DialHub 实现 HubProbe：TCP 连上并完成 TLS 握手（握手里做证书校验）。
func (p *TLSProbe) DialHub(ctx context.Context) error {
	if err := checkTLSConfig(p.HubTLS); err != nil {
		return fmt.Errorf("hub %s: %w", p.HubAddress, err)
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()
	raw, err := p.dial()(ctx, "tcp", p.HubAddress)
	if err != nil {
		return fmt.Errorf("connect to hub %s: %w", p.HubAddress, err)
	}
	c := tls.Client(raw, p.HubTLS.Clone())
	defer func() { _ = c.Close() }()
	if err := c.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("TLS to hub %s: %w", p.HubAddress, err)
	}
	return nil
}

// ProbeRegistry 实现 HubProbe：GET https://<仓库>/v2/，要求 401（仓库要认证，说明到的是仓库本身而不是别的
// 服务；匿名能读的仓库不符合内置仓库的配置）。
func (p *TLSProbe) ProbeRegistry(ctx context.Context) error {
	if p.RegistryAddress == "" {
		return errors.New("no registry address")
	}
	if err := checkTLSConfig(p.RegistryTLS); err != nil {
		return fmt.Errorf("registry %s: %w", p.RegistryAddress, err)
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()
	tr := &http.Transport{TLSClientConfig: p.RegistryTLS.Clone(), DialContext: p.dial(), Proxy: nil, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+p.RegistryAddress+"/v2/", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return fmt.Errorf("registry %s: %w", p.RegistryAddress, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("registry %s: GET /v2/ returned %d, want 401", p.RegistryAddress, resp.StatusCode)
	}
	return nil
}
