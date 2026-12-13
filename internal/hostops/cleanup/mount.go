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
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Mount 是挂载表里的一项。
type Mount struct {
	// Point 是挂载点（主机上的绝对路径，已解析符号链接：内核记录的就是真实路径）。
	Point string
	// FSType 是文件系统类型（cgroup2、bpf、nsfs、ext4 等）。
	FSType string
}

// Mounter 读挂载表、卸载挂载点。路径都是主机上的路径（Env.Root 之下的那一份）。
type Mounter interface {
	// Mounts 返回当前的挂载表。读不出时报错：清理据此判断删一棵目录树会不会进到别的文件系统里，
	// 读不出就不删。
	Mounts() ([]Mount, error)
	// Unmount 卸载 target；detach 为真时做懒卸载（MNT_DETACH）。不跟随 target 最后一段的符号链接。
	Unmount(target string, detach bool) error
}

// OSMounter 读本进程的挂载表（<Root>/proc/self/mountinfo），用 umount2(2) 卸载。Root 不是 / 时只用于
// 测试与主机模拟：那时挂载表文件是事先写好的，里面的挂载点按主机路径理解。
type OSMounter struct {
	Root string
}

var _ Mounter = OSMounter{}

// maxMountInfoBytes 是读挂载表的上限。一台跑着上百个 Pod 的节点的挂载表是几十 KiB 到几 MiB。
const maxMountInfoBytes = 16 << 20

// Mounts 实现 Mounter。
func (m OSMounter) Mounts() ([]Mount, error) {
	f, err := os.Open(filepath.Join(m.Root, "proc", "self", "mountinfo"))
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxMountInfoBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	if len(data) > maxMountInfoBytes {
		return nil, fmt.Errorf("read mount table: larger than %d bytes", maxMountInfoBytes)
	}
	return ParseMountInfo(data)
}

// Unmount 实现 Mounter。
func (m OSMounter) Unmount(target string, detach bool) error {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return fmt.Errorf("unmount %q: not a clean absolute path", target)
	}
	return unmount(filepath.Join(m.Root, target), detach)
}

// errMountInfo 表示挂载表的一行不合格式。
var errMountInfo = errors.New("malformed mountinfo line")

// ParseMountInfo 解析 /proc/<pid>/mountinfo（proc(5)）：
//
//	36 35 98:0 /mnt1 /mnt/parent rw,noatime master:1 - ext3 /dev/root rw,errors=continue
//
// 第 5 列是挂载点（空格、制表符、换行与反斜杠写成 \040 这样的八进制转义），可选字段之后是单独的 “-”，
// 再后面是文件系统类型。任何一行不合格式都报错，不跳过：漏掉一个挂载点，删目录树时就可能进到它里面。
func ParseMountInfo(data []byte) ([]Mount, error) {
	var out []Mount
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, " ")
		sep := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				sep = i
				break
			}
		}
		if len(fields) < 10 || sep < 0 || sep+3 > len(fields) {
			return nil, fmt.Errorf("%w %d: %q", errMountInfo, n, truncate(line, 200))
		}
		if _, err := strconv.ParseUint(fields[0], 10, 64); err != nil {
			return nil, fmt.Errorf("%w %d: mount ID %q", errMountInfo, n, truncate(fields[0], 32))
		}
		point, err := unescapeMountPath(fields[4])
		if err != nil || !filepath.IsAbs(point) {
			return nil, fmt.Errorf("%w %d: mount point %q", errMountInfo, n, truncate(fields[4], 200))
		}
		out = append(out, Mount{Point: filepath.Clean(point), FSType: fields[sep+1]})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	return out, nil
}

// unescapeMountPath 还原挂载表里的八进制转义（\040 等，内核 seq_path 的写法）。
func unescapeMountPath(s string) (string, error) {
	if !strings.Contains(s, `\`) {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i+4 > len(s) {
			return "", fmt.Errorf("truncated escape in %q", s)
		}
		v, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
		if err != nil {
			return "", fmt.Errorf("bad escape in %q", s)
		}
		b.WriteByte(byte(v))
		i += 3
	}
	return b.String(), nil
}

// truncate 截断给人读的片段（按字节；只用于错误消息）。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
