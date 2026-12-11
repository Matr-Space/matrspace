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
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// hub 主机上 PKI 目录（默认 /etc/matrspace/pki）里的文件。matrctl pki init、import、ingress-cert、
// registry-cert 写，pki publish 读；集群建好之前就要有（决定 K-48，RFC 0004 §17.2 第 3 步）。
//
// ca.crt、tls.crt、tls.key 沿用 v0.3.0-alpha.1 的文件名：install.sh 与 hack/smoke-hub.sh 按这三个名字取
// 根证书与入口证书。tls.crt 与 registry.crt 都是“叶子 + 服务端中间 CA”，只信任 ca.crt 的客户端（curl
// --cacert、浏览器）才验得过。
const (
	RootCertFile     = "ca.crt"
	RootKeyFile      = "ca.key"
	IngressCertFile  = "tls.crt"
	IngressKeyFile   = "tls.key"
	RegistryCertFile = "registry.crt"
	RegistryKeyFile  = "registry.key"

	certFileMode fs.FileMode = 0o644
	keyFileMode  fs.FileMode = 0o600
	dirMode      fs.FileMode = 0o700
)

// IntermediateCertFile 与 IntermediateKeyFile 是中间 CA 在目录里的文件名：<种类>-ca.crt、<种类>-ca.key。
func IntermediateCertFile(k Kind) string { return string(k) + "-ca.crt" }

// IntermediateKeyFile 见 IntermediateCertFile。
func IntermediateKeyFile(k Kind) string { return string(k) + "-ca.key" }

// Change 是一次操作对一组文件（证书与私钥）做了什么。
type Change string

const (
	Unchanged Change = "unchanged"
	Created   Change = "created"
	// Resigned：根 CA 用同一把私钥重签（决定 K-70）。
	Resigned Change = "resigned"
	// Updated：pki import 用同一公钥的另一张根证书替换了目录里的 ca.crt。
	Updated Change = "updated"
	// Reissued：叶子换了新的（续签、主体备用名变了，或原来的不再由当前的服务端中间 CA 签发）。
	Reissued Change = "reissued"
	// Skipped：没给主体备用名，目录里也没有这张证书。
	Skipped Change = "skipped"
)

// Material 是一个 PKI 目录的内容。
type Material struct {
	// Root 的 Key 为 nil 表示根 CA 离线保管（pki import 不把根私钥写进目录）。
	Root          *CA
	Intermediates map[Kind]*CA
	// Ingress 与 Registry 没有签发时为 nil。
	Ingress, Registry *Leaf
}

// Result 是 Init、Import、IssueIngress、IssueRegistry 的结果。
type Result struct {
	Root Change
	// Intermediates 只含这次涉及的中间 CA。
	Intermediates     map[Kind]Change
	Ingress, Registry Change
	Material          *Material
}

// Changed 报告这次是否改了根 CA 或中间 CA（据此决定要不要写 PKI 归档）。
func (r *Result) Changed() bool {
	if r.Root != Unchanged {
		return true
	}
	for _, c := range r.Intermediates {
		if c != Unchanged {
			return true
		}
	}
	return false
}

// InitOptions 是 Init 与 Import 的主体备用名。
type InitOptions struct {
	// Ingress 与 AuthOrigin 一起进入口证书（RFC 0001 §6.10）。都为空时不新签入口证书，已有的照常检查续签。
	Ingress, AuthOrigin Names
	// Registry 是内置仓库证书的主体备用名；为空时同上。
	Registry Names
}

// leafRequest 是对一张服务端证书的要求。
type leafRequest struct {
	names Names // 为空表示沿用现有证书的主体备用名
	// force 为真时不论现有证书是否还能用都重签（续签命令 pki ingress-cert、pki registry-cert）。
	force bool
	// required 为真时既没给名字、目录里也没有证书就报错；否则跳过。
	required bool
}

type plan struct {
	root              *CA // 非 nil 时用它（pki import），否则读目录、没有就生成
	kinds             []Kind
	ingress, registry *leafRequest
}

