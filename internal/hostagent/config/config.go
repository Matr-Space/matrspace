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

// Package config 是主机 agent 的配置文件（/etc/matr-hostagent/config.json；实现规格 lifecycle
// §9.2.1）与它在主机上的目录布局（§9.1）。
//
// 配置由 matr-hostagent install 按入网命令的参数写入（hub 地址、入口信任锚指纹、期望的版本清单
// digest），之后只有 Remediate 的 N-04 修复会改它（追加 hosts 条目）。它决定 agent 连谁、信谁，
// 所以读取时严格：未知字段、尾随内容、组或其他用户可写、属主不对都拒绝，agent 不带着猜出来的配置
// 运行。
//
// 没有 DNS 的站点（决定 L-24）：Hub.URL 是 TLS 名字，Hub.DialAddress（ip:端口，可选）是实际拨号的
// 地址，主机不需要 /etc/hosts 就能连上 hub。
//
// 开发根公钥（DevTrustRoots）只有开发构建接受（internal/supplychain/trust 的 devTrustRootsAllowed，
// P0.8 的做法）：发布构建读到带开发根的配置直接报错，不忽略——忽略会让人以为开发根生效了。
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
	"k8s.io/apimachinery/pkg/util/validation"

	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

// FileMode 是配置文件的权限。
const FileMode = 0o600

// MaxFileBytes 是配置文件的大小上限。
const MaxFileBytes = 64 << 10

const (
	maxHostsEntries  = 32
	maxNamesPerEntry = 8
	maxDevTrustRoots = 4
)

// Config 是配置文件的内容。
type Config struct {
	// Hub 是 hub 的地址与入口信任锚。
	Hub Hub `json:"hub"`
	// ExpectedManifestDigest 是入网命令给出的版本清单 digest：第一次 StageArtifacts 验签后的清单
	// 必须是它（实现规格 lifecycle §9.7.3 第 2 步）。
	ExpectedManifestDigest string `json:"expectedManifestDigest"`
	// HostsEntries 是 N-04 修复写进 /etc/hosts 平台管理段的条目，只由 Remediate 改。
	HostsEntries []HostsEntry `json:"hostsEntries,omitempty"`
	// DevTrustRoots 是开发根公钥（PEM 文件的绝对路径），只有开发构建接受。
	DevTrustRoots []string `json:"devTrustRoots,omitempty"`
}

// Hub 是 hub 的地址与入口信任锚。
type Hub struct {
	// URL 是 hub 的 https 地址，主机名同时是 TLS 校验的名字，例如 https://hub.example.com:443。
	URL string `json:"url"`
	// DialAddress 是实际拨号的 ip:端口（可选，L-24）；为空时按 URL 解析。
	DialAddress string `json:"dialAddress,omitempty"`
	// IngressFingerprint 是入口信任锚的 SPKI 指纹 sha256:<hex>（K-53 的 --ingress-fingerprint）。
	IngressFingerprint string `json:"ingressFingerprint"`
}

// HostsEntry 是一条 hosts 条目。
type HostsEntry struct {
	IP    string   `json:"ip"`
	Names []string `json:"names"`
}

// ErrInvalid 表示配置不合规。
var ErrInvalid = errors.New("invalid host agent config")

// devRootsAllowed 由测试替换。
var devRootsAllowed = trust.DevTrustRootsAllowed

