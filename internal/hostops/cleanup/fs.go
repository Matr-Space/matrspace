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

package cleanup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"matrspace.com/matrspace/internal/hostagent/inventory"
)

// hostFS 是 Root 之下的主机文件系统。所有路径都写成主机路径（/etc/kubernetes），访问时才接到 Root
// 之下；生产里 Root 是 /。
type hostFS struct {
	root    string
	resolve inventory.Resolver
}

func newHostFS(root string) hostFS {
	return hostFS{root: root, resolve: inventory.RootResolver(root)}
}

// os 返回主机路径在本进程里的路径。
func (h hostFS) os(p string) string { return filepath.Join(h.root, filepath.FromSlash(p)) }

// missing 表示路径不存在（某一段不是目录也算：那里不可能有这个路径）。
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// real 返回 p 的父目录解析掉符号链接之后再接上最后一段的主机路径（/var/run/cilium → /run/cilium）。
// 父目录不存在时解析最长的存在的祖先，其余各段原样接上。最后一段不解析：要删的可能就是一个符号
// 链接本身。挂载表里记的是真实路径，所以比对挂载点、保留的子树之前都先换成真实路径。
func (h hostFS) real(p string) (string, error) {
	if p == "/" {
		return p, nil
	}
	dir, rest := filepath.Dir(p), filepath.Base(p)
	for {
		r, err := h.resolve(dir)
		if err == nil {
			return filepath.Join(r, rest), nil
		}
		if !missing(err) || dir == "/" {
			return "", fmt.Errorf("resolve %s: %w", dir, err)
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = filepath.Dir(dir)
	}
}

// expand 返回模式 p（最后一段一个 *）在主机上匹配的路径（真实路径，按名字排序）；p 不是模式时返回
// 它的真实路径（不管存不存在）。
func (h hostFS) expand(p string) ([]string, error) {
	rp, err := h.real(p)
	if err != nil {
		return nil, err
	}
	base := filepath.Base(rp)
	if !strings.Contains(base, "*") {
		return []string{rp}, nil
	}
	dir := filepath.Dir(rp)
	entries, err := os.ReadDir(h.os(dir))
	if missing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if ok, _ := path.Match(base, e.Name()); ok {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

// lstat 返回主机路径的信息；不存在时返回 nil, nil。
func (h hostFS) lstat(p string) (fs.FileInfo, error) {
	fi, err := os.Lstat(h.os(p))
	if missing(err) {
		return nil, nil
	}
	return fi, err
}

// entries 返回目录里的名字；目录不存在时返回 nil。
func (h hostFS) entries(p string) ([]string, error) {
	des, err := os.ReadDir(h.os(p))
	if missing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(des))
	for _, d := range des {
		names = append(names, d.Name())
	}
	return names, nil
}

// remover 删目录树，不进到 skip 里的子树（保留的位置与没有卸载的挂载点）。skip 是真实的主机路径。
type remover struct {
	fs   hostFS
	skip []string
	// removed 收集删掉的路径（树根，或树里被删掉的最上层的项），给 Change 事件用。
	removed []string
}

func (r *remover) skipped(p string) bool {
	return slices.ContainsFunc(r.skip, func(s string) bool { return under(p, s) })
}

func (r *remover) hasSkipBelow(p string) bool {
	return slices.ContainsFunc(r.skip, func(s string) bool { return strictlyUnder(s, p) })
}

// removeAll 删真实路径 rp：
//
//   - rp 在 skip 的子树里：不动。
//   - rp 不是目录（文件、符号链接、设备）：删它本身；符号链接不跟随。
//   - 下面没有 skip 的子树：keepRoot 为假时连同目录一起删（removeAllSameFS：openat/unlinkat，不跟随
//     符号链接，不进到别的挂载里）；为真时只删里面的东西，目录本身留下（挂载点、本地卷）。
//   - 下面有 skip 的子树：逐项往下删，经过的目录都留下。
//
// 进入的每一个目录都要与 rp 在同一个挂载里（rp 本身是挂载点时就是那个挂载）：调用方已经按挂载表把
// 树里已知的挂载点卸载或放进 skip，再遇到别的挂载只能是读挂载表之后才出现的，不进去。
func (r *remover) removeAll(rp string, keepRoot bool) error {
	if r.skipped(rp) {
		return nil
	}
	fi, err := r.fs.lstat(rp)
	if err != nil {
		return err
	}
	if fi == nil {
		return nil
	}
	if !fi.IsDir() {
		if keepRoot {
			return fmt.Errorf("%s is not a directory", rp)
		}
		return r.removeFile(rp)
	}
	root, err := dirMount(r.fs.os(rp))
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return &fs.PathError{Op: "open", Path: rp, Err: err}
	}
	return r.removeDir(rp, keepRoot, root)
}

func (r *remover) removeFile(rp string) error {
	if err := os.Remove(r.fs.os(rp)); err != nil && !missing(err) {
		return err
	}
	r.removed = append(r.removed, rp)
	return nil
}

// removeDir 删目录 rp（keepRoot 为真或下面有 skip 的子树时只删里面的东西），它与它下面的目录都要在
// 挂载 root 里。
func (r *remover) removeDir(rp string, keepRoot bool, root mountID) error {
	if !keepRoot && !r.hasSkipBelow(rp) {
		if err := removeAllSameFS(r.fs.os(rp), rp, root); err != nil {
			return err
		}
		r.removed = append(r.removed, rp)
		return nil
	}
	id, err := dirMount(r.fs.os(rp))
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil
	case err != nil:
		return &fs.PathError{Op: "open", Path: rp, Err: err}
	case !id.same(root):
		return errOtherMount(rp)
	}
	names, err := r.fs.entries(rp)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range names {
		p := filepath.Join(rp, n)
		if r.skipped(p) {
			continue
		}
		fi, err := r.fs.lstat(p)
		switch {
		case err != nil:
			errs = append(errs, err)
		case fi == nil:
		case !fi.IsDir():
			if err := r.removeFile(p); err != nil {
				errs = append(errs, err)
			}
		default:
			if err := r.removeDir(p, false, root); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func errOtherMount(p string) error {
	return fmt.Errorf("%s is on another mount (it was not in the mount table when removal started); not removed", p)
}

// dirMount 返回目录 dir（本进程里的路径，最后一段不跟随符号链接）所在的挂载。
func dirMount(dir string) (mountID, error) {
	fd, err := openDirNoFollow(unix.AT_FDCWD, dir)
	if err != nil {
		return mountID{}, err
	}
	defer func() { _ = unix.Close(fd) }()
	return mountIdentityOf(fd)
}

// removeAllSameFS 删目录 dir（本进程里的路径；name 是给错误消息用的主机路径）连同里面的东西，不跨出
// 挂载 root。删目录树之前读的挂载表只是那一刻的快照：之后才出现的挂载点（例如没有停下的 kubelet 在
// /var/lib/kubelet/pods 下新挂上的 CSI、NFS 卷或本地卷的绑定挂载）os.RemoveAll 会删进去。这里每一层
// 目录都经 openat（O_NOFOLLOW|O_DIRECTORY）打开，按 mountIdentityOf 核对在 root 里（Linux 上比挂载 ID，
// 同一文件系统的绑定挂载也认得出；别处比设备号）；不在的不进去、不删，报错。打开之后才叠到这个目录上
// 的挂载也删不进去：描述符指向底下的那个目录，删的是它里面的东西，最后删挂载点时内核报 EBUSY。
// 符号链接只删链接本身。
func removeAllSameFS(dir, name string, root mountID) error {
	fd, err := openDirNoFollow(unix.AT_FDCWD, dir)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return &fs.PathError{Op: "open", Path: name, Err: err}
	}
	id, err := mountIdentityOf(fd)
	if err != nil {
		_ = unix.Close(fd)
		return &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	if !id.same(root) {
		_ = unix.Close(fd)
		return errOtherMount(name)
	}
	if err := removeContents(fd, name, root); err != nil {
		return err
	}
	if err := unix.Rmdir(dir); err != nil && !errors.Is(err, unix.ENOENT) {
		return &fs.PathError{Op: "rmdir", Path: name, Err: err}
	}
	return nil
}

// removeContents 删目录描述符 fd 里的全部东西（不跨出挂载 root），并关闭 fd。
func removeContents(fd int, name string, root mountID) error {
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	entries, err := f.Readdirnames(-1)
	if err != nil {
		return &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	var errs []error
	for _, e := range entries {
		p := path.Join(name, e)
		var st unix.Stat_t
		if err := unix.Fstatat(fd, e, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if !errors.Is(err, unix.ENOENT) {
				errs = append(errs, &fs.PathError{Op: "lstat", Path: p, Err: err})
			}
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			if err := unix.Unlinkat(fd, e, 0); err != nil && !errors.Is(err, unix.ENOENT) {
				errs = append(errs, &fs.PathError{Op: "unlink", Path: p, Err: err})
			}
			continue
		}
		if err := removeSubdir(fd, e, p, root); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// removeSubdir 删目录 parent 里名为 e 的子目录（p 是它的主机路径），它不在挂载 root 里时不进去。
func removeSubdir(parent int, e, p string, root mountID) error {
	fd, err := openDirNoFollow(parent, e)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return &fs.PathError{Op: "open", Path: p, Err: err}
	}
	id, err := mountIdentityOf(fd)
	if err != nil {
		_ = unix.Close(fd)
		return &fs.PathError{Op: "stat", Path: p, Err: err}
	}
	if !id.same(root) {
		_ = unix.Close(fd)
		return errOtherMount(p)
	}
	if err := removeContents(fd, p, root); err != nil {
		return err
	}
	if err := unix.Unlinkat(parent, e, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
		return &fs.PathError{Op: "rmdir", Path: p, Err: err}
	}
	return nil
}

// openDirNoFollow 打开目录（相对于 dirfd），最后一段是符号链接或不是目录时失败。
func openDirNoFollow(dirfd int, name string) (int, error) {
	for {
		fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if !errors.Is(err, unix.EINTR) {
			return fd, err
		}
	}
}

// mountID 标识一个目录所在的挂载：设备号，以及（Linux 5.8 起 statx 给出时）挂载 ID。
type mountID struct {
	dev uint64
	// mnt 是挂载 ID；hasMnt 为假时读不到。
	mnt    uint64
	hasMnt bool
}

// same 表示两个目录在同一个挂载里：两边都有挂载 ID 时只比它（btrfs 的子卷设备号不同，挂载相同；同一
// 文件系统的绑定挂载设备号相同，挂载不同），否则比设备号。
func (a mountID) same(b mountID) bool {
	if a.hasMnt && b.hasMnt {
		return a.mnt == b.mnt
	}
	return a.dev == b.dev
}

// mountIdentityOf 返回目录描述符所在的挂载（mountIdentity；测试替换它来模拟中途出现的挂载点）。
var mountIdentityOf = mountIdentity

// mountsUnder 返回在 rp 之下（不含 rp 本身）的挂载点，最深的在前；rootIsMount 表示 rp 本身是挂载点。
func mountsUnder(mounts []Mount, rp string) (below []string, rootIsMount bool) {
	for _, m := range mounts {
		switch {
		case m.Point == rp:
			rootIsMount = true
		case strictlyUnder(m.Point, rp):
			below = append(below, m.Point)
		}
	}
	slices.SortFunc(below, func(a, b string) int {
		if d := strings.Count(b, "/") - strings.Count(a, "/"); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return slices.Compact(below), rootIsMount
}

// stripManagedBlock 去掉 /etc/hosts 里平台管理的那一段（“# BEGIN matrspace-managed”到
// “# END matrspace-managed”，与预检修复 N-04 写的格式相同），别的行原样保留。只有开头没有结尾时
// 报错，不猜那一段到哪里为止。
func stripManagedBlock(data string) (string, bool, error) {
	const begin, end = "# BEGIN matrspace-managed", "# END matrspace-managed"
	lines := strings.SplitAfter(data, "\n")
	var out strings.Builder
	in, changed := false, false
	for _, l := range lines {
		t := strings.TrimRight(l, "\r\n")
		switch {
		case !in && t == begin:
			in, changed = true, true
		case in && t == end:
			in = false
		case in:
		default:
			out.WriteString(l)
		}
	}
	if in {
		return "", false, errors.New("managed hosts block has no end marker")
	}
	return out.String(), changed, nil
}
