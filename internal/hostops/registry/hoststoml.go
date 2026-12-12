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

package registry

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DefaultContainerdCertsDir 是 containerd CRI 的 registry config_path（containerd 2.3 的默认配置里就是它）。
const DefaultContainerdCertsDir = "/etc/containerd/certs.d"

// hostsTOMLFile 是 certs.d/<主机>/ 下的配置文件名。
const hostsTOMLFile = "hosts.toml"

// dnsNameRE 是主机名：点分的 DNS 标签。
var dnsNameRE = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)

// ParseAddress 校验仓库地址 <主机>:<端口>（主机是 DNS 名或 IP，IPv6 带方括号），返回主机与端口。
func ParseAddress(address string) (host string, port int, err error) {
	h, p, err := net.SplitHostPort(address)
	if err != nil {
		return "", 0, fmt.Errorf("registry address %q: %w", address, err)
	}
	port, err = strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("registry address %q: invalid port %q", address, p)
	}
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Zone() != "" {
			return "", 0, fmt.Errorf("registry address %q: zoned IPv6 addresses are not supported", address)
		}
		if a.Is6() != strings.HasPrefix(address, "[") {
			return "", 0, fmt.Errorf("registry address %q: IPv6 hosts and only IPv6 hosts go in brackets", address)
		}
		return h, port, nil
	}
	if len(h) > 253 || !dnsNameRE.MatchString(h) {
		return "", 0, fmt.Errorf("registry address %q: invalid host %q", address, h)
	}
	return h, port, nil
}

// ContainerdHostDir 返回某个仓库地址在 certs.d 下的目录：<certsDir>/<主机>:<端口>。containerd 在 Unix 上依次找
// <主机>_<端口>_、<主机>:<端口>、_default（core/remotes/docker/config/config_unix.go），第二种与地址写法一致，
// 运维一眼能认出来。
func ContainerdHostDir(certsDir, address string) (string, error) {
	if _, _, err := ParseAddress(address); err != nil {
		return "", err
	}
	if certsDir == "" {
		certsDir = DefaultContainerdCertsDir
	}
	if err := checkAbsDir(certsDir); err != nil {
		return "", fmt.Errorf("containerd certs directory: %w", err)
	}
	return path.Join(certsDir, address), nil
}

// RenderContainerdHostsTOML 渲染 certs.d/<主机>:<端口>/hosts.toml（实现规格 supplychain §12.3）：只拉取与解析
// （不推送），用 caPath 的证书验仓库的服务端证书。
//
// 除了规格里的 [host."https://…"] 表，顶层的 server 也带同样的 capabilities 与 ca：containerd 先试 host 表里的
// 地址，失败后再回落到 server（core/remotes/docker/config/hosts.go 把 server 追加在最后，没写 capabilities 时
// 默认全开、没写 ca 时只用系统根证书）。两处指向同一个仓库，配置不一致的话，回落那一次会报一个误导人的 x509
// 错误，还会带上 push 能力。
func RenderContainerdHostsTOML(address, caPath string) ([]byte, error) {
	if _, _, err := ParseAddress(address); err != nil {
		return nil, err
	}
	if !path.IsAbs(caPath) || path.Clean(caPath) != caPath || strings.ContainsAny(caPath, "\"\\\n\r\t") {
		return nil, fmt.Errorf("CA path %q must be a clean absolute path without quotes, backslashes or control characters", caPath)
	}
	server := "https://" + address
	toml := `# 由 MatrSpace 生成（hostops/registry）：hub 内置仓库 ` + address + ` 的 containerd 主机配置，重新安装时会被覆盖。
server = "` + server + `"
capabilities = ["pull", "resolve"]
ca = "` + caPath + `"

[host."` + server + `"]
  capabilities = ["pull", "resolve"]
  ca = "` + caPath + `"
`
	return []byte(toml), nil
}

// WriteContainerdHost 在 root 下写 certs.d/<地址>/hosts.toml 与 ca.crt（都是 root 所有、0644，目录 0755），
// 内容没变的文件不动。root 为空或 / 表示本机的根文件系统。caPEM 必须是可解析的 PEM 证书。
func WriteContainerdHost(root, certsDir, address string, caPEM []byte) ([]FileChange, error) {
	if err := checkCAPEM(caPEM); err != nil {
		return nil, err
	}
	dir, err := ContainerdHostDir(certsDir, address)
	if err != nil {
		return nil, err
	}
	caPath := path.Join(dir, CAFile)
	toml, err := RenderContainerdHostsTOML(address, caPath)
	if err != nil {
		return nil, err
	}
	fsys := hostFS{root: root}
	if err := fsys.mkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var changes []FileChange
	for _, f := range []struct {
		path string
		data []byte
	}{{caPath, caPEM}, {path.Join(dir, hostsTOMLFile), toml}} {
		c, err := fsys.writeFile(f.path, f.data, 0o644, nil)
		if err != nil {
			return changes, err
		}
		changes = append(changes, FileChange{Path: f.path, Change: c})
	}
	return changes, nil
}

