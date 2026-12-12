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
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/pki"
)

const registryUID = 990

// fakeSystem 模拟账号、命令与属主：groupadd、useradd 之后账号才查得到；属主按相对 root 的路径记下。
type fakeSystem struct {
	root string

	mu      sync.Mutex
	cmds    []string
	users   map[string]int
	groups  map[string]int
	owners  map[string][2]int
	failCmd string
}

func newFakeSystem(root string) *fakeSystem {
	return &fakeSystem{root: root, users: map[string]int{}, groups: map[string]int{}, owners: map[string][2]int{}}
}

func (f *fakeSystem) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := strings.Join(append([]string{name}, args...), " ")
	f.cmds = append(f.cmds, cmd)
	if f.failCmd != "" && strings.HasPrefix(cmd, f.failCmd) {
		return []byte("boom"), fmt.Errorf("%s: exit status 1: boom", name)
	}
	switch name {
	case "groupadd":
		f.groups[args[len(args)-1]] = registryUID
	case "useradd":
		f.users[args[len(args)-1]] = registryUID
	}
	return nil, nil
}

func (f *fakeSystem) LookupUser(name string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.users[name]; ok {
		return id, nil
	}
	return 0, fmt.Errorf("user %s: %w", name, ErrNoSuchAccount)
}

func (f *fakeSystem) LookupGroup(name string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.groups[name]; ok {
		return id, nil
	}
	return 0, fmt.Errorf("group %s: %w", name, ErrNoSuchAccount)
}

// hostPath 把 root 下的真实路径换回主机路径；临时文件换成它改名就位之后的名字。
func (f *fakeSystem) hostPath(p string) (string, error) {
	rel, err := filepath.Rel(f.root, p)
	if err != nil {
		return "", err
	}
	rel = path.Clean("/" + filepath.ToSlash(rel))
	if i := strings.Index(rel, "/."); i >= 0 && strings.Contains(rel[i:], ".tmp-") {
		base := rel[i+2:]
		rel = rel[:i+1] + base[:strings.Index(base, ".tmp-")]
	}
	return rel, nil
}

func (f *fakeSystem) Chown(p string, uid, gid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	rel, err := f.hostPath(p)
	if err != nil {
		return err
	}
	f.owners[rel] = [2]int{uid, gid}
	return nil
}

// Owner 返回记下的属主；没有记过的（测试预先建的文件）当作 root:root，与真实主机上系统目录的属主一致。
func (f *fakeSystem) Owner(p string) (int, int, error) {
	if _, err := os.Lstat(p); err != nil {
		return 0, 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rel, err := f.hostPath(p)
	if err != nil {
		return 0, 0, err
	}
	o := f.owners[rel]
	return o[0], o[1], nil
}

func (f *fakeSystem) ownerOf(p string) ([2]int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.owners[p]
	return o, ok
}

func (f *fakeSystem) takeCmds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cmds
	f.cmds = nil
	return c
}

// fakeRegistry 是带 TLS 与 basic 认证的 /v2/：不带凭据 401，带凭据时按 root 下的 htpasswd 核对（zot 的行为）。
type fakeRegistry struct {
	srv      *httptest.Server
	port     int
	htpasswd string
	// open 为真时不要求认证（模拟认证没生效的仓库）。
	open atomic.Bool
	// unavailable 是还要回 503 的请求数（模拟仓库还在启动）。
	unavailable atomic.Int64
	requests    atomic.Int64
}

