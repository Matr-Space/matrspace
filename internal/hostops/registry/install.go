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
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Change 是一次安装对一个文件做了什么。
type Change string

const (
	Created   Change = "created"
	Updated   Change = "updated"
	Unchanged Change = "unchanged"
)

// FileChange 是一个文件的变化。
type FileChange struct {
	Path   string
	Change Change
}

// ErrNoSuchAccount 是 System.LookupUser、LookupGroup 在账号不存在时返回的错误（可用 errors.Is 判断）。
var ErrNoSuchAccount = errors.New("no such user or group")

// System 是 Install 对主机的依赖：运行命令（groupadd、useradd、systemctl）、查账号、读与改属主。生产用
// OSSystem，测试换成假的。
type System interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	LookupUser(name string) (uid int, err error)
	LookupGroup(name string) (gid int, err error)
	Chown(path string, uid, gid int) error
	// Owner 返回 path 本身（不跟随符号链接）的属主与组。
	Owner(path string) (uid, gid int, err error)
}

// OSSystem 在本机上执行。
type OSSystem struct{}

var _ System = OSSystem{}

// systemPath 是运行 groupadd、useradd、systemctl 时的 PATH：systemd 服务或精简环境里的 PATH 可能不含 sbin。
const systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// Run 实现 System：合并标准输出与标准错误，失败时放进错误里。
func (OSSystem) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	env := []string{"PATH=" + systemPath}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "PATH=") {
			env = append(env, e)
		}
	}
	cmd.Env = env
	cmd.WaitDelay = 10 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// LookupUser 实现 System。
func (OSSystem) LookupUser(name string) (int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		var unknown user.UnknownUserError
		if errors.As(err, &unknown) {
			return 0, fmt.Errorf("user %s: %w", name, ErrNoSuchAccount)
		}
		return 0, err
	}
	return strconv.Atoi(u.Uid)
}

// LookupGroup 实现 System。
func (OSSystem) LookupGroup(name string) (int, error) {
	g, err := user.LookupGroup(name)
	if err != nil {
		var unknown user.UnknownGroupError
		if errors.As(err, &unknown) {
			return 0, fmt.Errorf("group %s: %w", name, ErrNoSuchAccount)
		}
		return 0, err
	}
	return strconv.Atoi(g.Gid)
}

// Chown 实现 System。
func (OSSystem) Chown(path string, uid, gid int) error { return os.Chown(path, uid, gid) }

// InstallOptions 是 Install 的输入。
type InstallOptions struct {
	// Root 是目标文件系统的根，为空即本机的 /；测试用临时目录。
	Root string
	// System 为空时用 OSSystem。
	System System

	// ZotBinary 是 zot 可执行文件的来源（matrctl hub package extract 从离线包取出、已按版本清单核对过）。
	ZotBinary string
	// ZotSHA256 非空时（小写十六进制）核对复制过去的 zot 与它一致。
	ZotSHA256 string
	// TLSCertFile、TLSKeyFile 是仓库的服务端证书（叶子加服务端中间 CA）与私钥，CAFile 是平台根证书
	// （matrctl pki registry-cert 的输出）。
	TLSCertFile, TLSKeyFile, CAFile string
	// Address 是客户端访问仓库用的 <主机>:<端口>（install.sh 的 --registry-address）。证书必须覆盖这个主机。
	Address string

	// Zot 是仓库配置；ConfigDir、DataDir 也决定文件放在哪里。这两个目录由 Install 设定权限与属主，所以：
	// 互不包含、也不与 BinaryPath、UnitPath 所在的目录互相包含；已有的上级目录都只有 root 能改；目录本身不能
	// 是符号链接；已经存在且不空的目录，只在属主已经是预期的（配置目录 root:matr-registry，存储目录
	// matr-registry:matr-registry）时沿用，否则拒绝接管。
	Zot ZotConfig
	// BinaryPath 是 zot 的安装位置，默认 /usr/local/bin/zot。
	BinaryPath string
	// UnitPath 是 unit 文件的位置，默认 /etc/systemd/system/matr-registry.service。
	UnitPath string

	// ReadyAttempts、ReadyInterval 是就绪检查的次数与间隔，默认 60 次、每秒一次。
	ReadyAttempts int
	ReadyInterval time.Duration
	// Now 用于核对证书的有效期，默认 time.Now。
	Now func() time.Time
}