// checkCAPEM 要求数据里至少有一张证书、全是证书。
func checkCAPEM(data []byte) error {
	certs, err := parseCertsPEM(data)
	if err != nil {
		return fmt.Errorf("CA certificate: %w", err)
	}
	for _, c := range certs {
		if !c.IsCA {
			return fmt.Errorf("CA certificate %q is not a CA", c.Subject)
		}
	}
	return nil
}

// hostFS 把绝对路径落到 root 之下（root 为空时是本机根目录），测试用临时目录当 root。
type hostFS struct {
	root string
	// chown 非空时在文件改名就位之前设置属主。
	chown func(path string, uid, gid int) error
}

func (h hostFS) real(p string) string {
	if h.root == "" {
		return filepath.FromSlash(p)
	}
	return filepath.Join(h.root, filepath.FromSlash(p))
}

func (h hostFS) mkdirAll(p string, mode os.FileMode) error {
	if err := os.MkdirAll(h.real(p), mode); err != nil {
		return fmt.Errorf("create directory %s: %w", p, err)
	}
	return nil
}

// owner 是文件的属主与组。
type owner struct{ uid, gid int }

// readFile 读一个已有的普通文件；不存在时返回的错误满足 errors.Is(err, os.ErrNotExist)。符号链接与别的非
// 普通文件报错而不跟随：以 root 读到链接指向的文件（比如把口令文件换成指向别处的链接）会把那里的内容当成
// 自己的。
func (h hostFS) readFile(p string) ([]byte, error) {
	full := h.real(p)
	st, err := os.Lstat(full)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	if !st.Mode().IsRegular() {
		return nil, notRegularError(p, st)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	return data, nil
}

// notRegularError 说明某个位置上不是普通文件、不会去跟随或替换它。
func notRegularError(p string, st os.FileInfo) error {
	kind := "special file"
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		kind = "symbolic link"
	case st.IsDir():
		kind = "directory"
	}
	return fmt.Errorf("%s is a %s, not a regular file; refusing to follow or replace it", p, kind)
}

// writeFile 原子地写一个文件：同目录的临时文件写好、设好权限与属主、落盘后改名覆盖。内容没变时只校正权限与
// 属主。已有的是符号链接或别的非普通文件时报错：校正权限与属主会跟随链接改到别处。返回做了什么。
func (h hostFS) writeFile(p string, data []byte, mode os.FileMode, own *owner) (Change, error) {
	full := h.real(p)
	old, err := h.readFile(p)
	switch {
	case err == nil && string(old) == string(data):
		if err := os.Chmod(full, mode); err != nil {
			return "", fmt.Errorf("chmod %s: %w", p, err)
		}
		if err := h.setOwner(full, p, own); err != nil {
			return "", err
		}
		return Unchanged, nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	change := Updated
	if err != nil {
		change = Created
	}

	tmp, err := os.CreateTemp(filepath.Dir(full), "."+filepath.Base(full)+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("write %s: %w", p, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // 改名成功后它已不存在
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write %s: %w", p, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write %s: %w", p, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write %s: %w", p, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("write %s: %w", p, err)
	}
	if err := h.setOwner(tmpName, p, own); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return "", fmt.Errorf("write %s: %w", p, err)
	}
	return change, nil
}

func (h hostFS) setOwner(full, p string, own *owner) error {
	if own == nil || h.chown == nil {
		return nil
	}
	if err := h.chown(full, own.uid, own.gid); err != nil {
		return fmt.Errorf("chown %s: %w", p, err)
	}
	return nil
}

// parseCertsPEM 解析 PEM 里的全部证书；没有证书或夹着别的 PEM 块时报错。
func parseCertsPEM(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	rest := data
	for {
		block, r := pem.Decode(rest)
		if block == nil {
			break
		}
		rest = r
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("unexpected PEM block %q", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, c)
	}
	if len(certs) == 0 {
		return nil, errors.New("no PEM certificate found")
	}
	if strings.TrimSpace(string(rest)) != "" {
		return nil, errors.New("trailing data after the PEM certificates")
	}
	return certs, nil
}