func newFakeRegistry(t *testing.T, leaf *pki.Leaf, htpasswdPath string) *fakeRegistry {
	t.Helper()
	keyPEM, err := leaf.KeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(leaf.CertPEM(), keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeRegistry{htpasswd: htpasswdPath}
	r.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.requests.Add(1)
		if req.URL.Path != "/v2/" {
			http.NotFound(w, req)
			return
		}
		if r.unavailable.Add(-1) >= 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.open.Load() {
			return
		}
		user, pw, ok := req.BasicAuth()
		data, _ := os.ReadFile(r.htpasswd)
		if !ok || !VerifyHtpasswd(data, user, pw) {
			w.Header().Set("WWW-Authenticate", `Basic realm="matrspace"`)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	r.srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	r.srv.StartTLS()
	t.Cleanup(r.srv.Close)
	_, p, _ := net.SplitHostPort(r.srv.Listener.Addr().String())
	r.port, _ = strconv.Atoi(p)
	return r
}

// installFixture 是一套安装输入：临时 root、证书（覆盖 registry.test 与 127.0.0.1）、zot 二进制、假仓库。
type installFixture struct {
	root, src string
	sys       *fakeSystem
	reg       *fakeRegistry
	ca        testCA
	leaf      *pki.Leaf
	opts      InstallOptions
}

func newInstallFixture(t *testing.T) *installFixture {
	t.Helper()
	f := &installFixture{root: t.TempDir(), src: t.TempDir(), ca: newTestCA(t)}
	f.sys = newFakeSystem(f.root)
	names, err := pki.ParseNames("registry.test", "localhost", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if f.leaf, err = pki.IssueLeaf(f.ca.server, pki.RegistryTemplate(names), time.Now()); err != nil {
		t.Fatal(err)
	}
	keyPEM, err := f.leaf.KeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		p := filepath.Join(f.src, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	f.reg = newFakeRegistry(t, f.leaf, filepath.Join(f.root, "etc/matrspace/registry/htpasswd"))
	f.opts = InstallOptions{
		Root:          f.root,
		System:        f.sys,
		ZotBinary:     write("zot", []byte("#!/bin/sh\necho zot\n")),
		TLSCertFile:   write("registry.crt", f.leaf.CertPEM()),
		TLSKeyFile:    write("registry.key", keyPEM),
		CAFile:        write("ca.crt", f.ca.rootPEM()),
		Address:       "registry.test:" + strconv.Itoa(f.reg.port),
		Zot:           ZotConfig{Port: f.reg.port},
		ReadyAttempts: 3,
		ReadyInterval: 10 * time.Millisecond,
	}
	return f
}

func (f *installFixture) read(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, p))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (f *installFixture) mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	st, err := os.Stat(filepath.Join(f.root, p))
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func changeOf(res *InstallResult, p string) Change {
	for _, c := range res.Changes {
		if c.Path == p {
			return c.Change
		}
	}
	return ""
}

// restartCmds 是每次安装都跑的 systemctl 命令。
var restartCmds = []string{
	"systemctl daemon-reload",
	"systemctl enable matr-registry.service",
	"systemctl restart matr-registry.service",
}

// TestInstall：首装建账号、目录与文件（权限与属主按 supplychain §12.1），重启服务并等到就绪；再装一次文件
// 都不变、照样重启；换了口令文件后 htpasswd 重写、重启。
func TestInstall(t *testing.T) {
	f := newInstallFixture(t)
	ctx := context.Background()

	res, err := Install(ctx, f.opts)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	wantCmds := append([]string{
		"groupadd --system matr-registry",
		"useradd --system --gid matr-registry --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin --comment MatrSpace built-in registry matr-registry",
	}, restartCmds...)
	if got := f.sys.takeCmds(); !slices.Equal(got, wantCmds) {
		t.Errorf("commands = %q, want %q", got, wantCmds)
	}
	if res.ImportPasswordFile != "/etc/matrspace/registry/users/matr-import.password" ||
		res.ReaderPasswordFile != "/etc/matrspace/registry/users/matr-reader.password" {
		t.Errorf("result = %+v", res)
	}
	for _, c := range res.Changes {
		if c.Change != Created {
			t.Errorf("first install: %s %s, want created", c.Path, c.Change)
		}
	}

	type expect struct {
		mode  os.FileMode
		owner [2]int
	}
	reg := registryUID
	for p, want := range map[string]expect{
		"/etc/matrspace/registry":                            {0o750, [2]int{0, reg}},
		"/etc/matrspace/registry/users":                      {0o700, [2]int{0, 0}},
		"/etc/matrspace/registry/users/matr-import.password": {0o600, [2]int{0, 0}},
		"/etc/matrspace/registry/users/matr-reader.password": {0o600, [2]int{0, 0}},
		"/etc/matrspace/registry/htpasswd":                   {0o640, [2]int{0, reg}},
		"/etc/matrspace/registry/tls.crt":                    {0o640, [2]int{0, reg}},
		"/etc/matrspace/registry/tls.key":                    {0o640, [2]int{0, reg}},
		"/etc/matrspace/registry/ca.crt":                     {0o640, [2]int{0, reg}},
		"/etc/matrspace/registry/config.json":                {0o640, [2]int{0, reg}},
		"/var/lib/matrspace/registry":                        {0o750, [2]int{reg, reg}},
		"/usr/local/bin/zot":                                 {0o755, [2]int{0, 0}},
		"/etc/systemd/system/matr-registry.service":          {0o644, [2]int{0, 0}},
	} {
		if m := f.mode(t, p); m != want.mode {
			t.Errorf("%s mode = %v, want %v", p, m, want.mode)
		}
		if o, ok := f.sys.ownerOf(p); !ok || o != want.owner {
			t.Errorf("%s owner = %v (set %v), want %v", p, o, ok, want.owner)
		}
	}

	cfg, _ := RenderZotConfig(ZotConfig{Port: f.reg.port})
	unit, _ := RenderUnit(UnitOptions{})
	for p, want := range map[string][]byte{
		"/etc/matrspace/registry/config.json":       cfg,
		"/etc/systemd/system/matr-registry.service": unit,
		"/etc/matrspace/registry/tls.crt":           f.leaf.CertPEM(),
		"/etc/matrspace/registry/ca.crt":            f.ca.rootPEM(),
		"/usr/local/bin/zot":                        []byte("#!/bin/sh\necho zot\n"),
	} {
		if got := f.read(t, p); string(got) != string(want) {
			t.Errorf("%s content differs", p)
		}
	}
	htpasswd := f.read(t, "/etc/matrspace/registry/htpasswd")
	pwImport := strings.TrimSpace(string(f.read(t, res.ImportPasswordFile)))
	pwReader := strings.TrimSpace(string(f.read(t, res.ReaderPasswordFile)))
	if pwImport == pwReader || !VerifyHtpasswd(htpasswd, ImportUser, pwImport) || !VerifyHtpasswd(htpasswd, ReaderUser, pwReader) {
		t.Error("htpasswd does not match the generated password files")
	}

	// 再装一次：内容都不变，口令沿用，照样 daemon-reload 并重启（重新安装“重新渲染配置并重启”）。已有的目录
	// 属主是预期的，沿用。
	res2, err := Install(ctx, f.opts)
	if err != nil {
		t.Fatalf("second Install: %v", err)
	}
	if got := f.sys.takeCmds(); !slices.Equal(got, restartCmds) {
		t.Errorf("second install commands = %q", got)
	}
	for _, c := range res2.Changes {
		if c.Change != Unchanged {
			t.Errorf("second install: %s %s, want unchanged", c.Path, c.Change)
		}
	}
	if string(f.read(t, "/etc/matrspace/registry/htpasswd")) != string(htpasswd) {
		t.Error("second install rewrote htpasswd")
	}

	// 运维换了 matr-reader 的口令：htpasswd 跟着变，重启，就绪检查用新口令通过。
	rotated := "rotated-reader-password-0123456789"
	if err := os.WriteFile(filepath.Join(f.root, res.ReaderPasswordFile), []byte(rotated+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res3, err := Install(ctx, f.opts)
	if err != nil {
		t.Fatalf("third Install: %v", err)
	}
	if changeOf(res3, "/etc/matrspace/registry/htpasswd") != Updated ||
		changeOf(res3, "/etc/matrspace/registry/config.json") != Unchanged {
		t.Errorf("third install = %+v", res3)
	}
	if got := f.sys.takeCmds(); !slices.Equal(got, restartCmds) {
		t.Errorf("third install commands = %q", got)
	}
	if !VerifyHtpasswd(f.read(t, "/etc/matrspace/registry/htpasswd"), ReaderUser, rotated) {
		t.Error("htpasswd does not carry the rotated password")
	}
}

// TestInstallCustomPaths：配置与存储目录可换（matrctl hub registry setup --config-dir/--data-dir），unit 与配置跟着变。
func TestInstallCustomPaths(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.Zot.ConfigDir = "/srv/registry/etc"
	f.opts.Zot.DataDir = "/srv/registry/data"
	sum := sha256.Sum256([]byte("#!/bin/sh\necho zot\n"))
	f.opts.ZotSHA256 = hex.EncodeToString(sum[:])
	f.reg.htpasswd = filepath.Join(f.root, "srv/registry/etc/htpasswd")
	res, err := Install(context.Background(), f.opts)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	unit := string(f.read(t, "/etc/systemd/system/matr-registry.service"))
	if !strings.Contains(unit, "ExecStart=/usr/local/bin/zot serve /srv/registry/etc/config.json\n") ||
		!strings.Contains(unit, "ReadWritePaths=/srv/registry/data\n") {
		t.Errorf("unit = %s", unit)
	}
	if !strings.Contains(string(f.read(t, "/srv/registry/etc/config.json")), `"rootDirectory": "/srv/registry/data"`) {
		t.Error("config does not use the custom data directory")
	}
	if res.ReaderPasswordFile != "/srv/registry/etc/users/matr-reader.password" {
		t.Errorf("reader password file = %s", res.ReaderPasswordFile)
	}
}

// TestInstallRejectsBeforeTouchingTheHost：证书、私钥、摘要不对时，不跑任何命令、不写任何文件。
func TestInstallRejectsBeforeTouchingTheHost(t *testing.T) {
	other := newTestCA(t)
	cases := []struct {
		name   string
		mutate func(t *testing.T, f *installFixture)
		want   string
	}{
		{"host not covered", func(_ *testing.T, f *installFixture) {
			f.opts.Address = "elsewhere.test:" + strconv.Itoa(f.reg.port)
		}, "does not verify for elsewhere.test"},
		{"other root", func(t *testing.T, f *installFixture) {
			writeFile(t, f.opts.CAFile, other.rootPEM())
		}, "does not verify"},
		{"CA file holds a leaf", func(t *testing.T, f *installFixture) {
			writeFile(t, f.opts.CAFile, pki.EncodeCertsPEM(f.leaf.Cert))
		}, "is not a CA"},
		{"key of another certificate", func(t *testing.T, f *installFixture) {
			l, err := pki.IssueLeaf(f.ca.server, pki.RegistryTemplate(pki.Names{DNS: []string{"registry.test"}}), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			k, _ := l.KeyPEM()
			writeFile(t, f.opts.TLSKeyFile, k)
		}, "private key does not match"},
		{"expired", func(_ *testing.T, f *installFixture) {
			f.opts.Now = func() time.Time { return time.Now().Add(2 * 365 * 24 * time.Hour) }
		}, "expired"},
		{"zot digest", func(_ *testing.T, f *installFixture) {
			f.opts.ZotSHA256 = strings.Repeat("0", 64)
		}, "has SHA-256"},
		{"bad digest format", func(_ *testing.T, f *installFixture) {
			f.opts.ZotSHA256 = "ABC"
		}, "64 lowercase hex"},
		{"empty zot", func(t *testing.T, f *installFixture) {
			writeFile(t, f.opts.ZotBinary, nil)
		}, "non-empty regular file"},
		{"bad address", func(_ *testing.T, f *installFixture) {
			f.opts.Address = "https://registry.test"
		}, "registry address"},
		{"bad config", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.Prefix = "Bad"
		}, "prefix"},
		// 存储目录归 zot 的账号所有：配置目录在它之下时，那个账号能把配置目录换成符号链接（复核发现的布局）。
		{"config dir inside the data dir", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.ConfigDir, f.opts.Zot.DataDir = "/srv/reg/etc", "/srv/reg"
		}, "must not be the same or nested"},
		{"data dir inside the config dir", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.ConfigDir, f.opts.Zot.DataDir = "/srv/reg", "/srv/reg/users"
		}, "must not be the same or nested"},
		{"same config and data dir", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.ConfigDir, f.opts.Zot.DataDir = "/srv/reg", "/srv/reg"
		}, "must not be the same or nested"},
		{"config dir is the binary directory", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.ConfigDir = "/usr/local/bin"
		}, "directory of the binary"},
		{"config dir contains the unit directory", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.ConfigDir = "/etc"
		}, "directory of the unit"},
		{"data dir inside the unit directory", func(_ *testing.T, f *installFixture) {
			f.opts.Zot.DataDir = "/etc/systemd/system/matr-registry.d"
		}, "directory of the unit"},
		{"binary inside the data dir", func(_ *testing.T, f *installFixture) {
			f.opts.BinaryPath = "/var/lib/matrspace/registry/zot"
		}, "directory of the binary"},
		{"binary path is the unit path", func(_ *testing.T, f *installFixture) {
			f.opts.BinaryPath, f.opts.UnitPath = "/opt/zot", "/opt/zot"
		}, "both /opt/zot"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallFixture(t)
			tc.mutate(t, f)
			_, err := Install(context.Background(), f.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if cmds := f.sys.takeCmds(); len(cmds) != 0 {
				t.Errorf("commands ran: %q", cmds)
			}
			entries, _ := os.ReadDir(f.root)
			if len(entries) != 0 {
				t.Errorf("files were written under the root: %v", entries)
			}
		})
	}
}