// InstallResult 是 Install 做了什么。
type InstallResult struct {
	// Changes 是每个写过的文件的变化。服务每次都重启，与这里有没有变化无关。
	Changes []FileChange
	// ImportPasswordFile、ReaderPasswordFile 是两个用户的口令文件（主机上的绝对路径）。
	ImportPasswordFile, ReaderPasswordFile string
}

// Install 在 hub 主机上装好内置仓库（实现规格 supplychain §12.1–§12.3；install.sh 的“内置仓库”一步与
// matrctl hub registry setup）：
//  1. 先核对输入（证书链对得上根证书、覆盖 Address 的主机、私钥配对、在有效期内；zot 的摘要；各路径互不
//     包含）与要接管的目录（见 InstallOptions.Zot），不对就什么都不改；
//  2. 建系统组与用户 matr-registry；
//  3. 建目录：配置目录 root:matr-registry 0750，口令目录 root 0700，存储目录 matr-registry 0750；
//  4. 写 zot、两个用户的口令（已有的沿用，没有的随机生成）、htpasswd（bcrypt）、TLS 文件、config.json、unit，
//     全部原子写入、内容不变的不动；要写的位置上已有符号链接或别的非普通文件时报错，不跟随也不替换；
//  5. systemctl daemon-reload、enable、restart：每次都重启（实现规格 supplychain §13 的重新安装“重新渲染
//     配置并重启”，§20 风险 4）。不按这一次写了哪些文件决定要不要重启：上一次写完文件却没能重启（中途失败
//     或被打断）时，再跑一次文件全都不变，按变化决定就会让 zot 继续用旧的证书、htpasswd 与配置；
//  6. 等到仓库就绪：不带凭据 401、带 matr-reader 的凭据 200。
//
// 重复运行是幂等的（重新安装时 install.sh 再跑一遍）。口令文件里的口令换了时 htpasswd 随之重写。
func Install(ctx context.Context, o InstallOptions) (*InstallResult, error) {
	in, err := newInstaller(o)
	if err != nil {
		return nil, err
	}
	return in.run(ctx)
}

type installer struct {
	o      InstallOptions
	sys    System
	fs     hostFS
	cfg    ZotConfig
	listen netip.Addr

	certPEM, keyPEM, caPEM []byte
	// zotSum 是来源 zot 的 SHA-256（十六进制），在动主机之前算好、核对过。
	zotSum string
	res    InstallResult
}

