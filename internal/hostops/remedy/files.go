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
	"path/filepath"
	"strings"
)

// writeFile 原子地写文件：同目录的临时文件、fsync、rename、fsync 目录。内容没变时不写（幂等，也不改
// mtime）。文件已存在时沿用它的权限；目标是符号链接时写它指向的文件（/etc/hosts 在有的系统上是链接），
// 但链接目标必须仍在 root 之下。返回是否写了。
func writeFile(root, hostPath string, data []byte, perm fs.FileMode) (bool, error) {
	p := filepath.Join(root, filepath.FromSlash(hostPath))
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		rootResolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return false, err
		}
		if !strings.HasPrefix(resolved, rootResolved+string(filepath.Separator)) {
			return false, fmt.Errorf("%s resolves outside the host root", hostPath)
		}
		p = resolved
	}
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if st, err := os.Stat(p); err == nil {
		perm = st.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(p)+".matr-*")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(name, p); err != nil {
		return false, err
	}
	d, err := os.Open(dir)
	if err != nil {
		return true, err
	}
	defer func() { _ = d.Close() }()
	return true, d.Sync()
}

// 受管段的标记（RFC 0004 §6.4；lifecycle §9.5）。
const (
	blockBegin = "# BEGIN matrspace-managed"
	blockEnd   = "# END matrspace-managed"
)

// replaceBlock 把 content 里的受管段换成 block（block 为空时去掉受管段），别的行原样保留；原来没有受管段时
// 接在末尾。标记不成对（只有开头或只有结尾）时报错：不猜哪些行属于平台。
func replaceBlock(content []byte, block []string) ([]byte, error) {
	lines := strings.Split(string(content), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	begin, end := -1, -1
	for i, l := range lines {
		switch strings.TrimSpace(l) {
		case blockBegin:
			if begin >= 0 {
				return nil, errors.New("more than one managed block")
			}
			begin = i
		case blockEnd:
			if end >= 0 {
				return nil, errors.New("more than one managed block end")
			}
			end = i
		}
	}
	switch {
	case (begin < 0) != (end < 0), begin > end:
		return nil, errors.New("unbalanced managed block markers")
	}
	var out []string
	if begin >= 0 {
		out = append(out, lines[:begin]...)
		out = append(out, lines[end+1:]...)
	} else {
		out = lines
	}
	if len(block) > 0 {
		out = append(out, blockBegin)
		out = append(out, block...)
		out = append(out, blockEnd)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return []byte(strings.Join(out, "\n") + "\n"), nil
}

// managedBlock 返回 content 里受管段的行（不含标记）；没有时返回 nil。
func managedBlock(content []byte) []string {
	var out []string
	in := false
	for l := range strings.SplitSeq(string(content), "\n") {
		switch strings.TrimSpace(l) {
		case blockBegin:
			in = true
			continue
		case blockEnd:
			return out
		}
		if in {
			out = append(out, l)
		}
	}
	return nil
}
