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
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// selinuxXattr 是存 SELinux 标签的扩展属性。
const selinuxXattr = "security.selinux"

// keepAttrs 让 dst（将要 rename 到 src 上的临时文件）带上 src 的属主、属组与 SELinux 标签。临时文件是 agent
// 新建的：属主是 agent，标签是目录里新文件的默认类型（/etc 下是 etc_t，按文件名的类型转换对不上
// “.hosts.matr-*”）。不这样做，SELinux 强制模式的 EL 主机（C-02、决定 L-17 都接受）上 /etc/hosts 会丢掉
// net_conf_t、/etc/selinux/config 会丢掉 selinux_config_t，读它们的服务随即被策略拒绝。原文件没有标签
// （没启用 SELinux，或文件系统不支持扩展属性）时只保留属主；设不上标签时报错，不留下标签不对的系统文件。
func keepAttrs(src string, st fs.FileInfo, dst *os.File) error {
	if want, ok := st.Sys().(*syscall.Stat_t); ok {
		cur, err := dst.Stat()
		if err != nil {
			return err
		}
		if have, ok := cur.Sys().(*syscall.Stat_t); !ok || have.Uid != want.Uid || have.Gid != want.Gid {
			if err := dst.Chown(int(want.Uid), int(want.Gid)); err != nil {
				return fmt.Errorf("keep the owner of %s: %w", src, err)
			}
		}
	}
	label, err := selinuxLabel(src)
	if err != nil || label == nil {
		return err
	}
	if err := unix.Fsetxattr(int(dst.Fd()), selinuxXattr, label, 0); err != nil {
		return fmt.Errorf("keep the SELinux label of %s: %w", src, err)
	}
	return nil
}

// selinuxLabel 读 p 的 SELinux 标签（扩展属性 security.selinux，不跟随符号链接）；没有这个属性、或文件系统
// 不支持扩展属性时返回 nil。先列出属性名再读：“没有这个属性”的错误码各平台不同（Linux 是 ENODATA，macOS 是
// ENOATTR），列表不必区分。
func selinuxLabel(p string) ([]byte, error) {
	const name = selinuxXattr
	names, err := xattrCall(func(b []byte) (int, error) { return unix.Llistxattr(p, b) })
	switch {
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EOPNOTSUPP):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("list extended attributes of %s: %w", p, err)
	}
	found := false
	for n := range bytes.SplitSeq(names, []byte{0}) {
		found = found || string(n) == name
	}
	if !found {
		return nil, nil
	}
	v, err := xattrCall(func(b []byte) (int, error) { return unix.Lgetxattr(p, name, b) })
	if err != nil {
		return nil, fmt.Errorf("read %s of %s: %w", name, p, err)
	}
	return v, nil
}

// xattrCall 按“先问大小、再读”的约定调用 getxattr/listxattr 一类的函数；两次之间属性变长（ERANGE）时重试。
func xattrCall(call func([]byte) (int, error)) ([]byte, error) {
	for range 3 {
		n, err := call(nil)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return []byte{}, nil
		}
		buf := make([]byte, n)
		n, err = call(buf)
		if errors.Is(err, unix.ERANGE) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	return nil, unix.ERANGE
}
