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

func (f *fakeSystem) Chown(p string, uid, gid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	rel, err := filepath.Rel(f.root, p)
	if err != nil {
		return err
	}
	rel = "/" + filepath.ToSlash(rel)
	// 临时文件改名就位之前设属主：记在最终的名字上。
	if i := strings.Index(rel, "/."); i >= 0 && strings.Contains(rel[i:], ".tmp-") {
		base := rel[i+2:]
		rel = rel[:i+1] + base[:strings.Index(base, ".tmp-")]
	}
	f.owners[rel] = [2]int{uid, gid}
	return nil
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

// TestInstall：首装建账号、目录与文件（权限与属主按 supplychain §12.1），重启服务并等到就绪；再装一次什么都
// 不变、只 start；换了口令文件后 htpasswd 重写、重启。
func TestInstall(t *testing.T) {
	f := newInstallFixture(t)
	ctx := context.Background()

	res, err := Install(ctx, f.opts)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	wantCmds := []string{
		"groupadd --system matr-registry",
		"useradd --system --gid matr-registry --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin --comment MatrSpace built-in registry matr-registry",
		"systemctl daemon-reload",
		"systemctl enable matr-registry.service",
		"systemctl restart matr-registry.service",
	}
	if got := f.sys.takeCmds(); !slices.Equal(got, wantCmds) {
		t.Errorf("commands = %q, want %q", got, wantCmds)
	}
	if !res.Restarted || res.ImportPasswordFile != "/etc/matrspace/registry/users/matr-import.password" ||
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
		if o, ok := f.sys.owners[p]; !ok || o != want.owner {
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

	// 再装一次：内容都不变，不 daemon-reload、不重启，口令沿用。
	res2, err := Install(ctx, f.opts)
	if err != nil {
		t.Fatalf("second Install: %v", err)
	}
	if got := f.sys.takeCmds(); !slices.Equal(got, []string{"systemctl enable matr-registry.service", "systemctl start matr-registry.service"}) {
		t.Errorf("second install commands = %q", got)
	}
	for _, c := range res2.Changes {
		if c.Change != Unchanged {
			t.Errorf("second install: %s %s, want unchanged", c.Path, c.Change)
		}
	}
	if res2.Restarted || string(f.read(t, "/etc/matrspace/registry/htpasswd")) != string(htpasswd) {
		t.Error("second install restarted or rewrote htpasswd")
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
	if !res3.Restarted || changeOf(res3, "/etc/matrspace/registry/htpasswd") != Updated ||
		changeOf(res3, "/etc/matrspace/registry/config.json") != Unchanged {
		t.Errorf("third install = %+v", res3)
	}
	if got := f.sys.takeCmds(); !slices.Equal(got, []string{"systemctl enable matr-registry.service", "systemctl restart matr-registry.service"}) {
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
		p := filepath.Join(f.root, "etc/matrspace/registry/users/matr-import.password")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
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
