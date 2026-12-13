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
//   - 下面没有 skip 的子树：keepRoot 为假时连同目录一起删（os.RemoveAll 用 openat/unlinkat，不跟随
//     符号链接）；为真时只删里面的东西，目录本身留下（挂载点、本地卷）。
//   - 下面有 skip 的子树：逐项往下删，经过的目录都留下。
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
		if err := os.Remove(r.fs.os(rp)); err != nil && !missing(err) {
			return err
		}
		r.removed = append(r.removed, rp)
		return nil
	}
	if !keepRoot && !r.hasSkipBelow(rp) {
		if err := os.RemoveAll(r.fs.os(rp)); err != nil {
			return err
		}
		r.removed = append(r.removed, rp)
		return nil
	}
	names, err := r.fs.entries(rp)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range names {
		if err := r.removeAll(filepath.Join(rp, n), false); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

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