// Init 是 matrctl pki init（决定 K-48）：在 dir 里读取或生成根 CA（alpha.1 的路径长度 0 的根用同一把私钥
// 重签，决定 K-70）、补齐五个中间 CA，再按 o 签发或续签入口证书与仓库证书。只写文件，不需要集群。
//
// 幂等：已有的根与中间 CA 只核对、不重签；入口与仓库证书在主体备用名相同、仍由当前的服务端中间 CA 签发、
// 剩余有效期不少于三分之一时保持不变（RFC 0002 §4.3 的续签点），所以同样的参数再跑一次，目录逐字节不变。
func Init(dir string, o InitOptions, now time.Time) (*Result, error) {
	return ensure(dir, plan{
		kinds:    Kinds,
		ingress:  &leafRequest{names: o.Ingress.Union(o.AuthOrigin)},
		registry: &leafRequest{names: o.Registry},
	}, now)
}

// Import 是 matrctl pki import（RFC 0002 §4.3 末，用 Helm 装在已有集群上的 hub）：根 CA 由用户自备并离线
// 保管，用它在 dir 里签出缺少的中间 CA 与 o 要求的服务端证书。根私钥只在内存里用，不写进 dir；dir 里只有
// 根证书。dir 里已有别的根时报错。
func Import(dir string, rootCertPEM, rootKeyPEM []byte, o InitOptions, now time.Time) (*Result, error) {
	certs, err := ParseCertsPEM(rootCertPEM)
	if err != nil {
		return nil, fmt.Errorf("root certificate: %w", err)
	}
	if len(certs) != 1 {
		return nil, fmt.Errorf("root certificate file must hold exactly one certificate, has %d", len(certs))
	}
	key, err := ParseKeyPEM(rootKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("root private key: %w", err)
	}
	if !keyMatches(key, certs[0]) {
		return nil, errors.New("root private key does not match the root certificate")
	}
	if err := checkRoot(certs[0]); err != nil {
		if errors.Is(err, errRootPathLenZero) {
			return nil, fmt.Errorf("%w; use a root whose path length allows one intermediate level", err)
		}
		return nil, err
	}
	return ensure(dir, plan{
		root:     &CA{Cert: certs[0], Key: key},
		kinds:    Kinds,
		ingress:  &leafRequest{names: o.Ingress.Union(o.AuthOrigin)},
		registry: &leafRequest{names: o.Registry},
	}, now)
}

// IssueIngress 是续签命令 matrctl pki ingress-cert：确保根与服务端中间 CA（没有就生成），然后总是重签入口证书，
// 写 tls.crt（叶子 + 服务端中间 CA）与 tls.key。ingress 与 authOrigin 都为空时沿用现有证书的主体备用名；
// 目录里也没有入口证书时报错。v0.3.0-alpha.1 的目录（根直接签的入口证书、路径长度 0 的根）由它就地升级。
func IssueIngress(dir string, ingress, authOrigin Names, now time.Time) (*Result, error) {
	return ensure(dir, plan{
		kinds:   []Kind{KindServer},
		ingress: &leafRequest{names: ingress.Union(authOrigin), force: true, required: true},
	}, now)
}

// IssueRegistry 是续签命令 matrctl pki registry-cert：同 IssueIngress，写 registry.crt 与 registry.key
// （供应链规格 SC-W10、§12.3）。
func IssueRegistry(dir string, names Names, now time.Time) (*Result, error) {
	return ensure(dir, plan{
		kinds:    []Kind{KindServer},
		registry: &leafRequest{names: names, force: true, required: true},
	}, now)
}

func ensure(dir string, p plan, now time.Time) (*Result, error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, err
	}
	res := &Result{
		Ingress: Skipped, Registry: Skipped,
		Intermediates: map[Kind]Change{},
		Material:      &Material{Intermediates: map[Kind]*CA{}},
	}
	var (
		root *CA
		err  error
	)
	if p.root != nil {
		root, res.Root, err = importRoot(dir, p.root)
	} else {
		root, res.Root, err = loadOrCreateRoot(dir, now)
	}
	if err != nil {
		return nil, err
	}
	res.Material.Root = root
	for _, k := range p.kinds {
		ca, ch, err := ensureIntermediate(dir, root, k, now)
		if err != nil {
			return nil, err
		}
		res.Intermediates[k], res.Material.Intermediates[k] = ch, ca
	}
	server := res.Material.Intermediates[KindServer]
	if p.ingress != nil {
		res.Material.Ingress, res.Ingress, err = ensureLeaf(dir, IngressCertFile, IngressKeyFile, server, *p.ingress,
			func(n Names) LeafTemplate { return IngressTemplate(n, Names{}) }, now)
		if err != nil {
			return nil, fmt.Errorf("ingress certificate: %w", err)
		}
	}
	if p.registry != nil {
		res.Material.Registry, res.Registry, err = ensureLeaf(dir, RegistryCertFile, RegistryKeyFile, server, *p.registry,
			RegistryTemplate, now)
		if err != nil {
			return nil, fmt.Errorf("registry certificate: %w", err)
		}
	}
	return res, nil
}