// sha256HexRE 是小写十六进制的 SHA-256。
var sha256HexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func newInstaller(o InstallOptions) (*installer, error) {
	if o.System == nil {
		o.System = OSSystem{}
	}
	if o.BinaryPath == "" {
		o.BinaryPath = DefaultBinaryPath
	}
	if o.UnitPath == "" {
		o.UnitPath = DefaultUnitPath
	}
	if o.ReadyAttempts <= 0 {
		o.ReadyAttempts = 60
	}
	if o.ReadyInterval <= 0 {
		o.ReadyInterval = time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	cfg := o.Zot.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("registry config: %w", err)
	}
	for name, p := range map[string]string{"binary path": o.BinaryPath, "unit path": o.UnitPath} {
		if err := checkAbsDir(p); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	if err := checkLayout(o.BinaryPath, o.UnitPath, cfg); err != nil {
		return nil, err
	}
	if o.ZotSHA256 != "" && !sha256HexRE.MatchString(o.ZotSHA256) {
		return nil, fmt.Errorf("zot SHA-256 %q is not 64 lowercase hex digits", o.ZotSHA256)
	}
	host, _, err := ParseAddress(o.Address)
	if err != nil {
		return nil, err
	}

	in := &installer{o: o, sys: o.System, cfg: cfg, listen: netip.MustParseAddr(cfg.ListenAddress)}
	in.fs = hostFS{root: o.Root, chown: o.System.Chown}
	if in.certPEM, err = os.ReadFile(o.TLSCertFile); err != nil {
		return nil, fmt.Errorf("read TLS certificate: %w", err)
	}
	if in.keyPEM, err = os.ReadFile(o.TLSKeyFile); err != nil {
		return nil, fmt.Errorf("read TLS key: %w", err)
	}
	if in.caPEM, err = os.ReadFile(o.CAFile); err != nil {
		return nil, fmt.Errorf("read CA certificate: %w", err)
	}
	if err := checkServingCert(in.certPEM, in.keyPEM, in.caPEM, host, o.Now()); err != nil {
		return nil, err
	}
	st, err := os.Stat(o.ZotBinary)
	if err != nil {
		return nil, fmt.Errorf("zot binary: %w", err)
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return nil, fmt.Errorf("zot binary %s is not a non-empty regular file", o.ZotBinary)
	}
	if in.zotSum, err = fileSHA256(o.ZotBinary); err != nil {
		return nil, fmt.Errorf("zot binary: %w", err)
	}
	if o.ZotSHA256 != "" && in.zotSum != o.ZotSHA256 {
		return nil, fmt.Errorf("zot binary %s has SHA-256 %s, want %s", o.ZotBinary, in.zotSum, o.ZotSHA256)
	}
	return in, nil
}

// checkLayout 核对各路径的相互关系（配置目录与存储目录互不包含已由 ZotConfig.validate 核对）：zot 与 unit
// 所在的是系统目录，Install 只在缺的时候建、从不改它们的权限；配置目录与存储目录却要被设定权限与属主。两类
// 目录若互相包含，设定配置或存储目录的权限就会改到系统目录（如配置目录给成 /usr/local），或者 zot 的账号
// 能改写 root 执行的程序与 unit（如 zot 装进存储目录）。
func checkLayout(binaryPath, unitPath string, cfg ZotConfig) error {
	if binaryPath == unitPath {
		return fmt.Errorf("binary path and unit path are both %s", binaryPath)
	}
	for _, sys := range []struct{ name, dir string }{
		{"directory of the binary", path.Dir(binaryPath)},
		{"directory of the unit", path.Dir(unitPath)},
	} {
		for _, own := range []struct{ name, dir string }{
			{"config directory", cfg.ConfigDir},
			{"data directory", cfg.DataDir},
		} {
			if pathsOverlap(sys.dir, own.dir) {
				return fmt.Errorf("%s %s and the %s %s must not be the same or nested in each other", own.name, own.dir, sys.name, sys.dir)
			}
		}
	}
	return nil
}

// checkServingCert 核对仓库的服务端证书：私钥与叶子配对；叶子加随附的中间 CA 能验到 CA 文件里的根；可用于
// 服务端认证；覆盖客户端用的主机名或 IP；此刻在有效期内。装上一张客户端验不过的证书，错误要到 mirror push 或
// 主机 agent 拉取时才暴露，所以在动主机之前就挡住。
func checkServingCert(certPEM, keyPEM, caPEM []byte, host string, now time.Time) error {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return fmt.Errorf("TLS certificate and key: %w", err)
	}
	chain, err := parseCertsPEM(certPEM)
	if err != nil {
		return fmt.Errorf("TLS certificate: %w", err)
	}
	if err := checkCAPEM(caPEM); err != nil {
		return err
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caPEM)
	inter := x509.NewCertPool()
	for _, c := range chain[1:] {
		inter.AddCert(c)
	}
	leaf := pair.Leaf
	if leaf == nil {
		leaf = chain[0]
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: inter,
		DNSName:       host,
		CurrentTime:   now,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		return fmt.Errorf("TLS certificate does not verify for %s against the CA certificate: %w", host, err)
	}
	return nil
}

