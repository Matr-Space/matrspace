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

package journal

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

// segment 是一个日志文件：000001.log、000002.log……按编号递增，编号不复用。
type segment struct {
	index int64
	name  string
	path  string
	size  int64
}

var segmentRE = regexp.MustCompile(`^([0-9]{6,18})\.log$`)

func segmentName(index int64) string { return fmt.Sprintf("%06d.log", index) }

// listSegments 按编号列出目录里的日志文件；别的文件（锁文件等）不看。
func listSegments(dir string) ([]segment, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []segment
	for _, e := range ents {
		m := segmentRE.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		idx, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || idx < 1 {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, segment{index: idx, name: e.Name(), path: filepath.Join(dir, e.Name()), size: info.Size()})
	}
	slices.SortFunc(out, func(a, b segment) int { return cmp.Compare(a.index, b.index) })
	return out, nil
}

// tailWindow 是读文件尾部时读的字节数：至少容得下两条最大的记录。
const tailWindow = 2 * MaxRecordBytes

// tornTail 返回 path 末尾没有换行的那部分的长度（写到一半崩溃留下的半行）。
func tornTail(path string, size int64) (int64, error) {
	if size == 0 {
		return 0, nil
	}
	buf, base, err := readTail(path, size)
	if err != nil {
		return 0, err
	}
	if buf[len(buf)-1] == '\n' {
		return 0, nil
	}
	i := bytes.LastIndexByte(buf, '\n')
	if i < 0 {
		if base > 0 {
			// 半行比窗口还长：不是一次追加留下的，按整个窗口截掉会伤及更早的记录，交给“读不出”的处理。
			return 0, errLongLine
		}
		return size, nil
	}
	return size - (base + int64(i) + 1), nil
}

var errLongLine = errors.New("line longer than the record limit")

// readTail 读 path 最后至多 tailWindow 个字节，返回内容与它在文件里的起点。
func readTail(path string, size int64) ([]byte, int64, error) {
	f, err := atomicfile.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	base := max(size-tailWindow, 0)
	buf := make([]byte, size-base)
	if _, err := f.ReadAt(buf, base); err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	return buf, base, nil
}

// lastLine 返回 path（以换行结尾或为空）的最后一行，不含换行；文件为空时 ok 为 false。
func lastLine(path string, size int64) (line []byte, ok bool, err error) {
	if size == 0 {
		return nil, false, nil
	}
	buf, base, err := readTail(path, size)
	if err != nil {
		return nil, false, err
	}
	buf = bytes.TrimSuffix(buf, []byte{'\n'})
	i := bytes.LastIndexByte(buf, '\n')
	if i < 0 && base > 0 {
		return nil, true, errLongLine
	}
	return buf[i+1:], true, nil
}

// firstLine 返回 path 的第一行，不含换行；文件为空时 ok 为 false。
func firstLine(path string) (line []byte, ok bool, err error) {
	f, err := atomicfile.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(f, MaxRecordBytes+1)
	b, err := r.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return nil, true, errLongLine
	case errors.Is(err, io.EOF) && len(b) == 0:
		return nil, false, nil
	case err != nil && !errors.Is(err, io.EOF):
		return nil, false, err
	}
	return bytes.TrimSuffix(b, []byte{'\n'}), true, nil
}

// line 是 eachLine 交出的一行。
type line struct {
	no       int    // 从 1 起
	data     []byte // 不含换行；tooLong 时为空
	tooLong  bool   // 超过 MaxRecordBytes
	complete bool   // 以换行结束
	size     int64  // 这一行在文件里占的字节数（含换行）
}

// eachLine 逐行读 path，行长有界：超长的行只报告、不读进内存。fn 拿到的 data 在下一次调用前有效。
func eachLine(path string, fn func(line) error) error {
	f, err := atomicfile.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(f, MaxRecordBytes+1)
	no := 0
	for {
		b, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			no++
			// 丢掉这一行余下的部分，只记长度。
			size := int64(len(b))
			for errors.Is(err, bufio.ErrBufferFull) {
				b, err = r.ReadSlice('\n')
				size += int64(len(b))
			}
			complete := err == nil
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if ferr := fn(line{no: no, tooLong: true, complete: complete, size: size}); ferr != nil {
				return ferr
			}
			if !complete {
				return nil
			}
			continue
		}
		if len(b) > 0 {
			no++
			complete := b[len(b)-1] == '\n'
			if ferr := fn(line{no: no, data: bytes.TrimSuffix(b, []byte{'\n'}), complete: complete, size: int64(len(b))}); ferr != nil {
				return ferr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