// LoadOrCreateRoot 读取 dir 里的根 CA（ca.crt、ca.key），没有就生成；路径长度为 0（v0.3.0-alpha.1）时用同一把
// 私钥重签（决定 K-70）。目录里只有 ca.crt 时返回不带私钥的根（离线保管，pki import）。
func LoadOrCreateRoot(dir string, now time.Time) (*CA, error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, err
	}
	root, _, err := loadOrCreateRoot(dir, now)
	return root, err
}

func loadOrCreateRoot(dir string, now time.Time) (*CA, Change, error) {
	certPath, keyPath := filepath.Join(dir, RootCertFile), filepath.Join(dir, RootKeyFile)
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	switch {
	case certErr != nil && !errors.Is(certErr, fs.ErrNotExist):
		return nil, "", certErr
	case keyErr != nil && !errors.Is(keyErr, fs.ErrNotExist):
		return nil, "", keyErr
	case certErr != nil && keyErr != nil:
		// 有中间 CA 却没有根：多半是根被误删或目录拷漏了。生成新根只会让这些中间 CA 全部对不上，先停下。
		for _, k := range Kinds {
			if _, err := os.Lstat(filepath.Join(dir, IntermediateCertFile(k))); err == nil {
				return nil, "", fmt.Errorf("%s has intermediate CAs but no %s; restore the root CA (or its archive) instead of generating a new one",
					dir, RootCertFile)
			}
		}
		root, err := NewRoot(now)
		if err != nil {
			return nil, "", err
		}
		// 先写私钥、后写证书：ca.crt 在，私钥就一定已经落盘。
		if err := writeKey(keyPath, root.Key); err != nil {
			return nil, "", err
		}
		if err := writeCerts(certPath, root.Cert); err != nil {
			return nil, "", err
		}
		return root, Created, nil
	case certErr != nil:
		return nil, "", fmt.Errorf("%s exists but %s does not; refusing to generate a new root CA next to an existing key", keyPath, certPath)
	}
	cert, err := parseOneCert(certPath, certPEM)
	if err != nil {
		return nil, "", err
	}
	var key crypto.Signer
	if keyErr == nil {
		if key, err = ParseKeyPEM(keyPEM); err != nil {
			return nil, "", fmt.Errorf("%s: %w", keyPath, err)
		}
		if !keyMatches(key, cert) {
			return nil, "", fmt.Errorf("%s does not match %s", keyPath, certPath)
		}
	}
	err = checkRoot(cert)
	if errors.Is(err, errRootPathLenZero) {
		if key == nil {
			return nil, "", fmt.Errorf("%s: %w, and %s is not here to re-sign it", certPath, err, RootKeyFile)
		}
		resigned, err := ResignRoot(cert, key)
		if err != nil {
			return nil, "", err
		}
		if err := writeCerts(certPath, resigned); err != nil {
			return nil, "", err
		}
		return &CA{Cert: resigned, Key: key}, Resigned, nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", certPath, err)
	}
	return &CA{Cert: cert, Key: key}, Unchanged, nil
}