func (in *installer) run(ctx context.Context) (*InstallResult, error) {
	// 先只读地核对要接管的目录，不对就在建账号、动任何文件之前停下。账号还不存在时它的 ID 记为 -1，已有的
	// 非空目录不可能属于它。
	uid, gid, err := in.lookupAccount()
	if err != nil {
		return nil, err
	}
	for _, d := range in.managedDirs(uid, gid) {
		if _, err := in.inspectDir(d); err != nil {
			return nil, err
		}
	}
	if uid, gid, err = in.ensureAccount(ctx); err != nil {
		return nil, err
	}
	for _, d := range in.managedDirs(uid, gid) {
		if err := in.ensureDir(d); err != nil {
			return nil, err
		}
	}
	rootOwned := &owner{0, 0}
	groupReadable := &owner{0, gid}
	cfgDir := in.cfg.ConfigDir
	// /usr/local/bin 与 /etc/systemd/system 是系统目录：没有才建，已有的不改权限。
	for _, d := range []string{path.Dir(in.o.BinaryPath), path.Dir(in.o.UnitPath)} {
		if err := in.fs.mkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}

	if err := in.installBinary(); err != nil {
		return nil, err
	}

	var creds []Credential
	for _, u := range []string{ImportUser, ReaderUser} {
		pw, err := in.password(u)
		if err != nil {
			return nil, err
		}
		creds = append(creds, Credential{Username: u, Password: pw})
	}
	in.res.ImportPasswordFile = PasswordFile(cfgDir, ImportUser)
	in.res.ReaderPasswordFile = PasswordFile(cfgDir, ReaderUser)

	htpasswdPath := path.Join(cfgDir, HtpasswdFile)
	existing, err := in.fs.readFile(htpasswdPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	htpasswd, err := renderHtpasswd(creds, existing)
	if err != nil {
		return nil, err
	}
	config, err := RenderZotConfig(in.cfg)
	if err != nil {
		return nil, err
	}
	unit, err := RenderUnit(UnitOptions{BinaryPath: in.o.BinaryPath, ConfigDir: cfgDir, DataDir: in.cfg.DataDir})
	if err != nil {
		return nil, err
	}
	files := []struct {
		path string
		data []byte
		mode os.FileMode
		own  *owner
	}{
		{htpasswdPath, htpasswd, 0o640, groupReadable},
		{path.Join(cfgDir, TLSCertFile), in.certPEM, 0o640, groupReadable},
		{path.Join(cfgDir, TLSKeyFile), in.keyPEM, 0o640, groupReadable},
		{path.Join(cfgDir, CAFile), in.caPEM, 0o640, groupReadable},
		{path.Join(cfgDir, ConfigFile), config, 0o640, groupReadable},
		{in.o.UnitPath, unit, 0o644, rootOwned},
	}
	for _, f := range files {
		if err := in.write(f.path, f.data, f.mode, f.own); err != nil {
			return nil, err
		}
	}

	if err := in.service(ctx); err != nil {
		return nil, err
	}
	if err := WaitReady(ctx, ReadyOptions{
		Address:      in.o.Address,
		DialAddress:  in.localAddress(),
		CAFile:       in.fs.real(path.Join(cfgDir, CAFile)),
		Username:     ReaderUser,
		PasswordFile: in.fs.real(in.res.ReaderPasswordFile),
		Attempts:     in.o.ReadyAttempts,
		Interval:     in.o.ReadyInterval,
	}); err != nil {
		return &in.res, err
	}
	return &in.res, nil
}

// lookupAccount 只读地查系统账号 matr-registry 的用户与组 ID，不存在的记为 -1。
func (in *installer) lookupAccount() (uid, gid int, err error) {
	gid, err = in.sys.LookupGroup(SystemGroup)
	switch {
	case errors.Is(err, ErrNoSuchAccount):
		gid = -1
	case err != nil:
		return 0, 0, fmt.Errorf("look up group %s: %w", SystemGroup, err)
	}
	uid, err = in.sys.LookupUser(SystemUser)
	switch {
	case errors.Is(err, ErrNoSuchAccount):
		uid = -1
	case err != nil:
		return 0, 0, fmt.Errorf("look up user %s: %w", SystemUser, err)
	}
	if uid == 0 || gid == 0 {
		return 0, 0, fmt.Errorf("account %s resolves to uid %d gid %d; refusing to run the registry as root", SystemUser, uid, gid)
	}
	return uid, gid, nil
}

// ensureAccount 确保系统组与用户 matr-registry 存在，返回它们的 ID。
func (in *installer) ensureAccount(ctx context.Context) (uid, gid int, err error) {
	if uid, gid, err = in.lookupAccount(); err != nil {
		return 0, 0, err
	}
	if uid >= 0 && gid >= 0 {
		return uid, gid, nil
	}
	if gid < 0 {
		if _, err := in.sys.Run(ctx, "groupadd", "--system", SystemGroup); err != nil {
			return 0, 0, err
		}
	}
	if uid < 0 {
		if _, err := in.sys.Run(ctx, "useradd", "--system", "--gid", SystemGroup, "--no-create-home",
			"--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", "--comment", "MatrSpace built-in registry", SystemUser); err != nil {
			return 0, 0, err
		}
	}
	if uid, gid, err = in.lookupAccount(); err != nil {
		return 0, 0, err
	}
	if uid < 0 || gid < 0 {
		return 0, 0, fmt.Errorf("account %s still does not resolve after creating it (uid %d gid %d)", SystemUser, uid, gid)
	}
	return uid, gid, nil
}

// managedDir 是 Install 设定权限与属主的目录。
type managedDir struct {
	path string
	mode os.FileMode
	own  owner
	// ownName 是 own 的写法（root:matr-registry 等），用在错误信息里：账号还没建时 own 里是 -1。
	ownName string
	// inConfigDir 为真表示它就在配置目录之下：上级目录由配置目录的核对覆盖（配置目录接管后只有 root 能改），
	// 不再单独核对。
	inConfigDir bool
}

func (in *installer) managedDirs(uid, gid int) []managedDir {
	return []managedDir{
		{path: in.cfg.ConfigDir, mode: 0o750, own: owner{0, gid}, ownName: "root:" + SystemGroup},
		{path: path.Join(in.cfg.ConfigDir, UsersDir), mode: 0o700, own: owner{0, 0}, ownName: "root:root", inConfigDir: true},
		{path: in.cfg.DataDir, mode: 0o750, own: owner{uid, gid}, ownName: SystemUser + ":" + SystemGroup},
	}
}

// inspectDir 只读地核对一个要接管的目录，返回它是否已经存在：上级目录只有 root 能改；目录本身不是符号链接，
// 也不是别的文件；已经存在、不空、属主又不是预期的，就拒绝接管。
//
// 最后一条挡住的是把系统目录或别人的目录当成配置、存储目录（比如存储目录写成 /var/lib）：接管它要改它的
// 权限与属主，还会往里写文件。空目录可以接管，运维常预先建好挂载点；属主已是预期的，是上一次安装留下的。
func (in *installer) inspectDir(d managedDir) (exists bool, err error) {
	if !d.inConfigDir {
		if err := in.checkAncestors(d.path); err != nil {
			return false, err
		}
	}
	full := in.fs.real(d.path)
	st, err := os.Lstat(full)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("inspect %s: %w", d.path, err)
	case st.Mode()&os.ModeSymlink != 0:
		return false, fmt.Errorf("%s is a symbolic link; refusing to follow it (give the real directory)", d.path)
	case !st.IsDir():
		return false, fmt.Errorf("%s exists and is not a directory", d.path)
	}
	uid, gid, err := in.sys.Owner(full)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", d.path, err)
	}
	if uid == d.own.uid && gid == d.own.gid {
		return true, nil
	}
	empty, err := dirEmpty(full)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", d.path, err)
	}
	if !empty {
		return false, fmt.Errorf("%s already exists, is not empty and is owned by %d:%d instead of %s; refusing to take over an existing directory (give a new or empty directory)",
			d.path, uid, gid, d.ownName)
	}
	return true, nil
}

