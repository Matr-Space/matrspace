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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/pki"
)

// TestRenderContainerdHostsTOMLGolden：hosts.toml 与金样逐字节相同（supplychain §12.3、§17.1）。
func TestRenderContainerdHostsTOMLGolden(t *testing.T) {
	got, err := RenderContainerdHostsTOML("hub.example.test:5000", "/etc/containerd/certs.d/hub.example.test:5000/ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "hosts.toml", got)
}

// TestRenderContainerdHostsTOMLShape：顶层 server 与 [host] 表指向同一地址、能力与 CA 一致，只拉取不推送。
func TestRenderContainerdHostsTOMLShape(t *testing.T) {
	got, err := RenderContainerdHostsTOML("[fd00::10]:5000", "/etc/containerd/certs.d/[fd00::10]:5000/ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	for _, want := range []string{
		`server = "https://[fd00::10]:5000"`,
		`[host."https://[fd00::10]:5000"]`,
	} {
		if !strings.Contains(s, want+"\n") {
			t.Errorf("hosts.toml lacks %s:\n%s", want, s)
		}
	}
	if n := strings.Count(s, `capabilities = ["pull", "resolve"]`); n != 2 {
		t.Errorf("capabilities appear %d times, want 2 (server and host):\n%s", n, s)
	}
	if n := strings.Count(s, `ca = "/etc/containerd/certs.d/[fd00::10]:5000/ca.crt"`); n != 2 {
		t.Errorf("ca appears %d times, want 2:\n%s", n, s)
	}
	if strings.Contains(s, "push") || strings.Contains(s, "skip_verify") {
		t.Errorf("hosts.toml grants push or skips verification:\n%s", s)
	}
}

func TestParseAddress(t *testing.T) {
	ok := map[string]struct {
		host string
		port int
	}{
		"10.0.0.10:5000":         {"10.0.0.10", 5000},
		"hub.example.test:5000":  {"hub.example.test", 5000},
		"localhost:1":            {"localhost", 1},
		"[fd00::10]:5000":        {"fd00::10", 5000},
		"Hub-1.Example.test:443": {"Hub-1.Example.test", 443},
	}
	for in, want := range ok {
		h, p, err := ParseAddress(in)
		if err != nil || h != want.host || p != want.port {
			t.Errorf("ParseAddress(%q) = %q, %d, %v", in, h, p, err)
		}
	}
	for _, in := range []string{
		"", "10.0.0.10", "hub:0", "hub:65536", "hub:http", "https://hub:5000", "hub:5000/x", "[fe80::1%eth0]:5000",
		"-hub:5000", "hub_x:5000", "hub..x:5000", "a\"b:5000", "[10.0.0.1]:5000x", "[10.0.0.1]:5000",
	} {
		if h, p, err := ParseAddress(in); err == nil {
			t.Errorf("ParseAddress(%q) = %q, %d, want an error", in, h, p)
		}
	}
}

func TestRenderContainerdHostsTOMLRejects(t *testing.T) {
	if _, err := RenderContainerdHostsTOML("hub:5000", "relative/ca.crt"); err == nil {
		t.Error("relative CA path accepted")
	}
	if _, err := RenderContainerdHostsTOML("hub:5000", `/etc/x"y/ca.crt`); err == nil {
		t.Error("CA path with a quote accepted")
	}
	if _, err := RenderContainerdHostsTOML("https://hub:5000", "/etc/ca.crt"); err == nil {
		t.Error("URL accepted as an address")
	}
}

// testCA 是平台根证书与服务端中间 CA，按 P0.7 的 PKI 签出，与 matrctl pki init 的产物同形。
type testCA struct {
	root, server *pki.CA
}

func newTestCA(t *testing.T) testCA {
	t.Helper()
	now := time.Now()
	root, err := pki.NewRoot(now)
	if err != nil {
		t.Fatal(err)
	}
	server, err := pki.IssueIntermediate(root, pki.KindServer, now)
	if err != nil {
		t.Fatal(err)
	}
	return testCA{root: root, server: server}
}

func (c testCA) rootPEM() []byte { return pki.EncodeCertsPEM(c.root.Cert) }

// TestWriteContainerdHost：写出 certs.d/<地址>/{hosts.toml,ca.crt}，再写一次全不变；CA 不是证书时拒绝。
func TestWriteContainerdHost(t *testing.T) {
	ca := newTestCA(t)
	root := t.TempDir()
	changes, err := WriteContainerdHost(root, "", "10.0.0.10:5000", ca.rootPEM())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "etc", "containerd", "certs.d", "10.0.0.10:5000")
	if len(changes) != 2 || changes[0].Change != Created || changes[1].Change != Created {
		t.Errorf("changes = %+v", changes)
	}
	toml, err := os.ReadFile(filepath.Join(dir, "hosts.toml"))
	if err != nil || !strings.Contains(string(toml), `ca = "/etc/containerd/certs.d/10.0.0.10:5000/ca.crt"`) {
		t.Errorf("hosts.toml = %q, %v", toml, err)
	}
	for _, f := range []string{"hosts.toml", "ca.crt"} {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v %v", f, st.Mode(), err)
		}
	}
	again, err := WriteContainerdHost(root, "", "10.0.0.10:5000", ca.rootPEM())
	if err != nil || again[0].Change != Unchanged || again[1].Change != Unchanged {
		t.Errorf("second write = %+v, %v", again, err)
	}

	leaf, err := pki.IssueLeaf(ca.server, pki.RegistryTemplate(pki.Names{DNS: []string{"hub"}}), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string][]byte{
		"not PEM":     []byte("not a certificate"),
		"leaf, no CA": pki.EncodeCertsPEM(leaf.Cert),
	} {
		if _, err := WriteContainerdHost(t.TempDir(), "", "10.0.0.10:5000", bad); err == nil {
			t.Errorf("%s accepted as the CA", name)
		}
	}
	if _, err := WriteContainerdHost(root, "relative/certs.d", "10.0.0.10:5000", ca.rootPEM()); err == nil {
		t.Error("relative certs directory accepted")
	}

	// ca.crt 被换成指向别处的符号链接：报错，链接指向的文件不变（不跟随它去改权限或内容）。
	victim := filepath.Join(root, "victim")
	if err := os.WriteFile(victim, []byte("victim\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(dir, "ca.crt")
	if err := os.Remove(caFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, caFile); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteContainerdHost(root, "", "10.0.0.10:5000", ca.rootPEM()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("planted symlink: err = %v", err)
	}
	if st, err := os.Stat(victim); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("victim: %v %v", st.Mode(), err)
	}
	if data, _ := os.ReadFile(victim); string(data) != "victim\n" {
		t.Errorf("victim content = %q", data)
	}
}
