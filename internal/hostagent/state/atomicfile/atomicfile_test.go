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

package atomicfile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

var errBoom = errors.New("injected crash")

// crashAt 在 path 的写入走到 step 时模拟进程死掉。
func crashAt(t *testing.T, path string, step atomicfile.Step) {
	t.Helper()
	restore := atomicfile.SetHookForTesting(func(p string, s atomicfile.Step) error {
		if p == path && s == step {
			return errBoom
		}
		return nil
	})
	t.Cleanup(restore)
}

func TestWriteRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.json")
	if err := atomicfile.Write(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := atomicfile.Read(path, 1024)
	if err != nil || string(got) != "hello" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("权限 %v，应为 0600", st.Mode().Perm())
	}
	if _, err := os.Stat(path + atomicfile.TempSuffix); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("写完之后不应留下临时文件：%v", err)
	}
}

func TestReadRejects(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, mode fs.FileMode, data string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good", 0o600, "x")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
		max  int64
		want error
	}{
		{"缺失", filepath.Join(dir, "missing"), 10, fs.ErrNotExist},
		{"组可写", write("gw", 0o620, "x"), 10, atomicfile.ErrUnsafeFile},
		{"其他用户可写", write("ow", 0o602, "x"), 10, atomicfile.ErrUnsafeFile},
		{"符号链接", link, 10, atomicfile.ErrUnsafeFile},
		{"目录", dir, 10, atomicfile.ErrUnsafeFile},
		{"超过上限", write("big", 0o600, "0123456789a"), 10, atomicfile.ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := atomicfile.Read(tc.path, tc.max); !errors.Is(err, tc.want) {
				t.Fatalf("Read 的错误 %v，应为 %v", err, tc.want)
			}
		})
	}
	// 只读给组与其他用户不算不安全：核对的是谁能改，不是谁能读。
	if _, err := atomicfile.Read(write("gr", 0o644, "x"), 10); err != nil {
		t.Fatalf("0644 的文件应当可读：%v", err)
	}
}

// TestCrashPoints 在原子写入的每一步模拟进程死掉：之后读到的必须是旧内容或新内容，
// 改名之前死掉是旧内容，改名之后是新内容；下一次写入照常成功、不留临时文件。
func TestCrashPoints(t *testing.T) {
	for _, withOld := range []bool{true, false} {
		for _, step := range atomicfile.Steps {
			t.Run(string(step)+map[bool]string{true: "/有旧文件", false: "/无旧文件"}[withOld], func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "state.json")
				if withOld {
					if err := atomicfile.Write(path, []byte(`{"v":"old"}`), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				crashAt(t, path, step)
				if err := atomicfile.Write(path, []byte(`{"v":"new-and-longer"}`), 0o600); !errors.Is(err, errBoom) {
					t.Fatalf("注入的崩溃没有生效：%v", err)
				}
				got, err := atomicfile.Read(path, 1024)
				afterRename := step == atomicfile.StepSyncDir
				switch {
				case afterRename:
					if err != nil || string(got) != `{"v":"new-and-longer"}` {
						t.Fatalf("改名之后崩溃应读到新内容，得到 %q, %v", got, err)
					}
				case withOld:
					if err != nil || string(got) != `{"v":"old"}` {
						t.Fatalf("改名之前崩溃应读到旧内容，得到 %q, %v", got, err)
					}
				default:
					if !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("没有旧文件、改名之前崩溃应读不到文件，得到 %q, %v", got, err)
					}
				}

				atomicfile.SetHookForTesting(nil)
				if err := atomicfile.Write(path, []byte(`{"v":"again"}`), 0o600); err != nil {
					t.Fatalf("崩溃之后的下一次写入失败：%v", err)
				}
				if got, err := atomicfile.Read(path, 1024); err != nil || string(got) != `{"v":"again"}` {
					t.Fatalf("Read = %q, %v", got, err)
				}
				if _, err := os.Stat(path + atomicfile.TempSuffix); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("上次崩溃留下的临时文件应被清掉：%v", err)
				}
			})
		}
	}
}

func TestUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	// 不存在时 exists 为 false。
	if err := atomicfile.Update(path, 0o600, 64, func(cur []byte, exists bool) ([]byte, error) {
		if exists || cur != nil {
			t.Fatalf("文件不存在时 exists=%v cur=%q", exists, cur)
		}
		return []byte("1"), nil
	}); err != nil {
		t.Fatal(err)
	}
	// fn 出错或返回 ErrNoChange 时不写。
	if err := atomicfile.Update(path, 0o600, 64, func([]byte, bool) ([]byte, error) {
		return []byte("2"), errBoom
	}); !errors.Is(err, errBoom) {
		t.Fatalf("fn 的错误应原样返回：%v", err)
	}
	if err := atomicfile.Update(path, 0o600, 64, func([]byte, bool) ([]byte, error) {
		return []byte("3"), atomicfile.ErrNoChange
	}); err != nil {
		t.Fatalf("ErrNoChange 应返回 nil：%v", err)
	}
	if got, _ := atomicfile.Read(path, 64); string(got) != "1" {
		t.Fatalf("内容 %q，应仍为 1", got)
	}
	// 新内容超过上限时拒绝写回。
	if err := atomicfile.Update(path, 0o600, 4, func([]byte, bool) ([]byte, error) {
		return []byte("12345"), nil
	}); !errors.Is(err, atomicfile.ErrTooLarge) {
		t.Fatalf("超过上限应报 ErrTooLarge：%v", err)
	}
}

// TestUpdateSerializes 模拟常驻 agent 与本机命令同时“读、改、写”：每次修改都基于盘上的最新内容，
// 一次也不丢。
func TestUpdateSerializes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counter")
	const writers, each = 4, 25
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			for range each {
				err := atomicfile.Update(path, 0o600, 64, func(cur []byte, exists bool) ([]byte, error) {
					n := 0
					if exists {
						var err error
						if n, err = strconv.Atoi(string(cur)); err != nil {
							return nil, err
						}
					}
					return []byte(strconv.Itoa(n + 1)), nil
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	got, err := atomicfile.Read(path, 64)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != strconv.Itoa(writers*each) {
		t.Fatalf("计数 %s，应为 %d：有修改被覆盖", got, writers*each)
	}
}

func TestLockShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	u1, err := atomicfile.Lock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	u2, err := atomicfile.Lock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	u1()
	u2()
	st, err := os.Stat(path + atomicfile.LockSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("锁文件权限 %v，应为 0600", st.Mode().Perm())
	}
}

func TestEnsurePrivateDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "a", "b")
	if err := atomicfile.EnsurePrivateDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("目录 %v, %v", st, err)
	}
	if err := atomicfile.EnsurePrivateDir(dir, 0o700); err != nil {
		t.Fatalf("已存在时应通过：%v", err)
	}
	// 事先建好的、比要求宽的目录（例如 0755 的 id/）收紧到要求的权限，不照收。
	for _, mode := range []os.FileMode{0o755, 0o711, 0o500} {
		wide := filepath.Join(base, "wide-"+mode.String())
		if err := os.Mkdir(wide, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(wide, mode); err != nil {
			t.Fatal(err)
		}
		if err := atomicfile.EnsurePrivateDir(wide, 0o700); err != nil {
			t.Fatalf("%v 的目录应被收紧而不是拒绝：%v", mode, err)
		}
		if st, err := os.Stat(wide); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("%v 的目录收紧之后是 %v, %v，应为 0700", mode, st.Mode().Perm(), err)
		}
	}
	loose := filepath.Join(base, "loose")
	if err := os.Mkdir(loose, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.EnsurePrivateDir(loose, 0o700); !errors.Is(err, atomicfile.ErrUnsafeFile) {
		t.Fatalf("其他用户可写的目录应被拒绝：%v", err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.EnsurePrivateDir(link, 0o700); !errors.Is(err, atomicfile.ErrUnsafeFile) {
		t.Fatalf("指向目录的符号链接应被拒绝：%v", err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.EnsurePrivateDir(file, 0o700); err == nil {
		t.Fatal("普通文件不是目录")
	}
}
