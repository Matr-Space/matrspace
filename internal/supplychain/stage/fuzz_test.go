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

package stage

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// FuzzUntar 对任意 tar 字节解包：不论成功与否，目标目录里只能有普通文件与目录，记下的文件都在目录之内、
// 路径里没有控制字符，写出的数据合计不超过输入的大小。
func FuzzUntar(f *testing.F) {
	for _, entries := range [][]tar.Header{
		{{Name: "a", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
		{{Name: "./d/", Typeflag: tar.TypeDir, Mode: 0o755}, {Name: "./d/f", Typeflag: tar.TypeReg, Size: 1, Mode: 0o4755}},
		{{Name: "../x", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
		{{Name: "/abs", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
		{{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "../../etc"}},
		{{Name: "h", Typeflag: tar.TypeLink, Linkname: "a"}},
		{{Name: "dists/noble/main\ndeb [trusted=yes] file:x noble main/binary-amd64/Packages", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
	} {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, h := range entries {
			if err := tw.WriteHeader(&h); err != nil {
				f.Fatal(err)
			}
			if h.Size > 0 {
				if _, err := tw.Write(bytes.Repeat([]byte("x"), int(h.Size))); err != nil {
					f.Fatal(err)
				}
			}
		}
		if err := tw.Close(); err != nil {
			f.Fatal(err)
		}
		f.Add(buf.Bytes())
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		root := t.TempDir()
		x := &extractor{root: root, o: Options{MaxTotalBytes: 1 << 20, MaxEntries: 1000}.withDefaults(), noSync: true}
		_ = x.untar(bytes.NewReader(data), "", int64(len(data)), "")
		var total int64
		for _, file := range x.files {
			if !filepath.IsLocal(filepath.FromSlash(file.Path)) {
				t.Fatalf("recorded path %q is not local", file.Path)
			}
			if strings.ContainsFunc(file.Path, unicode.IsControl) {
				t.Fatalf("recorded path %q has a control character", file.Path)
			}
			total += file.Size
		}
		if total > int64(len(data)) {
			t.Fatalf("wrote %d bytes from %d bytes of input", total, len(data))
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				t.Fatalf("%s has type %v", p, d.Type())
			}
			if !d.IsDir() {
				fi, err := d.Info()
				if err != nil {
					return err
				}
				if fi.Mode().Perm()&^0o755 != 0 {
					t.Fatalf("%s has mode %v", p, fi.Mode())
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