// ensureDir 核对后建立或接管目录，设好属主与权限。新建的目录先只给属主权限，设好属主后再放宽到 d.mode。
func (in *installer) ensureDir(d managedDir) error {
	exists, err := in.inspectDir(d)
	if err != nil {
		return err
	}
	full := in.fs.real(d.path)
	if !exists {
		if err := in.fs.mkdirAll(path.Dir(d.path), 0o755); err != nil {
			return err
		}
		if err := os.Mkdir(full, 0o700); err != nil {
			return fmt.Errorf("create directory %s: %w", d.path, err)
		}
	}
	if err := in.fs.setOwner(full, d.path, &d.own); err != nil {
		return err
	}
	if err := os.Chmod(full, d.mode); err != nil {
		return fmt.Errorf("chmod %s: %w", d.path, err)
	}
	return nil
}

// dirEmpty 判断目录是否为空。
func dirEmpty(p string) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Readdirnames(1); err != nil {
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// maxSymlinkHops 是核对上级目录时最多跟随的符号链接数（与 Linux 解析路径的上限相同）。
const maxSymlinkHops = 40

// checkAncestors 核对 p 的每一级已有的上级目录都只有 root 能改：属主是 root，组与其他人都不可写。
//
// Install 以 root 往配置目录写私钥与口令，改配置与存储目录的属主与权限。若某一级上级目录归别的账号（运行 zot
// 的 matr-registry，或某个普通用户）所有或可写，那个账号就能把下面的目录换成指向别处的符号链接，让下一次
// 安装替它改写任意目录的属主与内容。
//
// 路径上的符号链接跟随下去，指向的路径从根开始同样核对：链接所在的目录已经核对过，只有 root 能放这个链接
// （/srv 链到数据盘这类布局照常可用）。第一个不存在的路径段及其之后的部分由 Install 以 root 新建，不再核对。
func (in *installer) checkAncestors(p string) error {
	return in.checkTrustedPath(path.Dir(p), p, 0)
}

func (in *installer) checkTrustedPath(dir, target string, hops int) error {
	parts := strings.Split(dir, "/")
	cur := "/"
	for i, name := range parts {
		if i > 0 && name == "" {
			continue
		}
		next := path.Join(cur, name)
		full := in.fs.real(next)
		st, err := os.Lstat(full)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect %s (a parent of %s): %w", next, target, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if hops >= maxSymlinkHops {
				return fmt.Errorf("too many symbolic links in the parents of %s", target)
			}
			link, err := os.Readlink(full)
			if err != nil {
				return fmt.Errorf("inspect %s (a parent of %s): %w", next, target, err)
			}
			link = filepath.ToSlash(link)
			if !path.IsAbs(link) {
				link = path.Join(cur, link)
			}
			return in.checkTrustedPath(path.Join(append([]string{link}, parts[i+1:]...)...), target, hops+1)
		}
		if !st.IsDir() {
			return fmt.Errorf("%s (a parent of %s) is not a directory", next, target)
		}
		uid, _, err := in.sys.Owner(full)
		if err != nil {
			return fmt.Errorf("inspect %s (a parent of %s): %w", next, target, err)
		}
		if uid != 0 || st.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s (a parent of %s) is owned by uid %d with mode %v; every existing parent directory must be owned by root and not writable by group or others",
				next, target, uid, st.Mode().Perm())
		}
		cur = next
	}
	return nil
}

