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

package remedy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnder(t *testing.T) {
	for _, tc := range []struct {
		root, p string
		want    bool
	}{
		{"/", "/etc/hosts", true},
		{"/", "/", false},
		{"/r", "/r/a", true},
		{"/r", "/r/a/b", true},
		{"/r", "/r", false},
		{"/r", "/rx/a", false},
		{"/r", "/a", false},
		{"/r", "/r/..a", true},
		{"/r/s", "/r", false},
	} {
		if got := under(tc.root, tc.p); got != tc.want {
			t.Errorf("under(%q, %q) = %v", tc.root, tc.p, got)
		}
	}
}

// writeAt 在 dir 下写一个文件并返回它的路径。
func writeAt(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWriteFileContainment(t *testing.T) {
	outsideDir := t.TempDir()
	victim := writeAt(t, outsideDir, "victim", "v")
	for _, tc := range []struct {
		name string
		// setup 返回 root 与要写的主机路径。
		setup func(t *testing.T) (root, hostPath string)
		ok    bool
	}{
		// 生产的 root 是 "/"：已存在的文件（/etc/hosts 总在）必须能写。
		{"根是 / 且文件已存在", func(t *testing.T) (string, string) {
			return "/", writeAt(t, t.TempDir(), "hosts", "old")
		}, true},
		{"根是 / 且文件不存在", func(t *testing.T) (string, string) {
			return "/", filepath.Join(t.TempDir(), "etc", "new.conf")
		}, true},
		{"临时根且文件已存在", func(t *testing.T) (string, string) {
			root := t.TempDir()
			writeAt(t, root, "etc/a.conf", "old")
			return root, "/etc/a.conf"
		}, true},
		{"临时根且文件不存在", func(t *testing.T) (string, string) { return t.TempDir(), "/etc/b.conf" }, true},
		{"链接到根之内", func(t *testing.T) (string, string) {
			root := t.TempDir()
			writeAt(t, root, "etc/hosts.real", "a")
			if err := os.Symlink("hosts.real", filepath.Join(root, "etc/hosts")); err != nil {
				t.Fatal(err)
			}
			return root, "/etc/hosts"
		}, true},
		{"链接到根之外", func(t *testing.T) (string, string) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victim, filepath.Join(root, "etc/hosts")); err != nil {
				t.Fatal(err)
			}
			return root, "/etc/hosts"
		}, false},
		{"所在目录链接到根之外", func(t *testing.T) (string, string) {
			root := t.TempDir()
			if err := os.Symlink(outsideDir, filepath.Join(root, "etc")); err != nil {
				t.Fatal(err)
			}
			return root, "/etc/created-outside"
		}, false},
		{"路径用 .. 走出根", func(t *testing.T) (string, string) { return t.TempDir(), "/../escaped" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, hostPath := tc.setup(t)
			wrote, err := writeFile(root, hostPath, []byte("new"), 0o644)
			if tc.ok {
				if err != nil || !wrote {
					t.Fatalf("应当写入：wrote=%v err=%v", wrote, err)
				}
				resolved, err := filepath.EvalSymlinks(filepath.Join(root, hostPath))
				if err != nil {
					t.Fatal(err)
				}
				if b, _ := os.ReadFile(resolved); string(b) != "new" {
					t.Fatalf("内容 %q", b)
				}
				return
			}
			if err == nil {
				t.Fatal("应当报错")
			}
		})
	}
	if b, _ := os.ReadFile(victim); string(b) != "v" {
		t.Fatal("根之外的文件被改了")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "created-outside")); err == nil {
		t.Fatal("在根之外建了文件")
	}
}

func TestWriteFileIdempotentAndKeepsMode(t *testing.T) {
	root := t.TempDir()
	if wrote, err := writeFile(root, "/etc/a.conf", []byte("x"), 0o640); err != nil || !wrote {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(root, "etc/a.conf"))
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("权限 %v", st.Mode())
	}
	if wrote, err := writeFile(root, "/etc/a.conf", []byte("x"), 0o600); err != nil || wrote {
		t.Fatal("内容不变不写")
	}
	if wrote, _ := writeFile(root, "/etc/a.conf", []byte("y"), 0o600); !wrote {
		t.Fatal("内容变了要写")
	}
	if st, _ := os.Stat(filepath.Join(root, "etc/a.conf")); st.Mode().Perm() != 0o640 {
		t.Fatal("沿用已有文件的权限")
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "etc")); len(entries) != 1 {
		t.Fatalf("临时文件没删：%v", entries)
	}
}