func writeFile(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestInstallRefusesUnsafeDirectories：要接管的目录不安全时，在建账号、动任何文件之前报错，原有的目录与
// 文件不变。
func TestInstallRefusesUnsafeDirectories(t *testing.T) {
	cases := []struct {
		name string
		// setup 在 root 下预先布置，改 f.opts；返回不许被改动的目录（主机路径）。
		setup func(t *testing.T, f *installFixture) string
		want  string
	}{
		{"data dir is /var/lib", func(t *testing.T, f *installFixture) string {
			f.mkfile(t, "/var/lib/dpkg/status", "Package: base-files\n")
			f.opts.Zot.DataDir = "/var/lib"
			return "/var/lib"
		}, "refusing to take over"},
		{"config dir is a system directory", func(t *testing.T, f *installFixture) string {
			f.mkfile(t, "/etc/ssh/ssh_config", "Host *\n")
			f.opts.Zot.ConfigDir = "/etc/ssh"
			return "/etc/ssh"
		}, "refusing to take over"},
		{"data dir of another user", func(t *testing.T, f *installFixture) string {
			f.mkfile(t, "/srv/data/notes.txt", "mine\n")
			f.sys.owners["/srv/data"] = [2]int{1000, 1000}
			f.opts.Zot.DataDir = "/srv/data"
			return "/srv/data"
		}, "owned by 1000:1000"},
		{"config dir is a file", func(t *testing.T, f *installFixture) string {
			f.mkfile(t, "/srv/reg-etc", "x\n")
			f.opts.Zot.ConfigDir = "/srv/reg-etc"
			return "/srv"
		}, "not a directory"},
		// 先前一次安装把 /srv/reg 用作存储目录、归 matr-registry 所有；它不能再当配置目录的上级。
		{"parent owned by the service account", func(t *testing.T, f *installFixture) string {
			f.mkfile(t, "/srv/reg/blobs/x", "blob\n")
			f.sys.owners["/srv/reg"] = [2]int{registryUID, registryUID}
			f.opts.Zot.ConfigDir, f.opts.Zot.DataDir = "/srv/reg/etc", "/srv/data"
			return "/srv/reg"
		}, "every existing parent directory must be owned by root"},
		{"group-writable parent", func(t *testing.T, f *installFixture) string {
			f.mkdir(t, "/srv/shared", 0o775)
			f.opts.Zot.DataDir = "/srv/shared/registry"
			return "/srv/shared"
		}, "not writable by group or others"},
		{"parent linked to a world-writable directory", func(t *testing.T, f *installFixture) string {
			f.mkdir(t, "/tmp", 0o777)
			f.symlink(t, "/srv", "tmp")
			f.opts.Zot.ConfigDir = "/srv/registry/etc"
			return "/tmp"
		}, "/tmp (a parent of /srv/registry/etc)"},
		{"parent is a file", func(t *testing.T, f *installFixture) string {
			f.mkfile(t, "/srv", "x\n")
			f.opts.Zot.DataDir = "/srv/registry/data"
			return "/"
		}, "not a directory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallFixture(t)
			keep := tc.setup(t, f)
			before := f.snapshot(t, keep)
			_, err := Install(context.Background(), f.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if cmds := f.sys.takeCmds(); len(cmds) != 0 {
				t.Errorf("commands ran: %q", cmds)
			}
			if after := f.snapshot(t, keep); after != before {
				t.Errorf("%s changed:\nbefore %s\nafter  %s", keep, before, after)
			}
			if _, err := os.Lstat(filepath.Join(f.root, "usr")); err == nil {
				t.Error("files were installed")
			}
		})
	}
}

// TestInstallAdoptsDirectories：空的已有目录（预先建好的挂载点）可以接管；上级目录经符号链接（/srv 链到数据盘）
// 时按链接指向的目录核对，照常安装。
func TestInstallAdoptsDirectories(t *testing.T) {
	t.Run("empty mount point", func(t *testing.T) {
		f := newInstallFixture(t)
		f.mkdir(t, "/srv/registry-data", 0o755)
		f.opts.Zot.DataDir = "/srv/registry-data"
		if _, err := Install(context.Background(), f.opts); err != nil {
			t.Fatalf("Install: %v", err)
		}
		if o, _ := f.sys.ownerOf("/srv/registry-data"); o != [2]int{registryUID, registryUID} || f.mode(t, "/srv/registry-data") != 0o750 {
			t.Errorf("data dir owner %v mode %v", o, f.mode(t, "/srv/registry-data"))
		}
	})
	t.Run("symlinked parent", func(t *testing.T) {
		f := newInstallFixture(t)
		f.mkdir(t, "/data/srv", 0o755)
		f.symlink(t, "/srv", "data/srv")
		f.opts.Zot.ConfigDir, f.opts.Zot.DataDir = "/srv/registry/etc", "/srv/registry/data"
		f.reg.htpasswd = filepath.Join(f.root, "data/srv/registry/etc/htpasswd")
		if _, err := Install(context.Background(), f.opts); err != nil {
			t.Fatalf("Install: %v", err)
		}
		if _, err := os.Stat(filepath.Join(f.root, "data/srv/registry/etc/config.json")); err != nil {
			t.Error(err)
		}
	})
}

// TestInstallRefusesPlantedSymlinks：上一次安装之后，某个目录或文件被换成了指向别处的符号链接；再装一次时报错，
// 不跟随链接去改链接指向的目录或文件（权限、属主、内容都不变），也不把那里的内容读成口令。
func TestInstallRefusesPlantedSymlinks(t *testing.T) {
	cases := []struct {
		path string
		dir  bool
		want string
	}{
		{"/etc/matrspace/registry", true, "symbolic link"},
		{"/etc/matrspace/registry/users", true, "symbolic link"},
		{"/var/lib/matrspace/registry", true, "symbolic link"},
		{"/etc/matrspace/registry/users/matr-import.password", false, "not a regular file"},
		{"/etc/matrspace/registry/htpasswd", false, "not a regular file"},
		{"/etc/matrspace/registry/tls.key", false, "not a regular file"},
		{"/usr/local/bin/zot", false, "not a regular file"},
		{"/etc/systemd/system/matr-registry.service", false, "not a regular file"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			f := newInstallFixture(t)
			if _, err := Install(context.Background(), f.opts); err != nil {
				t.Fatalf("first Install: %v", err)
			}
			f.sys.takeCmds()
			// 链接指向的“系统”目录或文件：内容足够当口令，属主没有记过（即 root:root）。
			target := "/victim"
			if tc.dir {
				f.mkfile(t, target+"/keep", "victim-content-0123456789abcdef\n")
			} else {
				f.mkfile(t, target, "victim-content-0123456789abcdef\n")
			}
			before := f.snapshot(t, target)
			real := filepath.Join(f.root, tc.path)
			if err := os.Rename(real, real+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.root, target), real); err != nil {
				t.Fatal(err)
			}

			_, err := Install(context.Background(), f.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if cmds := f.sys.takeCmds(); len(cmds) != 0 {
				t.Errorf("commands ran: %q", cmds)
			}
			if after := f.snapshot(t, target); after != before {
				t.Errorf("the link target changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// TestInstallRestartsAfterAnInterruptedRun：上一次写完文件、却在重启之前失败（或被打断），再跑一次时文件全都
// 不变，仍然 daemon-reload 并重启，zot 不会继续用旧的证书与配置。
func TestInstallRestartsAfterAnInterruptedRun(t *testing.T) {
	for _, failing := range restartCmds {
		t.Run(failing, func(t *testing.T) {
			f := newInstallFixture(t)
			f.sys.failCmd = failing
			if _, err := Install(context.Background(), f.opts); err == nil || !strings.Contains(err.Error(), "boom") {
				t.Fatalf("first Install: err = %v", err)
			}
			f.sys.takeCmds()
			f.sys.failCmd = ""
			res, err := Install(context.Background(), f.opts)
			if err != nil {
				t.Fatalf("rerun: %v", err)
			}
			for _, c := range res.Changes {
				if c.Change != Unchanged {
					t.Errorf("rerun: %s %s, want unchanged", c.Path, c.Change)
				}
			}
			if got := f.sys.takeCmds(); !slices.Equal(got, restartCmds) {
				t.Errorf("rerun commands = %q, want %q", got, restartCmds)
			}
		})
	}
}

// mkfile 在 root 下建一个文件（上级目录 0755）。
func (f *installFixture) mkfile(t *testing.T, p, content string) {
	t.Helper()
	full := filepath.Join(f.root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// mkdir 在 root 下建一个目录并设好权限（不受 umask 影响）。
func (f *installFixture) mkdir(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(f.root, p)
	if err := os.MkdirAll(full, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		t.Fatal(err)
	}
}

// symlink 在 root 下建一个符号链接，target 按原样写入（相对路径相对链接所在的目录）。
func (f *installFixture) symlink(t *testing.T, p, target string) {
	t.Helper()
	full := filepath.Join(f.root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

// snapshot 记下 root 下 p 及其下全部条目的类型、权限、记下的属主与文件内容，用来确认它们没被改动。
func (f *installFixture) snapshot(t *testing.T, p string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(filepath.Join(f.root, p), func(full string, st os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		host, err := f.sys.hostPath(full)
		if err != nil {
			return err
		}
		o, ok := f.sys.ownerOf(host)
		fmt.Fprintf(&b, "%s %v owner=%v/%v", host, st.Mode(), o, ok)
		if st.Mode().IsRegular() {
			data, err := os.ReadFile(full)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, " %q", data)
		}
		b.WriteString("; ")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestInstallFailures：账号建不出来、已有口令文件格式不对、仓库不要求认证时都报错。
func TestInstallFailures(t *testing.T) {
	t.Run("useradd fails", func(t *testing.T) {
		f := newInstallFixture(t)
		f.sys.failCmd = "useradd"
		if _, err := Install(context.Background(), f.opts); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("account resolves to root", func(t *testing.T) {
		f := newInstallFixture(t)
		f.sys.groups[SystemGroup] = 0
		f.sys.users[SystemUser] = 0
		if _, err := Install(context.Background(), f.opts); err == nil || !strings.Contains(err.Error(), "refusing to run the registry as root") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("invalid existing password", func(t *testing.T) {
		f := newInstallFixture(t)
		if _, err := Install(context.Background(), f.opts); err != nil {
			t.Fatalf("first Install: %v", err)
		}
		p := filepath.Join(f.root, "etc/matrspace/registry/users/matr-import.password")
		writeFile(t, p, []byte("short\n"))
		if _, err := Install(context.Background(), f.opts); err == nil || !strings.Contains(err.Error(), "existing password file") {
			t.Fatalf("err = %v", err)
		}
		if got, _ := os.ReadFile(p); string(got) != "short\n" {
			t.Error("the existing password file was replaced")
		}
	})
	t.Run("registry without authentication", func(t *testing.T) {
		f := newInstallFixture(t)
		f.reg.open.Store(true)
		f.opts.ReadyAttempts = 5
		_, err := Install(context.Background(), f.opts)
		if err == nil || !strings.Contains(err.Error(), "without credentials") {
			t.Fatalf("err = %v", err)
		}
		if n := f.reg.requests.Load(); n != 1 {
			t.Errorf("readiness kept polling an open registry: %d requests", n)
		}
	})
	t.Run("systemctl fails", func(t *testing.T) {
		f := newInstallFixture(t)
		f.sys.failCmd = "systemctl restart"
		if _, err := Install(context.Background(), f.opts); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("err = %v", err)
		}
	})
}