// Validate 核对配置。
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...))
	}
	if _, err := parseHubURL(c.Hub.URL); err != nil {
		add("hub.url: %v", err)
	}
	if c.Hub.DialAddress != "" {
		if err := validateDialAddress(c.Hub.DialAddress); err != nil {
			add("hub.dialAddress: %v", err)
		}
	}
	if fp, err := pki.NormalizeFingerprint(c.Hub.IngressFingerprint); err != nil || fp != c.Hub.IngressFingerprint {
		add("hub.ingressFingerprint %q is not a normalized sha256:<hex> SPKI fingerprint", c.Hub.IngressFingerprint)
	}
	if d, err := digest.Parse(c.ExpectedManifestDigest); err != nil || d.Algorithm() != digest.SHA256 {
		add("expectedManifestDigest %q is not sha256:<64 lowercase hex>", c.ExpectedManifestDigest)
	}
	if len(c.HostsEntries) > maxHostsEntries {
		add("hostsEntries: %d entries, at most %d", len(c.HostsEntries), maxHostsEntries)
	}
	seen := map[string]bool{}
	for i, e := range c.HostsEntries {
		if a, err := netip.ParseAddr(e.IP); err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() || a.String() != e.IP {
			add("hostsEntries[%d].ip %q is not a canonical unicast IP address", i, e.IP)
		}
		if len(e.Names) == 0 || len(e.Names) > maxNamesPerEntry {
			add("hostsEntries[%d]: %d names, want 1 to %d", i, len(e.Names), maxNamesPerEntry)
		}
		for _, n := range e.Names {
			switch {
			case len(validation.IsDNS1123Subdomain(n)) > 0:
				add("hostsEntries[%d]: name %q is not a lowercase DNS name", i, n)
			case n == "localhost" || strings.HasSuffix(n, ".localhost"):
				add("hostsEntries[%d]: name %q is reserved", i, n)
			case seen[n]:
				add("hostsEntries[%d]: name %q appears twice", i, n)
			}
			seen[n] = true
		}
	}
	if len(c.DevTrustRoots) > 0 && !devRootsAllowed() {
		errs = append(errs, fmt.Errorf("%w: devTrustRoots: %w", ErrInvalid, trust.ErrDevRootsNotAllowed))
	}
	if len(c.DevTrustRoots) > maxDevTrustRoots {
		add("devTrustRoots: %d entries, at most %d", len(c.DevTrustRoots), maxDevTrustRoots)
	}
	for i, p := range c.DevTrustRoots {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			add("devTrustRoots[%d] %q is not a clean absolute path", i, p)
		}
	}
	return errors.Join(errs...)
}

// HubURL 返回解析后的 Hub.URL（只在 Validate 通过后调用）。
func (c *Config) HubURL() (*url.URL, error) { return parseHubURL(c.Hub.URL) }

// parseHubURL 只接受 https://<主机>[:端口][/]：主机是小写 DNS 名或 IP，没有用户信息、查询、片段与
// 路径。agent 拼出的 /host/v1/... 路径都相对于它。
func parseHubURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}
	switch {
	case u.Scheme != "https":
		return nil, errors.New("scheme must be https")
	case u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "":
		return nil, errors.New("no user info, query or fragment")
	case u.Path != "" && u.Path != "/":
		return nil, errors.New("no path")
	case u.Host == "":
		return nil, errors.New("no host")
	}
	host := u.Hostname()
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() {
			return nil, fmt.Errorf("host %q is not a unicast address", host)
		}
	} else if msgs := validation.IsDNS1123Subdomain(host); len(msgs) > 0 {
		return nil, fmt.Errorf("host %q is not a lowercase DNS name: %v", host, msgs)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return nil, fmt.Errorf("port %q", p)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("empty port")
	}
	return u, nil
}

func validateDialAddress(s string) error {
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return fmt.Errorf("%q is not ip:port: %w", s, err)
	}
	a := ap.Addr()
	if a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() || ap.Port() == 0 {
		return fmt.Errorf("%q is not a unicast ip:port", s)
	}
	if ap.String() != s {
		return fmt.Errorf("%q is not in canonical form (%s)", s, ap)
	}
	return nil
}

// Decode 严格解析并校验配置。
func Decode(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalid, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after the config object", ErrInvalid)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Encode 返回配置文件的内容（缩进的 JSON 加换行）。
func Encode(c *Config) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Load 读出并校验 path 处的配置。
func Load(path string) (*Config, error) {
	data, err := atomicfile.Read(path, MaxFileBytes)
	if err != nil {
		return nil, fmt.Errorf("host agent config: %w", err)
	}
	return Decode(data)
}

// Save 校验后原子写入 path（install 用）。
func Save(path string, c *Config) error {
	data, err := Encode(c)
	if err != nil {
		return err
	}
	return atomicfile.Update(path, FileMode, MaxFileBytes, func([]byte, bool) ([]byte, error) { return data, nil })
}

// Update 在排他锁下读出 path 处的配置，交给 fn 修改，校验后写回（N-04 修复追加 hosts 条目用）。
// 文件不存在或不合规时不调用 fn。
func Update(path string, fn func(*Config) error) (*Config, error) {
	var out *Config
	err := atomicfile.Update(path, FileMode, MaxFileBytes, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, fmt.Errorf("host agent config %s does not exist", path)
		}
		c, err := Decode(cur)
		if err != nil {
			return nil, err
		}
		if err := fn(c); err != nil {
			return nil, err
		}
		next, err := Encode(c)
		if err != nil {
			return nil, err
		}
		out = c
		return next, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
