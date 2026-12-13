//go:build linux || darwin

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
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// 替换已有的系统文件之后，SELinux 标签与原文件相同。security.selinux 只有在能设上的地方才测得了：macOS
// 允许任意属性名；Linux 上要 SELinux 启用或 CAP_SYS_ADMIN，否则跳过。
func TestWriteFileKeepsSELinuxLabel(t *testing.T) {
	root := t.TempDir()
	p := writeAt(t, root, "etc/hosts", "127.0.0.1 localhost\n")
	label := []byte("system_u:object_r:net_conf_t:s0\x00")
	if err := unix.Lsetxattr(p, selinuxXattr, label, 0); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
			t.Skipf("这里设不了 %s：%v", selinuxXattr, err)
		}
		t.Fatal(err)
	}
	if _, err := writeFile(root, "/etc/hosts", []byte("127.0.0.1 localhost\n192.0.2.1 hub.example.test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := lgetxattr(p, selinuxXattr)
	if err != nil || !bytes.Equal(got, label) {
		t.Fatalf("标签 %q（%v），要 %q", got, err, label)
	}
}

func TestLgetxattrWithoutAttribute(t *testing.T) {
	p := writeAt(t, t.TempDir(), "plain", "x")
	if v, err := lgetxattr(p, selinuxXattr); err != nil || v != nil {
		t.Fatalf("没有标签时应返回 nil：%q %v", v, err)
	}
	if _, err := lgetxattr(filepath.Join(t.TempDir(), "missing"), selinuxXattr); err == nil {
		t.Fatal("文件不存在应当报错")
	}
}

// 属主只有 root 才能改成别人：以 root 运行测试时核对替换后的文件沿用原属主。
func TestWriteFileKeepsOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("改属主要 root")
	}
	root := t.TempDir()
	p := writeAt(t, root, "etc/chrony.conf", "pool x\n")
	if err := os.Chown(p, 1234, 5678); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFile(root, "/etc/chrony.conf", []byte("server y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if s := st.Sys().(*syscall.Stat_t); s.Uid != 1234 || s.Gid != 5678 {
		t.Fatalf("属主 %d:%d", s.Uid, s.Gid)
	}
}