func (in *installer) write(p string, data []byte, mode os.FileMode, own *owner) error {
	c, err := in.fs.writeFile(p, data, mode, own)
	if err != nil {
		return err
	}
	in.res.Changes = append(in.res.Changes, FileChange{Path: p, Change: c})
	return nil
}

// password 读出用户已有的口令，没有时生成一个并写入（root 0600）。已有的口令格式不对时报错而不是换掉它：
// 别处（install.env、拉取凭据 Secret）可能已经在用它。
func (in *installer) password(u string) (string, error) {
	p := PasswordFile(in.cfg.ConfigDir, u)
	data, err := in.fs.readFile(p)
	var pw string
	switch {
	case err == nil:
		pw = strings.TrimRight(string(data), "\r\n")
		if err := CheckPassword(pw); err != nil {
			return "", fmt.Errorf("existing password file %s: %w", p, err)
		}
	case errors.Is(err, os.ErrNotExist):
		if pw, err = GeneratePassword(); err != nil {
			return "", fmt.Errorf("generate password for %s: %w", u, err)
		}
	default:
		return "", err
	}
	if err := in.write(p, []byte(pw+"\n"), 0o600, &owner{0, 0}); err != nil {
		return "", err
	}
	return pw, nil
}

// installBinary 流式复制 zot（完整版的二进制上百 MB，不整个读进内存），内容与已装的相同就不动。安装位置上
// 已有符号链接或别的非普通文件时报错，免得改到链接指向的文件的权限与属主。
func (in *installer) installBinary() error {
	p := in.o.BinaryPath
	full := in.fs.real(p)
	srcSum := in.zotSum
	rootOwned := &owner{0, 0}
	change := Created
	switch st, err := os.Lstat(full); {
	case err == nil && !st.Mode().IsRegular():
		return notRegularError(p, st)
	case err == nil:
		change = Updated
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("inspect %s: %w", p, err)
	}
	if change == Updated {
		if cur, err := fileSHA256(full); err == nil && cur == srcSum {
			if err := os.Chmod(full, 0o755); err != nil {
				return fmt.Errorf("chmod %s: %w", p, err)
			}
			if err := in.fs.setOwner(full, p, rootOwned); err != nil {
				return err
			}
			in.res.Changes = append(in.res.Changes, FileChange{Path: p, Change: Unchanged})
			return nil
		}
	}

	src, err := os.Open(in.o.ZotBinary)
	if err != nil {
		return fmt.Errorf("zot binary: %w", err)
	}
	defer func() { _ = src.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(full), "."+filepath.Base(full)+".tmp-*")
	if err != nil {
		return fmt.Errorf("install %s: %w", p, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), src); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("install %s: %w", p, err)
	}
	// 复制途中来源被换掉也能发现：落盘的内容必须正是核对过的那份。
	if got := hex.EncodeToString(h.Sum(nil)); got != srcSum {
		_ = tmp.Close()
		return fmt.Errorf("install %s: source changed while copying (SHA-256 %s, checked %s)", p, got, srcSum)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("install %s: %w", p, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("install %s: %w", p, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("install %s: %w", p, err)
	}
	if err := in.fs.setOwner(tmpName, p, rootOwned); err != nil {
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return fmt.Errorf("install %s: %w", p, err)
	}
	in.res.Changes = append(in.res.Changes, FileChange{Path: p, Change: change})
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// service 让 systemd 读到 unit、开机启动，并重启服务：每次都 daemon-reload 与 restart，不看这一次有没有写
// 文件（理由见 Install 的第 5 步）。restart 对停着的服务就是启动。
func (in *installer) service(ctx context.Context) error {
	for _, args := range [][]string{{"daemon-reload"}, {"enable", UnitName}, {"restart", UnitName}} {
		if _, err := in.sys.Run(ctx, "systemctl", args...); err != nil {
			return err
		}
	}
	return nil
}

// localAddress 是就绪检查实际连接的地址：监听所有地址时连本机回环（证书仍按 Address 的主机核对），免得 hub 的
// 对外地址经 NAT 映射、从主机自己访问不通。
func (in *installer) localAddress() string {
	addr := in.listen
	switch {
	case addr == netip.IPv4Unspecified():
		addr = netip.MustParseAddr("127.0.0.1")
	case addr == netip.IPv6Unspecified():
		addr = netip.IPv6Loopback()
	}
	return net.JoinHostPort(addr.String(), strconv.Itoa(in.cfg.Port))
}