// importRoot 把用户的根证书放进 dir（不放私钥），dir 里已有的根必须是同一把公钥。
func importRoot(dir string, root *CA) (*CA, Change, error) {
	certPath, keyPath := filepath.Join(dir, RootCertFile), filepath.Join(dir, RootKeyFile)
	change := Created
	if data, err := os.ReadFile(certPath); err == nil {
		cur, err := parseOneCert(certPath, data)
		if err != nil {
			return nil, "", err
		}
		if SPKIFingerprint(cur) != SPKIFingerprint(root.Cert) {
			return nil, "", fmt.Errorf("%s holds a different root CA (%s); refusing to replace it", certPath, SPKIFingerprint(cur))
		}
		change = Updated
		if cur.Equal(root.Cert) {
			change = Unchanged
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	if data, err := os.ReadFile(keyPath); err == nil {
		key, err := ParseKeyPEM(data)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", keyPath, err)
		}
		if !keyMatches(key, root.Cert) {
			return nil, "", fmt.Errorf("%s does not belong to the imported root CA", keyPath)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	if change != Unchanged {
		if err := writeCerts(certPath, root.Cert); err != nil {
			return nil, "", err
		}
	}
	return root, change, nil
}

func ensureIntermediate(dir string, root *CA, k Kind, now time.Time) (*CA, Change, error) {
	certPath, keyPath := filepath.Join(dir, IntermediateCertFile(k)), filepath.Join(dir, IntermediateKeyFile(k))
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	switch {
	case certErr != nil && !errors.Is(certErr, fs.ErrNotExist):
		return nil, "", certErr
	case keyErr != nil && !errors.Is(keyErr, fs.ErrNotExist):
		return nil, "", keyErr
	case certErr != nil && keyErr != nil:
		if root.Key == nil {
			return nil, "", fmt.Errorf("the %s intermediate CA is missing and the root CA private key is not in %s "+
				"(the root is kept offline): sign it with matrctl pki import", k, dir)
		}
		ca, err := IssueIntermediate(root, k, now)
		if err != nil {
			return nil, "", err
		}
		if err := writeKey(keyPath, ca.Key); err != nil {
			return nil, "", err
		}
		if err := writeCerts(certPath, ca.Cert); err != nil {
			return nil, "", err
		}
		return ca, Created, nil
	case certErr != nil || keyErr != nil:
		return nil, "", fmt.Errorf("%s and %s must both exist or both be absent", certPath, keyPath)
	}
	ca, err := parseIntermediate(k, certPath, certPEM, keyPEM, root.Cert)
	if err != nil {
		return nil, "", err
	}
	return ca, Unchanged, nil
}

func parseIntermediate(k Kind, certPath string, certPEM, keyPEM []byte, root *x509.Certificate) (*CA, error) {
	cert, err := parseOneCert(certPath, certPEM)
	if err != nil {
		return nil, err
	}
	key, err := ParseKeyPEM(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("%s key: %w", certPath, err)
	}
	ca := &CA{Kind: k, Cert: cert, Key: key, Chain: []*x509.Certificate{root}}
	if err := checkIntermediate(ca, root); err != nil {
		return nil, fmt.Errorf("%s: %w (intermediate CAs are never re-signed automatically)", certPath, err)
	}
	return ca, nil
}

func ensureLeaf(dir, certFile, keyFile string, ca *CA, req leafRequest, mk func(Names) LeafTemplate, now time.Time) (*Leaf, Change, error) {
	certPath, keyPath := filepath.Join(dir, certFile), filepath.Join(dir, keyFile)
	existing, present := loadLeaf(certPath, keyPath)
	names := req.names
	if names.Empty() {
		if existing == nil {
			if req.required {
				return nil, "", fmt.Errorf("no DNS name or IP address given and no usable %s to take them from", certPath)
			}
			return nil, Skipped, nil
		}
		names = NamesOf(existing.Cert)
	}
	if !req.force && existing != nil && leafCurrent(existing, ca, names, now) {
		return existing, Unchanged, nil
	}
	if ca.Key == nil {
		return nil, "", errors.New("server intermediate CA has no private key")
	}
	leaf, err := IssueLeaf(ca, mk(names), now)
	if err != nil {
		return nil, "", err
	}
	if err := writeKey(keyPath, leaf.Key); err != nil {
		return nil, "", err
	}
	if err := writeCerts(certPath, append([]*x509.Certificate{leaf.Cert}, leaf.Chain...)...); err != nil {
		return nil, "", err
	}
	if present {
		return leaf, Reissued, nil
	}
	return leaf, Created, nil
}

// loadLeaf 读一张服务端证书。读不出或不成对时返回 nil：叶子随时可以重签，不必为它报错。present 报告文件在不在。
func loadLeaf(certPath, keyPath string) (*Leaf, bool) {
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	present := certErr == nil || keyErr == nil
	if certErr != nil || keyErr != nil {
		return nil, present
	}
	certs, err := ParseCertsPEM(certPEM)
	if err != nil {
		return nil, present
	}
	key, err := ParseKeyPEM(keyPEM)
	if err != nil || !keyMatches(key, certs[0]) {
		return nil, present
	}
	return &Leaf{Cert: certs[0], Key: key, Chain: certs[1:]}, present
}

// leafCurrent 报告现有的服务端证书还能继续用：由 ca 签发且随附的正是 ca、主体备用名与要求相同、
// 剩余有效期不少于三分之一。
func leafCurrent(l *Leaf, ca *CA, names Names, now time.Time) bool {
	if l.Cert.CheckSignatureFrom(ca.Cert) != nil || len(l.Chain) != 1 || !l.Chain[0].Equal(ca.Cert) {
		return false
	}
	if !NamesOf(l.Cert).Equal(names) {
		return false
	}
	life := l.Cert.NotAfter.Sub(l.Cert.NotBefore)
	return now.Before(l.Cert.NotAfter.Add(-life / 3))
}

// Load 读一个 PKI 目录（pki publish、pki fingerprint 用），并核对各部分互相对得上：中间 CA 由根签发，
// 入口与仓库证书由服务端中间 CA 签发。根私钥可以不在（离线保管）；缺的中间 CA 与服务端证书不报错，
// 由调用方决定是否必需。
func Load(dir string) (*Material, error) {
	certPath, keyPath := filepath.Join(dir, RootCertFile), filepath.Join(dir, RootKeyFile)
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	rootCert, err := parseOneCert(certPath, certPEM)
	if err != nil {
		return nil, err
	}
	if err := checkRoot(rootCert); err != nil {
		if errors.Is(err, errRootPathLenZero) {
			return nil, fmt.Errorf("%s: %w; run matrctl pki init to re-sign it", certPath, err)
		}
		return nil, fmt.Errorf("%s: %w", certPath, err)
	}
	m := &Material{Root: &CA{Cert: rootCert}, Intermediates: map[Kind]*CA{}}
	if keyPEM, err := os.ReadFile(keyPath); err == nil {
		key, err := ParseKeyPEM(keyPEM)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", keyPath, err)
		}
		if !keyMatches(key, rootCert) {
			return nil, fmt.Errorf("%s does not match %s", keyPath, certPath)
		}
		m.Root.Key = key
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, k := range Kinds {
		cp, kp := filepath.Join(dir, IntermediateCertFile(k)), filepath.Join(dir, IntermediateKeyFile(k))
		certPEM, certErr := os.ReadFile(cp)
		keyPEM, keyErr := os.ReadFile(kp)
		if errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist) {
			continue
		}
		if certErr != nil || keyErr != nil {
			return nil, fmt.Errorf("%s and %s must both be readable: %w", cp, kp, errors.Join(certErr, keyErr))
		}
		ca, err := parseIntermediate(k, cp, certPEM, keyPEM, rootCert)
		if err != nil {
			return nil, err
		}
		m.Intermediates[k] = ca
	}
	for _, x := range []struct {
		cert, key string
		dst       **Leaf
	}{{IngressCertFile, IngressKeyFile, &m.Ingress}, {RegistryCertFile, RegistryKeyFile, &m.Registry}} {
		cp, kp := filepath.Join(dir, x.cert), filepath.Join(dir, x.key)
		l, present := loadLeaf(cp, kp)
		if !present {
			continue
		}
		server := m.Intermediates[KindServer]
		if l == nil || server == nil || l.Cert.CheckSignatureFrom(server.Cert) != nil ||
			len(l.Chain) != 1 || !l.Chain[0].Equal(server.Cert) {
			return nil, fmt.Errorf("%s is not a certificate issued by the server intermediate CA in %s (with its key in %s); "+
				"run matrctl pki init or the matching renewal command", cp, dir, kp)
		}
		*x.dst = l
	}
	return m, nil
}

func parseOneCert(path string, data []byte) (*x509.Certificate, error) {
	certs, err := ParseCertsPEM(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(certs) != 1 {
		return nil, fmt.Errorf("%s: want exactly one certificate, has %d", path, len(certs))
	}
	return certs[0], nil
}

func writeKey(path string, key crypto.Signer) error {
	data, err := EncodeKeyPEM(key)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, keyFileMode)
}

func writeCerts(path string, certs ...*x509.Certificate) error {
	return writeFileAtomic(path, EncodeCertsPEM(certs...), certFileMode)
}

// writeFileAtomic 先写同目录的临时文件再改名：中途失败不会留下半个文件。
func writeFileAtomic(path string, data []byte, mode fs.FileMode) error {
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
